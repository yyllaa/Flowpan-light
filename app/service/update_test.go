package service

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
	buildversion "flowpan/app/version"
)

func TestInstallUpdatePackageUpdatesWebFile(t *testing.T) {
	root := t.TempDir()
	paths := core.Paths{
		Root:      root,
		ConfigDir: filepath.Join(root, "config"),
		LogsDir:   filepath.Join(root, "logs"),
		MediaDir:  filepath.Join(root, "media"),
		WebDir:    filepath.Join(root, "web"),
	}
	for _, dir := range []string{paths.ConfigDir, paths.LogsDir, paths.MediaDir, paths.WebDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(paths.WebDir, "assets", "app.css")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	packagePath := filepath.Join(root, "update.zip")
	if err := writeTestUpdatePackage(packagePath, "next", "web/assets/app.css", []byte("new")); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths}
	result, err := flowpan.InstallUpdatePackage(context.Background(), packagePath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Version != "next" {
		t.Fatalf("version=%q", result.Version)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("target=%q", data)
	}
	backup, err := os.ReadFile(filepath.Join(result.BackupDir, "web", "assets", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != "old" {
		t.Fatalf("backup=%q", backup)
	}
	active := filepath.Join(paths.ConfigDir, "updates", "runtime", "active")
	persisted, err := os.ReadFile(filepath.Join(active, "web", "assets", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	if string(persisted) != "new" {
		t.Fatalf("persisted=%q", persisted)
	}
	if versionData, err := os.ReadFile(filepath.Join(active, "version")); err != nil || string(versionData) != "next\n" {
		t.Fatalf("persisted version=%q err=%v", versionData, err)
	}

	secondPackage := filepath.Join(root, "update-2.zip")
	if err := writeTestUpdatePackage(secondPackage, "next-2", "web/assets/extra.js", []byte("extra")); err != nil {
		t.Fatal(err)
	}
	if _, err := flowpan.InstallUpdatePackage(context.Background(), secondPackage); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(active, "web", "assets", "app.css")); err != nil || string(data) != "new" {
		t.Fatalf("cumulative app.css=%q err=%v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(active, "web", "assets", "extra.js")); err != nil || string(data) != "extra" {
		t.Fatalf("cumulative extra.js=%q err=%v", data, err)
	}
}

func TestInstallUpdatePackageRejectsSameVersion(t *testing.T) {
	root := t.TempDir()
	paths := core.Paths{
		Root:      root,
		ConfigDir: filepath.Join(root, "config"),
		LogsDir:   filepath.Join(root, "logs"),
		MediaDir:  filepath.Join(root, "media"),
		WebDir:    filepath.Join(root, "web"),
	}
	for _, dir := range []string{paths.ConfigDir, paths.LogsDir, paths.MediaDir, paths.WebDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	packagePath := filepath.Join(root, "update.zip")
	if err := writeTestUpdatePackage(packagePath, buildversion.Current().Version, "web/assets/app.css", []byte("new")); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths}
	if _, err := flowpan.InstallUpdatePackage(context.Background(), packagePath); err == nil {
		t.Fatal("expected same-version error")
	}
}

func writeTestUpdatePackage(filename string, version string, rel string, data []byte) error {
	file, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	writer := zip.NewWriter(file)
	defer func() { _ = writer.Close() }()

	sum := sha256.Sum256(data)
	manifest := UpdateManifest{
		Version: version,
		Files: []UpdateManifestFile{{
			Path:   rel,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(data)),
		}},
	}
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	mw, err := writer.Create("manifest.json")
	if err != nil {
		return err
	}
	if _, err := mw.Write(manifestData); err != nil {
		return err
	}
	fw, err := writer.Create(rel)
	if err != nil {
		return err
	}
	_, err = fw.Write(data)
	return err
}
