package tests

import (
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestConfigRoundTrip(t *testing.T) {
	tempDir := t.TempDir()
	paths, err := core.NewPaths(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{
		CookieFilePath:                 filepath.Join(tempDir, "custom-cookies.txt"),
		Device:                         "os_windows",
		APIWaitTime:                    2.5,
		UseOpenAPI:                     true,
		OpenAppID:                      100195129,
		OpenAccessToken:                "access-token",
		OpenRefreshToken:               "refresh-token",
		OpenTokenUpdatedAt:             1234567890,
		StrmDownloadSubtitles:          true,
		StrmDownloadMetadata:           true,
		StrmDownloadImages:             true,
		StrmRequestInterval:            1.7,
		StrmIncrementalIntervalMinutes: 40,
		EmbyBypassLavfProbe:            true,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Device != cfg.Device ||
		loaded.OpenAppID != cfg.OpenAppID ||
		loaded.OpenTokenUpdatedAt != cfg.OpenTokenUpdatedAt ||
		loaded.APIWaitTime != cfg.APIWaitTime ||
		loaded.StrmDownloadSubtitles != cfg.StrmDownloadSubtitles ||
		loaded.StrmDownloadMetadata != cfg.StrmDownloadMetadata ||
		loaded.StrmDownloadImages != cfg.StrmDownloadImages ||
		loaded.StrmRequestInterval != cfg.StrmRequestInterval ||
		loaded.StrmIncrementalIntervalMinutes != cfg.StrmIncrementalIntervalMinutes ||
		loaded.EmbyBypassLavfProbe != cfg.EmbyBypassLavfProbe ||
		loaded.UseOpenAPI != cfg.UseOpenAPI ||
		loaded.CookieFilePath != cfg.CookieFilePath {
		t.Fatalf("配置回读不一致：%+v", loaded)
	}
}

func TestDevicesNotEmpty(t *testing.T) {
	if _, ok := p115.AvailableDevices[core.DefaultDevice]; !ok {
		t.Fatalf("默认设备不存在：%s", core.DefaultDevice)
	}
}

func TestSaveCookiesFileCreatesParentDir(t *testing.T) {
	client, err := p115.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "nested", "115-cookies.txt")
	if err := client.SaveCookiesFile(filename); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filename); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultHomeEnvOverride(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.Setenv("FLOWPAN_HOME", tempDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Unsetenv("FLOWPAN_HOME") }()
	if got := core.DefaultHome(); got != tempDir {
		t.Fatalf("期望 %s，实际 %s", tempDir, got)
	}
}

func TestDefaultHomePointsToProjectConfig(t *testing.T) {
	_ = os.Unsetenv("FLOWPAN_HOME")
	expected := filepath.Join(projectRootForTest(t), "config")
	if got := core.DefaultHome(); got != expected {
		t.Fatalf("期望 %s，实际 %s", expected, got)
	}
}

func projectRootForTest(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}
