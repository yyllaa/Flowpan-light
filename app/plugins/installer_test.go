package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallRemoteCatalogPluginVerifiedPackage(t *testing.T) {
	ctx := context.Background()
	store, source, manifest, archive := remoteStoreFixture(t)
	defer func() { _ = store.Close() }()

	installation, err := store.InstallRemoteCatalogPluginWithFetcher(ctx, source.ID, manifest.ID, PackageFetcherFunc(func(context.Context, Source, PluginManifest) ([]byte, error) {
		return archive, nil
	}))
	if err != nil {
		t.Fatalf("InstallRemoteCatalogPluginWithFetcher() error = %v", err)
	}
	if installation.State != InstallStateInstalled || installation.Enabled {
		t.Fatalf("installation = %#v", installation)
	}
	if installation.PackageDir != filepath.Join(store.RootDir(), "packages", manifest.ID, "releases", manifest.Package.SHA256) {
		t.Fatalf("package directory is not content-addressed: %q", installation.PackageDir)
	}
	if _, err := os.Stat(filepath.Join(installation.PackageDir, "bin", "plugin.wasm")); err != nil {
		t.Fatalf("extracted WASM module missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installation.PackageDir, packageReceiptName)); err != nil {
		t.Fatalf("package receipt missing: %v", err)
	}
	if err := store.SetInstallationEnabled(ctx, installation.PluginID, true); err != nil {
		t.Fatalf("SetInstallationEnabled() error = %v", err)
	}

	second, err := store.InstallRemoteCatalogPluginWithFetcher(ctx, source.ID, manifest.ID, PackageFetcherFunc(func(context.Context, Source, PluginManifest) ([]byte, error) {
		return archive, nil
	}))
	if err != nil {
		t.Fatalf("repeat verified install error = %v", err)
	}
	if second.PackageDir != installation.PackageDir || !second.Enabled {
		t.Fatalf("repeat install changed verified state: %#v", second)
	}
}

func TestInstallRemoteCatalogPluginRejectsBadHash(t *testing.T) {
	ctx := context.Background()
	store, source, manifest, archive := remoteStoreFixture(t)
	defer func() { _ = store.Close() }()

	_, err := store.InstallRemoteCatalogPluginWithFetcher(ctx, source.ID, manifest.ID, PackageFetcherFunc(func(context.Context, Source, PluginManifest) ([]byte, error) {
		return append(append([]byte(nil), archive...), 0), nil
	}))
	if !errors.Is(err, ErrPluginPackageIntegrity) {
		t.Fatalf("install error = %v, want ErrPluginPackageIntegrity", err)
	}
	if _, err := store.GetInstallation(ctx, manifest.ID); !errors.Is(err, ErrPluginNotInstalled) {
		t.Fatalf("GetInstallation() error = %v, want ErrPluginNotInstalled", err)
	}
}

func TestInstallRemoteCatalogPluginRejectsArchiveTraversalAndManifestMismatch(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name       string
		build      func(*testing.T, PluginManifest) []byte
		wantErr    error
		checkAfter func(*testing.T, *Store)
	}{
		{
			name: "zip traversal",
			build: func(t *testing.T, manifest PluginManifest) []byte {
				return buildPluginArchive(t, manifest, nil, map[string][]byte{"../outside.txt": []byte("no")})
			},
			wantErr: ErrPluginPackageUnsafe,
			checkAfter: func(t *testing.T, store *Store) {
				t.Helper()
				if _, err := os.Stat(filepath.Join(store.RootDir(), "outside.txt")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("traversal created outside file: %v", err)
				}
			},
		},
		{
			name: "manifest mismatch",
			build: func(t *testing.T, manifest PluginManifest) []byte {
				return buildPluginArchive(t, manifest, func(archiveManifest *PluginManifest) {
					archiveManifest.Name = "Changed in archive"
				}, nil)
			},
			wantErr: ErrPluginPackageIntegrity,
		},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			store, err := Open(t.TempDir())
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			defer func() { _ = store.Close() }()
			manifest := testRemoteManifest("")
			archive := test.build(t, manifest)
			sum := sha256.Sum256(archive)
			manifest.Package.SHA256 = hex.EncodeToString(sum[:])
			source, err := store.AddSource(ctx, SourceInput{URL: "https://github.com/acme/market"})
			if err != nil {
				t.Fatalf("AddSource() error = %v", err)
			}
			if err := store.ReplaceCatalog(ctx, source.ID, PluginIndex{SchemaVersion: ManifestSchemaVersion, Plugins: []PluginManifest{manifest}}); err != nil {
				t.Fatalf("ReplaceCatalog() error = %v", err)
			}
			_, err = store.InstallRemoteCatalogPluginWithFetcher(ctx, source.ID, manifest.ID, PackageFetcherFunc(func(context.Context, Source, PluginManifest) ([]byte, error) {
				return archive, nil
			}))
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("install error = %v, want %v", err, test.wantErr)
			}
			if test.checkAfter != nil {
				test.checkAfter(t, store)
			}
		})
	}
}

func TestValidatePackageSourceRestrictsRepository(t *testing.T) {
	t.Parallel()
	source := Source{Kind: SourceKindGitHub, URL: "https://github.com/acme/market"}
	if err := validatePackageSource(source, "https://github.com/acme/market/releases/download/v1/plugin.zip"); err != nil {
		t.Fatalf("validatePackageSource() error = %v", err)
	}
	if err := validatePackageSource(source, "https://github.com/other/repository/releases/download/v1/plugin.zip"); !errors.Is(err, ErrPluginPackageSource) {
		t.Fatalf("validatePackageSource(other repo) error = %v", err)
	}
	if err := validatePackageSource(source, "https://example.test/acme/market.zip"); !errors.Is(err, ErrPluginPackageSource) {
		t.Fatalf("validatePackageSource(external host) error = %v", err)
	}
}

func remoteStoreFixture(t *testing.T) (*Store, Source, PluginManifest, []byte) {
	t.Helper()
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	manifest := testRemoteManifest("")
	archive := buildPluginArchive(t, manifest, nil, nil)
	sum := sha256.Sum256(archive)
	manifest.Package.SHA256 = hex.EncodeToString(sum[:])
	source, err := store.AddSource(ctx, SourceInput{URL: "https://github.com/acme/market"})
	if err != nil {
		_ = store.Close()
		t.Fatalf("AddSource() error = %v", err)
	}
	if err := store.ReplaceCatalog(ctx, source.ID, PluginIndex{SchemaVersion: ManifestSchemaVersion, Plugins: []PluginManifest{manifest}}); err != nil {
		_ = store.Close()
		t.Fatalf("ReplaceCatalog() error = %v", err)
	}
	return store, source, manifest, archive
}

func buildPluginArchive(t *testing.T, catalogManifest PluginManifest, mutate func(*PluginManifest), extraFiles map[string][]byte) []byte {
	t.Helper()
	archiveManifest := catalogManifest
	archiveManifest.Package = PluginPackage{}
	if mutate != nil {
		mutate(&archiveManifest)
	}
	manifestData, err := json.Marshal(archiveManifest)
	if err != nil {
		t.Fatalf("marshal archive manifest: %v", err)
	}
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	writeZipEntry(t, writer, packageManifestName, manifestData)
	writeZipEntry(t, writer, "bin/plugin.wasm", []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	for name, data := range extraFiles {
		writeZipEntry(t, writer, name, data)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return output.Bytes()
}

func writeZipEntry(t *testing.T, writer *zip.Writer, name string, data []byte) {
	t.Helper()
	entry, err := writer.Create(name)
	if err != nil {
		t.Fatalf("create archive entry %q: %v", name, err)
	}
	if _, err := entry.Write(data); err != nil {
		t.Fatalf("write archive entry %q: %v", name, err)
	}
}
