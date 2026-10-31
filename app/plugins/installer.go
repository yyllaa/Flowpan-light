package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	// MaxPluginPackageBytes bounds one compressed plugin package download.
	MaxPluginPackageBytes int64 = 16 << 20
	// MaxPluginExtractedBytes bounds the cumulative decompressed package size.
	MaxPluginExtractedBytes int64 = 32 << 20
	// MaxPluginArchiveFiles prevents an archive with a large number of tiny files
	// from consuming unbounded metadata or filesystem operations.
	MaxPluginArchiveFiles        = 128
	maxPluginManifestBytes int64 = 512 << 10
	packageReceiptName           = ".flowpan-package.json"
	packageManifestName          = "manifest.json"
)

var (
	ErrPluginPackageSource    = errors.New("plugin package source is not allowed")
	ErrPluginPackageIntegrity = errors.New("plugin package integrity check failed")
	ErrPluginPackageUnsafe    = errors.New("plugin package archive is unsafe")
	ErrPluginPackageInvalid   = errors.New("plugin package is invalid")
)

// PackageFetcher is deliberately a narrow host-side boundary. The default
// implementation only fetches GitHub package URLs. Tests and future package
// transports can inject a trusted fetcher without granting a remote plugin any
// host network capability.
type PackageFetcher interface {
	FetchPluginPackage(ctx context.Context, source Source, manifest PluginManifest) ([]byte, error)
}

// PackageFetcherFunc adapts a function for tests and host integrations.
type PackageFetcherFunc func(context.Context, Source, PluginManifest) ([]byte, error)

func (f PackageFetcherFunc) FetchPluginPackage(ctx context.Context, source Source, manifest PluginManifest) ([]byte, error) {
	return f(ctx, source, manifest)
}

type githubPackageFetcher struct {
	client *http.Client
}

// NewGitHubPackageFetcher returns the safe default downloader. It follows a
// small number of HTTPS redirects only to GitHub's release asset hosts.
func NewGitHubPackageFetcher(client *http.Client) PackageFetcher {
	return githubPackageFetcher{client: client}
}

func (f githubPackageFetcher) FetchPluginPackage(ctx context.Context, source Source, manifest PluginManifest) ([]byte, error) {
	if err := validatePackageSource(source, manifest.Package.URL); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, manifest.Package.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("create plugin package request: %w", err)
	}
	request.Header.Set("Accept", "application/octet-stream")
	request.Header.Set("User-Agent", "Flowpan-Plugin-Installer/1")
	response, err := safeGitHubHTTPClient(f.client).Do(request)
	if err != nil {
		return nil, fmt.Errorf("download plugin package: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("download plugin package: unexpected HTTP status %d", response.StatusCode)
	}
	data, err := readBounded(response.Body, MaxPluginPackageBytes)
	if err != nil {
		return nil, fmt.Errorf("download plugin package: %w", err)
	}
	return data, nil
}

// InstallRemoteCatalogPlugin downloads, verifies and extracts a catalog WASM
// package. This first-stage installer never instantiates or executes the WASM
// module; execution remains a separate, capability-gated host concern.
func (s *Store) InstallRemoteCatalogPlugin(ctx context.Context, sourceID int64, pluginID string) (Installation, error) {
	return s.InstallRemoteCatalogPluginWithFetcher(ctx, sourceID, pluginID, NewGitHubPackageFetcher(nil))
}

// InstallRemoteCatalogPluginWithFetcher performs the same verified install
// with a host-provided fetcher. It exists for deterministic tests and trusted
// host transports, not for plugin-provided code.
func (s *Store) InstallRemoteCatalogPluginWithFetcher(ctx context.Context, sourceID int64, pluginID string, fetcher PackageFetcher) (Installation, error) {
	if s == nil || s.db == nil {
		return Installation{}, fmt.Errorf("plugin store is not open")
	}
	if fetcher == nil {
		return Installation{}, fmt.Errorf("plugin package fetcher is nil")
	}

	s.installMu.Lock()
	defer s.installMu.Unlock()

	source, err := s.GetSource(ctx, sourceID)
	if err != nil {
		return Installation{}, err
	}
	if !source.Enabled {
		return Installation{}, fmt.Errorf("%w: source is disabled", ErrPluginPackageSource)
	}
	if source.Kind != SourceKindGitHub && source.Kind != SourceKindIndex {
		return Installation{}, fmt.Errorf("%w: remote packages require a GitHub source", ErrPluginPackageSource)
	}
	manifest, manifestJSON, err := s.catalogManifest(ctx, sourceID, pluginID)
	if err != nil {
		return Installation{}, err
	}
	if manifest.Runtime.Kind != RuntimeKindWASM {
		return Installation{}, fmt.Errorf("%w: %s has runtime %s", ErrPluginPackageInvalid, manifest.ID, manifest.Runtime.Kind)
	}
	if err := validatePackageSource(source, manifest.Package.URL); err != nil {
		return Installation{}, err
	}

	archive, err := fetcher.FetchPluginPackage(ctx, source, manifest)
	if err != nil {
		return Installation{}, err
	}
	if err := validatePackageDigest(archive, manifest.Package.SHA256); err != nil {
		return Installation{}, err
	}

	dataDir := s.pluginDataDir(manifest.ID)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return Installation{}, err
	}
	releasesDir := s.pluginReleasesDir(manifest.ID)
	if err := os.MkdirAll(releasesDir, 0o755); err != nil {
		return Installation{}, err
	}
	targetDir := packageReleaseDir(s, manifest)
	if err := ensureReleasePackage(archive, targetDir, releasesDir, manifest); err != nil {
		return Installation{}, err
	}
	return s.upsertInstallation(ctx, sourceID, manifest, manifestJSON, targetDir, dataDir, InstallStateInstalled)
}

func validatePackageDigest(data []byte, expected string) error {
	if len(data) == 0 || int64(len(data)) > MaxPluginPackageBytes {
		return fmt.Errorf("%w: package size must be between 1 and %d bytes", ErrPluginPackageIntegrity, MaxPluginPackageBytes)
	}
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size {
		return fmt.Errorf("%w: expected SHA-256 is invalid", ErrPluginPackageIntegrity)
	}
	sum := sha256.Sum256(data)
	if subtle.ConstantTimeCompare(sum[:], decoded) != 1 {
		return fmt.Errorf("%w: package SHA-256 does not match manifest", ErrPluginPackageIntegrity)
	}
	return nil
}

func validatePackageSource(source Source, packageURL string) error {
	if source.Kind != SourceKindGitHub && source.Kind != SourceKindIndex {
		return fmt.Errorf("%w: source kind %q", ErrPluginPackageSource, source.Kind)
	}
	owner, repository, err := sourceCoordinates(source)
	if err != nil {
		return err
	}
	parsed, err := url.Parse(strings.TrimSpace(packageURL))
	if err != nil || parsed == nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Host == "" || parsed.Fragment != "" {
		return fmt.Errorf("%w: package URL must be HTTPS", ErrPluginPackageSource)
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "github.com" && host != "raw.githubusercontent.com" && host != "codeload.github.com" {
		return fmt.Errorf("%w: package host %q is not a primary GitHub host", ErrPluginPackageSource, parsed.Hostname())
	}
	segments := splitURLPath(parsed.Path)
	if len(segments) < 2 || !strings.EqualFold(segments[0], owner) || !strings.EqualFold(segments[1], repository) {
		return fmt.Errorf("%w: package must belong to source repository", ErrPluginPackageSource)
	}
	return nil
}

func sourceCoordinates(source Source) (string, string, error) {
	value := source.URL
	if source.Kind == SourceKindIndex {
		value = source.IndexURL
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed == nil {
		return "", "", fmt.Errorf("%w: source URL is invalid", ErrPluginPackageSource)
	}
	segments := splitURLPath(parsed.Path)
	if len(segments) < 2 || !validGitHubSegment(segments[0]) || !validGitHubSegment(strings.TrimSuffix(segments[1], ".git")) {
		return "", "", fmt.Errorf("%w: source repository is invalid", ErrPluginPackageSource)
	}
	return segments[0], strings.TrimSuffix(segments[1], ".git"), nil
}

func safeGitHubHTTPClient(base *http.Client) *http.Client {
	if base == nil {
		base = &http.Client{Timeout: 30 * time.Second}
	}
	client := *base
	if client.Timeout <= 0 {
		client.Timeout = 30 * time.Second
	}
	previousRedirect := client.CheckRedirect
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= 4 {
			return fmt.Errorf("%w: too many redirects", ErrPluginPackageSource)
		}
		if !isAllowedGitHubRedirect(request.URL) {
			return fmt.Errorf("%w: redirect host %q", ErrPluginPackageSource, request.URL.Hostname())
		}
		if previousRedirect != nil {
			return previousRedirect(request, via)
		}
		return nil
	}
	return &client
}

func isAllowedGitHubRedirect(parsed *url.URL) bool {
	if parsed == nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Host == "" || parsed.Fragment != "" {
		return false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "github.com", "raw.githubusercontent.com", "codeload.github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com", "github-releases.githubusercontent.com":
		return true
	default:
		return false
	}
}

func readBounded(reader io.Reader, maximum int64) ([]byte, error) {
	if maximum <= 0 {
		return nil, fmt.Errorf("maximum size is invalid")
	}
	data, err := io.ReadAll(io.LimitReader(reader, maximum+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maximum {
		return nil, fmt.Errorf("content exceeds %d bytes", maximum)
	}
	return data, nil
}

func ensureReleasePackage(archive []byte, targetDir string, releasesDir string, manifest PluginManifest) error {
	if existing, err := os.Stat(targetDir); err == nil {
		if !existing.IsDir() {
			return fmt.Errorf("%w: immutable release path is not a directory", ErrPluginPackageUnsafe)
		}
		return verifyExistingRelease(targetDir, manifest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	stagingDir, err := os.MkdirTemp(releasesDir, ".staging-")
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stagingDir)
		}
	}()
	if err := extractPluginArchive(archive, stagingDir, manifest); err != nil {
		return err
	}
	if err := writePackageReceipt(stagingDir, manifest); err != nil {
		return err
	}
	if err := os.Rename(stagingDir, targetDir); err != nil {
		if existing, statErr := os.Stat(targetDir); statErr == nil && existing.IsDir() {
			return verifyExistingRelease(targetDir, manifest)
		}
		return err
	}
	committed = true
	return nil
}

func extractPluginArchive(archive []byte, targetDir string, catalogManifest PluginManifest) error {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return fmt.Errorf("%w: open ZIP: %v", ErrPluginPackageInvalid, err)
	}
	if len(reader.File) == 0 || len(reader.File) > MaxPluginArchiveFiles {
		return fmt.Errorf("%w: archive file count is invalid", ErrPluginPackageUnsafe)
	}

	seen := make(map[string]struct{}, len(reader.File))
	var extracted int64
	for _, entry := range reader.File {
		entryName, isDirectory, err := safeArchiveEntryName(entry.Name)
		if err != nil {
			return err
		}
		if entryName == packageReceiptName {
			return fmt.Errorf("%w: archive reserves %s", ErrPluginPackageUnsafe, packageReceiptName)
		}
		if _, exists := seen[entryName]; exists {
			return fmt.Errorf("%w: archive contains duplicate path %q", ErrPluginPackageUnsafe, entryName)
		}
		seen[entryName] = struct{}{}

		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 || (mode&os.ModeType != 0 && !entry.FileInfo().IsDir()) {
			return fmt.Errorf("%w: archive contains non-regular file %q", ErrPluginPackageUnsafe, entryName)
		}
		outputPath := filepath.Join(targetDir, filepath.FromSlash(entryName))
		if !isWithinDirectory(targetDir, outputPath) {
			return fmt.Errorf("%w: archive entry escapes package directory", ErrPluginPackageUnsafe)
		}
		if isDirectory || entry.FileInfo().IsDir() {
			if err := os.MkdirAll(outputPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if entry.UncompressedSize64 > uint64(MaxPluginExtractedBytes) || extracted > MaxPluginExtractedBytes-int64(entry.UncompressedSize64) {
			return fmt.Errorf("%w: archive exceeds extracted size limit", ErrPluginPackageUnsafe)
		}
		if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
			return err
		}
		input, err := entry.Open()
		if err != nil {
			return err
		}
		output, err := os.OpenFile(outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			_ = input.Close()
			return err
		}
		remaining := MaxPluginExtractedBytes - extracted
		written, copyErr := io.Copy(output, io.LimitReader(input, remaining+1))
		closeOutputErr := output.Close()
		closeInputErr := input.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutputErr != nil {
			return closeOutputErr
		}
		if closeInputErr != nil {
			return closeInputErr
		}
		if written > remaining {
			return fmt.Errorf("%w: archive exceeds extracted size limit", ErrPluginPackageUnsafe)
		}
		extracted += written
	}

	manifestPath := filepath.Join(targetDir, packageManifestName)
	manifestData, err := readFileBounded(manifestPath, maxPluginManifestBytes)
	if err != nil {
		return fmt.Errorf("%w: package manifest: %v", ErrPluginPackageInvalid, err)
	}
	if err := validateArchiveManifest(manifestData, catalogManifest); err != nil {
		return err
	}
	modulePath := filepath.Join(targetDir, filepath.FromSlash(catalogManifest.Runtime.Module))
	if !isWithinDirectory(targetDir, modulePath) {
		return fmt.Errorf("%w: WASM module escapes package directory", ErrPluginPackageUnsafe)
	}
	module, err := os.Open(modulePath)
	if err != nil {
		return fmt.Errorf("%w: WASM module: %v", ErrPluginPackageInvalid, err)
	}
	defer func() { _ = module.Close() }()
	magic := make([]byte, 4)
	if _, err := io.ReadFull(module, magic); err != nil {
		return fmt.Errorf("%w: WASM module header: %v", ErrPluginPackageInvalid, err)
	}
	if !bytes.Equal(magic, []byte{0x00, 0x61, 0x73, 0x6d}) {
		return fmt.Errorf("%w: WASM module header is invalid", ErrPluginPackageInvalid)
	}
	return nil
}

func safeArchiveEntryName(value string) (string, bool, error) {
	if value == "" || len(value) > 240 || strings.Contains(value, "\\") {
		return "", false, fmt.Errorf("%w: invalid archive path", ErrPluginPackageUnsafe)
	}
	isDirectory := strings.HasSuffix(value, "/")
	name := strings.TrimSuffix(value, "/")
	if name == "" || path.IsAbs(name) || strings.HasPrefix(name, "../") || strings.Contains(name, "//") || path.Clean(name) != name {
		return "", false, fmt.Errorf("%w: invalid archive path %q", ErrPluginPackageUnsafe, value)
	}
	return name, isDirectory, nil
}

// validateArchiveManifest compares the executable package manifest with the
// catalog declaration. Its package transport fields may be omitted inside the
// archive because including the archive's own SHA-256 would be circular; any
// supplied transport field still must match the catalog exactly.
func validateArchiveManifest(data []byte, catalog PluginManifest) error {
	if len(data) == 0 || int64(len(data)) > maxPluginManifestBytes {
		return fmt.Errorf("%w: package manifest size is invalid", ErrPluginPackageInvalid)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var archive PluginManifest
	if err := decoder.Decode(&archive); err != nil {
		return fmt.Errorf("%w: decode package manifest: %v", ErrPluginPackageInvalid, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: package manifest contains trailing JSON", ErrPluginPackageInvalid)
	}
	if archive.Package.URL != "" && archive.Package.URL != catalog.Package.URL {
		return fmt.Errorf("%w: package manifest URL differs from catalog", ErrPluginPackageIntegrity)
	}
	if archive.Package.SHA256 != "" && !strings.EqualFold(archive.Package.SHA256, catalog.Package.SHA256) {
		return fmt.Errorf("%w: package manifest SHA-256 differs from catalog", ErrPluginPackageIntegrity)
	}
	if archive.Package.CommitSHA != "" && !strings.EqualFold(archive.Package.CommitSHA, catalog.Package.CommitSHA) {
		return fmt.Errorf("%w: package manifest commit differs from catalog", ErrPluginPackageIntegrity)
	}
	archive.Package = catalog.Package
	normalized, err := NormalizeManifest(archive)
	if err != nil {
		return fmt.Errorf("%w: normalize package manifest: %v", ErrPluginPackageInvalid, err)
	}
	_, catalogDigest, err := manifestDigest(catalog)
	if err != nil {
		return err
	}
	_, archiveDigest, err := manifestDigest(normalized)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(catalogDigest), []byte(archiveDigest)) != 1 {
		return fmt.Errorf("%w: package manifest does not match catalog", ErrPluginPackageIntegrity)
	}
	return nil
}

type packageReceipt struct {
	SchemaVersion         int    `json:"schema_version"`
	PluginID              string `json:"plugin_id"`
	Version               string `json:"version"`
	CommitSHA             string `json:"commit_sha"`
	PackageSHA256         string `json:"package_sha256"`
	ManifestSHA256        string `json:"manifest_sha256"`
	ArchiveManifestSHA256 string `json:"archive_manifest_sha256"`
	ModuleSHA256          string `json:"module_sha256"`
	InstalledAt           string `json:"installed_at"`
}

func writePackageReceipt(targetDir string, manifest PluginManifest) error {
	_, digest, err := manifestDigest(manifest)
	if err != nil {
		return err
	}
	archiveManifest, err := readFileBounded(filepath.Join(targetDir, packageManifestName), maxPluginManifestBytes)
	if err != nil {
		return err
	}
	moduleDigest, err := fileSHA256(filepath.Join(targetDir, filepath.FromSlash(manifest.Runtime.Module)), MaxPluginExtractedBytes)
	if err != nil {
		return err
	}
	archiveDigest := sha256.Sum256(archiveManifest)
	receipt := packageReceipt{
		SchemaVersion:         ManifestSchemaVersion,
		PluginID:              manifest.ID,
		Version:               manifest.Version,
		CommitSHA:             manifest.Package.CommitSHA,
		PackageSHA256:         manifest.Package.SHA256,
		ManifestSHA256:        digest,
		ArchiveManifestSHA256: hex.EncodeToString(archiveDigest[:]),
		ModuleSHA256:          moduleDigest,
		InstalledAt:           time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(targetDir, packageReceiptName), data, 0o600)
}

func verifyExistingRelease(targetDir string, manifest PluginManifest) error {
	data, err := readFileBounded(filepath.Join(targetDir, packageReceiptName), maxPluginManifestBytes)
	if err != nil {
		return fmt.Errorf("%w: immutable release receipt: %v", ErrPluginPackageIntegrity, err)
	}
	var receipt packageReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return fmt.Errorf("%w: immutable release receipt: %v", ErrPluginPackageIntegrity, err)
	}
	_, digest, err := manifestDigest(manifest)
	if err != nil {
		return err
	}
	if receipt.SchemaVersion != ManifestSchemaVersion || receipt.PluginID != manifest.ID || receipt.Version != manifest.Version ||
		receipt.CommitSHA != manifest.Package.CommitSHA || !strings.EqualFold(receipt.PackageSHA256, manifest.Package.SHA256) ||
		!strings.EqualFold(receipt.ManifestSHA256, digest) {
		return fmt.Errorf("%w: immutable release receipt does not match manifest", ErrPluginPackageIntegrity)
	}
	modulePath := filepath.Join(targetDir, filepath.FromSlash(manifest.Runtime.Module))
	if !isWithinDirectory(targetDir, modulePath) {
		return fmt.Errorf("%w: immutable release module path escapes directory", ErrPluginPackageUnsafe)
	}
	info, err := os.Stat(modulePath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: immutable release module is missing", ErrPluginPackageIntegrity)
	}
	moduleDigest, err := fileSHA256(modulePath, MaxPluginExtractedBytes)
	if err != nil || !strings.EqualFold(receipt.ModuleSHA256, moduleDigest) {
		return fmt.Errorf("%w: immutable release module differs from receipt", ErrPluginPackageIntegrity)
	}
	archiveManifest, err := readFileBounded(filepath.Join(targetDir, packageManifestName), maxPluginManifestBytes)
	if err != nil {
		return fmt.Errorf("%w: immutable release manifest is missing", ErrPluginPackageIntegrity)
	}
	archiveDigest := sha256.Sum256(archiveManifest)
	if !strings.EqualFold(receipt.ArchiveManifestSHA256, hex.EncodeToString(archiveDigest[:])) {
		return fmt.Errorf("%w: immutable release manifest differs from receipt", ErrPluginPackageIntegrity)
	}
	return nil
}

func readFileBounded(filename string, maximum int64) ([]byte, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return readBounded(file, maximum)
}

func fileSHA256(filename string, maximum int64) (string, error) {
	data, err := readFileBounded(filename, maximum)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func isWithinDirectory(root string, target string) bool {
	relative, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

// packageReleaseDir is content-addressed by the catalog package hash. The
// installation row carries the human version and commit while this immutable
// directory name prevents a mutable version string from choosing a path.
func packageReleaseDir(store *Store, manifest PluginManifest) string {
	return filepath.Join(store.pluginReleasesDir(manifest.ID), manifest.Package.SHA256)
}
