package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const maxUpdateFiles = 5000

var zipModifiedTime = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

var (
	htmlAssetVersionRE         = regexp.MustCompile(`(\b(?:href|src)="/(?:assets/[^"?]+|manifest\.webmanifest)\?v=)[^"]*`)
	serviceWorkerStaticCacheRE = regexp.MustCompile(`(const\s+STATIC_CACHE\s*=\s*"flowpan-static-)[^"]*(";)`)
)

type manifestFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type manifest struct {
	Version string         `json:"version"`
	Files   []manifestFile `json:"files"`
}

type sourceFile struct {
	archive string
	data    []byte
	mode    fs.FileMode
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: pack_update <version> <output.zip>")
		os.Exit(2)
	}
	if err := packUpdate(".", os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func packUpdate(root, version, outputPath string) error {
	version = strings.TrimSpace(version)
	if version == "" {
		return fmt.Errorf("version is required")
	}
	if strings.TrimSpace(outputPath) == "" {
		return fmt.Errorf("output path is required")
	}

	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(outputPath) {
		outputPath = filepath.Join(root, outputPath)
	}
	outputPath = filepath.Clean(outputPath)
	binaryPath := filepath.Join(root, ".build", "flowpan")
	webRoot := filepath.Join(root, "web")

	insideWeb, err := pathInside(outputPath, webRoot)
	if err != nil {
		return err
	}
	if insideWeb || samePath(outputPath, binaryPath) {
		return fmt.Errorf("output must not replace or be included in package inputs")
	}

	files := make([]sourceFile, 0)
	binary, err := readSourceFile("flowpan", binaryPath, 0o755)
	if err != nil {
		return err
	}
	files = append(files, binary)

	webInfo, err := os.Lstat(webRoot)
	if err != nil {
		return err
	}
	if !webInfo.IsDir() {
		return fmt.Errorf("web input is not a directory: %s", webRoot)
	}
	if err := filepath.WalkDir(webRoot, func(localPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("symbolic links are not allowed: %s", localPath)
		}
		relativePath, err := filepath.Rel(root, localPath)
		if err != nil {
			return err
		}
		file, err := readSourceFile(filepath.ToSlash(relativePath), localPath, 0o644)
		if err != nil {
			return err
		}
		file.data = transformWebSourceFile(version, file.archive, file.data)
		files = append(files, file)
		return nil
	}); err != nil {
		return err
	}
	if len(files) > maxUpdateFiles {
		return fmt.Errorf("package has too many files: %d", len(files))
	}
	sort.Slice(files, func(i, j int) bool { return files[i].archive < files[j].archive })

	packageManifest := manifest{Version: version, Files: make([]manifestFile, 0, len(files))}
	for _, file := range files {
		sum := sha256.Sum256(file.data)
		packageManifest.Files = append(packageManifest.Files, manifestFile{
			Path: file.archive, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(file.data)),
		})
	}
	encodedManifest, err := json.MarshalIndent(packageManifest, "", "  ")
	if err != nil {
		return err
	}

	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	if err := writeZipEntry(archive, "manifest.json", encodedManifest, 0o644); err != nil {
		return err
	}
	for _, file := range files {
		if err := writeZipEntry(archive, file.archive, file.data, file.mode); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(outputPath, output.Bytes(), 0o644); err != nil {
		return err
	}

	fmt.Printf("packed %d files to %s\n", len(files), outputPath)
	return nil
}

func readSourceFile(archivePath, localPath string, mode fs.FileMode) (sourceFile, error) {
	info, err := os.Lstat(localPath)
	if err != nil {
		return sourceFile{}, err
	}
	if !info.Mode().IsRegular() {
		return sourceFile{}, fmt.Errorf("package input is not a regular file: %s", localPath)
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return sourceFile{}, err
	}
	return sourceFile{archive: archivePath, data: data, mode: mode}, nil
}

func transformWebSourceFile(version, archivePath string, data []byte) []byte {
	switch archivePath {
	case "web/index.html":
		return []byte(htmlAssetVersionRE.ReplaceAllString(string(data), "${1}"+version))
	case "web/service-worker.js":
		return []byte(serviceWorkerStaticCacheRE.ReplaceAllString(string(data), "${1}"+version+"${2}"))
	default:
		return data
	}
}

func writeZipEntry(archive *zip.Writer, name string, data []byte, mode fs.FileMode) error {
	header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: zipModifiedTime}
	header.SetMode(mode)
	entry, err := archive.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = entry.Write(data)
	return err
}

func pathInside(target, root string) (bool, error) {
	if !strings.EqualFold(filepath.VolumeName(target), filepath.VolumeName(root)) {
		return false, nil
	}
	relativePath, err := filepath.Rel(root, target)
	if err != nil {
		return false, err
	}
	return relativePath == "." || (relativePath != ".." && !strings.HasPrefix(relativePath, ".."+string(filepath.Separator))), nil
}

func samePath(left, right string) bool {
	return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
}
