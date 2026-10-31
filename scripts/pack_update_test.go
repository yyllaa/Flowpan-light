package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"flowpan/app/service"
)

func TestPackUpdateIsReproducibleAndControlled(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, ".build", "flowpan"), []byte("linux binary"))
	mustWriteFile(t, filepath.Join(root, "web", "app.js"), []byte("console.log('ok')\n"))
	mustWriteFile(t, filepath.Join(root, "web", "index.html"), []byte(`<link rel="manifest" href="/manifest.webmanifest?v=old" />
<link rel="stylesheet" href="/assets/app.css?v=old" />
<script src="/assets/app.js?v=old"></script>
`))
	mustWriteFile(t, filepath.Join(root, "web", "nested", "\u4e2d\u6587.js"), []byte("export {}\n"))
	mustWriteFile(t, filepath.Join(root, "web", "service-worker.js"), []byte(`const STATIC_CACHE = "flowpan-static-old";
self.addEventListener("install", () => {});
`))

	first := filepath.Join(root, "first.zip")
	second := filepath.Join(root, "second.zip")
	if err := packUpdate(root, "v1", first); err != nil {
		t.Fatal(err)
	}
	inputTime := time.Now().Add(24 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, "web", "app.js"), inputTime, inputTime); err != nil {
		t.Fatal(err)
	}
	if err := packUpdate(root, "v1", second); err != nil {
		t.Fatal(err)
	}

	firstData, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	secondData, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstData, secondData) {
		t.Fatal("identical inputs produced different archives")
	}

	reader, err := zip.OpenReader(first)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()

	wantNames := []string{"manifest.json", "flowpan", "web/app.js", "web/index.html", "web/nested/\u4e2d\u6587.js", "web/service-worker.js"}
	gotNames := make([]string, 0, len(reader.File))
	for _, file := range reader.File {
		gotNames = append(gotNames, file.Name)
		if !file.Modified.Equal(zipModifiedTime) {
			t.Fatalf("%s has non-deterministic timestamp %s", file.Name, file.Modified)
		}
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("archive entries = %v, want %v", gotNames, wantNames)
	}
	if got := reader.File[1].Mode().Perm(); got != 0o755 {
		t.Fatalf("flowpan mode = %o, want 755", got)
	}

	manifestData, err := readZipFile(reader.File[0])
	if err != nil {
		t.Fatal(err)
	}
	var packageManifest service.UpdateManifest
	if err := json.Unmarshal(manifestData, &packageManifest); err != nil {
		t.Fatal(err)
	}
	if packageManifest.Version != "v1" || len(packageManifest.Files) != 5 {
		t.Fatalf("unexpected manifest: %+v", packageManifest)
	}
	entries := make(map[string]*zip.File, len(reader.File))
	for _, file := range reader.File {
		entries[file.Name] = file
	}
	indexData, err := readZipFile(entries["web/index.html"])
	if err != nil {
		t.Fatal(err)
	}
	indexText := string(indexData)
	for _, want := range []string{
		`href="/manifest.webmanifest?v=v1"`,
		`href="/assets/app.css?v=v1"`,
		`src="/assets/app.js?v=v1"`,
	} {
		if !strings.Contains(indexText, want) {
			t.Fatalf("index.html missing rewritten version %q in:\n%s", want, indexText)
		}
	}
	serviceWorkerData, err := readZipFile(entries["web/service-worker.js"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(serviceWorkerData), `const STATIC_CACHE = "flowpan-static-v1";`) {
		t.Fatalf("service worker cache version was not rewritten:\n%s", serviceWorkerData)
	}
	for _, item := range packageManifest.Files {
		if item.Path != "flowpan" && !strings.HasPrefix(item.Path, "web/") {
			t.Fatalf("installer rejects generated path %q", item.Path)
		}
		entry := entries[item.Path]
		if entry == nil {
			t.Fatalf("manifest entry %q is missing", item.Path)
		}
		data, err := readZipFile(entry)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if item.Size != int64(len(data)) || item.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("manifest metadata mismatch for %q", item.Path)
		}
	}

	if err := packUpdate(root, "v1", filepath.Join(root, "web", "update.zip")); err == nil {
		t.Fatal("output inside web input was accepted")
	}
	if os.PathSeparator == '\\' {
		inside, err := pathInside(`C:\output.zip`, `D:\repo\web`)
		if err != nil || inside {
			t.Fatalf("different Windows volumes: inside=%v, err=%v", inside, err)
		}
	}
}

func mustWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readZipFile(file *zip.File) ([]byte, error) {
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	return io.ReadAll(reader)
}
