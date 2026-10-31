package service

import (
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
)

func TestNormalizeStrmInternalBaseURL(t *testing.T) {
	got, err := normalizeStrmInternalBaseURL(" http://192.168.9.16:8088/ ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "http://192.168.9.16:8088" {
		t.Fatalf("normalized URL = %q", got)
	}

	invalid := []string{
		"http://127.0.0.1:8080",
		"https://flowpan.example.com",
		"http://8.8.8.8:8088",
		"ftp://192.168.9.16:8088",
		"http://192.168.9.16:8088/d",
	}
	for _, value := range invalid {
		if _, err := normalizeStrmInternalBaseURL(value); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}

func TestStrmConfigKeepsSavedInternalBaseURL(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			StrmMediaExts:       core.DefaultStrmExts,
			StrmRequestInterval: 1.5,
		},
	}
	if err := f.SaveStrmConfig(StrmConfigPayload{
		MediaExts:       core.DefaultStrmExts,
		RequestInterval: 1.5,
		InternalBaseURL: "http://192.168.9.16:8088",
	}); err != nil {
		t.Fatal(err)
	}

	payload := f.StrmConfig("https://flowpan.example.com")
	if payload.InternalBaseURL != "http://192.168.9.16:8088" || payload.URLPrefix != "http://192.168.9.16:8088/d" {
		t.Fatalf("external request changed playback URL: %+v", payload)
	}
	if got, err := resolveStrmInternalBaseURL(f.Config().StrmInternalBaseURL, "http://127.0.0.1:8080"); err != nil || got != "http://192.168.9.16:8088" {
		t.Fatalf("scheduler resolution = %q, %v", got, err)
	}
}

func TestStrmConfigFollowsNewPrivateDeploymentAddress(t *testing.T) {
	f := &Flowpan{config: core.Config{StrmInternalBaseURL: "http://192.168.9.16:8088"}}
	payload := f.StrmConfig("http://192.168.100.168:8080")
	if payload.InternalBaseURL != "http://192.168.100.168:8080" || payload.URLPrefix != "http://192.168.100.168:8080/d" {
		t.Fatalf("private deployment address was not selected: %+v", payload)
	}
}

func TestSaveStrmConfigRejectsExternalBaseURL(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			StrmInternalBaseURL: "http://192.168.9.16:8088",
			StrmMediaExts:       core.DefaultStrmExts,
			StrmRequestInterval: 1.5,
		},
	}
	if err := f.SaveStrmConfig(StrmConfigPayload{
		MediaExts:       core.DefaultStrmExts,
		RequestInterval: 1.5,
		InternalBaseURL: "https://flowpan.example.com",
	}); err == nil {
		t.Fatal("expected external base URL to be rejected")
	}
	if got := f.Config().StrmInternalBaseURL; got != "http://192.168.9.16:8088" {
		t.Fatalf("saved base URL changed to %q", got)
	}
}

func TestInspectStrmInternalURLsUsesManifestWithoutCloudScan(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	p115Root := filepath.Join(home, "p115")
	for _, root := range []string{p115Root} {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p115File := filepath.Join(p115Root, "movie.strm")
	unrelatedFile := filepath.Join(p115Root, "external.strm")
	if err := os.WriteFile(p115File, []byte("http://127.0.0.1:8080/d/pick.mkv\r\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unrelatedFile, []byte("https://cdn.example.com/movie.mkv"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveStrmManifest(filepath.Join(paths.ConfigDir, "strm.db"), p115Root, strmManifest{Files: []string{"movie.strm", "external.strm", "missing.strm"}}); err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{paths: paths, config: core.Config{
		StrmInternalBaseURL: "http://192.168.100.168:8088",
		StrmLocalPath:       p115Root,
	}}
	result, err := f.InspectStrmInternalURLs(false)
	if err != nil {
		t.Fatal(err)
	}
	if result.TargetURL != "http://192.168.100.168:8088" || result.Scanned != 2 || result.Mismatched != 1 || result.Updated != 0 || result.Remaining != 1 || result.Missing != 1 || result.Failed != 0 {
		t.Fatalf("check result = %+v", result)
	}
	assertFileContent(t, p115File, "http://127.0.0.1:8080/d/pick.mkv\r\n")

	result, err = f.InspectStrmInternalURLs(true)
	if err != nil {
		t.Fatal(err)
	}
	if result.Mismatched != 1 || result.Updated != 1 || result.Remaining != 0 || result.Missing != 1 || result.Failed != 0 {
		t.Fatalf("repair result = %+v", result)
	}
	assertFileContent(t, p115File, "http://192.168.100.168:8088/d/pick.mkv\r\n")
	assertFileContent(t, unrelatedFile, "https://cdn.example.com/movie.mkv")
	second, err := f.InspectStrmInternalURLs(false)
	if err != nil {
		t.Fatal(err)
	}
	if second.Scanned != 2 || second.Mismatched != 0 || second.Updated != 0 || second.Missing != 1 || second.Failed != 0 {
		t.Fatalf("recheck result = %+v", second)
	}
}

func assertFileContent(t *testing.T, filename, want string) {
	t.Helper()
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != want {
		t.Fatalf("%s content = %q, want %q", filename, got, want)
	}
}
