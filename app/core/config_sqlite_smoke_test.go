package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteConfigSmoke(t *testing.T) {
	dir := t.TempDir()
	paths, err := NewPaths(dir)
	if err != nil {
		t.Fatal(err)
	}

	want := Config{
		CookieFilePath:                   filepath.Join(dir, "115-cookies.txt"),
		Device:                           "web",
		APIWaitTime:                      1.5,
		ExternalAPIEnabled:               true,
		ExternalAPIToken:                 "external-secret",
		ExternalAPIScopes:                "Read, write;upload|delete",
		UseOpenAPI:                       true,
		OpenAppID:                        12345,
		OpenAccessToken:                  "access-token",
		OpenRefreshToken:                 "refresh-token",
		OpenTokenUpdatedAt:               1234567890,
		Sub115Enabled:                    true,
		Sub115CookieFilePath:             filepath.Join(dir, "115-sub-cookies.txt"),
		Sub115Device:                     "ipad",
		Sub115ReceivePath:                "/FlowpanSub115",
		StrmEnabled:                      true,
		StrmLocalPath:                    filepath.Join(dir, "strm"),
		StrmPanPath:                      "/电影",
		StrmMediaExts:                    "mp4,mkv",
		StrmDownloadSubtitles:            true,
		StrmDownloadMetadata:             true,
		StrmDownloadImages:               true,
		StrmRequestInterval:              2,
		StrmIncrementalIntervalMinutes:   20,
		StrmInternalBaseURL:              "http://192.168.9.16:8088",
		StrmURLFormat:                    "pickname",
		EmbyBypassLavfProbe:              true,
		Plugin115RecycleScheduleEnabled:  true,
		Plugin115RecycleScheduleTime:     "04:20",
		Plugin115RecycleScheduleDays:     3,
		Plugin115RecycleScheduleAccounts: "main,sub115",
		Plugin115RecycleSchedulePassword: "123456",
		Plugin115RecycleMainPassword:     "111111",
		Plugin115RecycleSubPassword:      "222222",
		Plugin115SignScheduleEnabled:     true,
		Plugin115SignScheduleTime:        "08:30",
		Plugin115SignScheduleAccounts:    "main,sub115",
		OrganizeSourcePath:               "/FlowpanTransfer",
		OrganizeMoviePath:                "/电影",
		OrganizeTVPath:                   "/剧集",
		OrganizeMinVideoSizeMB:           100,
	}
	if err := SaveConfig(paths, want); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "SQLite format 3") {
		t.Fatalf("config.db 不是 SQLite 文件，文件头：%q", string(data[:16]))
	}

	got, err := LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		ok   bool
	}{
		{"device", got.Device == want.Device},
		{"api wait", got.APIWaitTime == want.APIWaitTime},
		{"external api", got.ExternalAPIEnabled && got.ExternalAPIToken == want.ExternalAPIToken && got.ExternalAPIScopes == DefaultExternalAPIScopes},
		{"open app", got.OpenAppID == want.OpenAppID && got.OpenTokenUpdatedAt == want.OpenTokenUpdatedAt},
		{"sub115", got.Sub115CookieFilePath == want.Sub115CookieFilePath && got.Sub115Device == want.Sub115Device && got.Sub115ReceivePath == want.Sub115ReceivePath},
		{"strm", got.StrmPanPath == want.StrmPanPath && got.StrmMediaExts == want.StrmMediaExts && got.StrmRequestInterval == want.StrmRequestInterval && got.StrmIncrementalIntervalMinutes == want.StrmIncrementalIntervalMinutes && got.StrmInternalBaseURL == want.StrmInternalBaseURL && got.StrmURLFormat == "pickname"},
		{"emby", got.EmbyBypassLavfProbe == want.EmbyBypassLavfProbe},
		{"plugins", got.Plugin115RecycleScheduleTime == want.Plugin115RecycleScheduleTime && got.Plugin115RecycleScheduleDays == want.Plugin115RecycleScheduleDays && got.Plugin115RecycleScheduleAccounts == want.Plugin115RecycleScheduleAccounts && got.Plugin115RecycleSchedulePassword == want.Plugin115RecycleSchedulePassword && got.Plugin115RecycleMainPassword == want.Plugin115RecycleMainPassword && got.Plugin115RecycleSubPassword == want.Plugin115RecycleSubPassword && got.Plugin115SignScheduleTime == want.Plugin115SignScheduleTime && got.Plugin115SignScheduleAccounts == want.Plugin115SignScheduleAccounts},
		{"organize", got.OrganizeSourcePath == want.OrganizeSourcePath && got.OrganizeMoviePath == want.OrganizeMoviePath && got.OrganizeTVPath == want.OrganizeTVPath && got.OrganizeMinVideoSizeMB == want.OrganizeMinVideoSizeMB},
		{"bools", got.UseOpenAPI && got.Sub115Enabled && got.StrmEnabled && got.StrmDownloadSubtitles && got.StrmDownloadMetadata && got.StrmDownloadImages && got.Plugin115RecycleScheduleEnabled && got.Plugin115SignScheduleEnabled},
	}
	for _, check := range checks {
		if !check.ok {
			t.Fatalf("config mismatch on %s: %+v", check.name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("不应该生成 config.json：%v", err)
	}
}

func TestNormalizeExternalAPIScopes(t *testing.T) {
	if got := NormalizeExternalAPIScopes("Read,write write;UPLOAD|delete unknown"); got != DefaultExternalAPIScopes {
		t.Fatalf("scopes=%q", got)
	}
	if got := NormalizeExternalAPIScopes("read,admin,delete"); got != "admin" {
		t.Fatalf("admin scopes=%q", got)
	}
}

func TestSaveConfigPreservesAuthWhenStaleConfigIsSaved(t *testing.T) {
	dir := t.TempDir()
	paths, err := NewPaths(dir)
	if err != nil {
		t.Fatal(err)
	}
	first := defaultConfig(paths)
	first.AuthUsername = "admin"
	first.AuthPasswordHash = "sha256:salt:hash"
	first.Device = "web"
	if err := SaveConfig(paths, first); err != nil {
		t.Fatal(err)
	}
	stale := defaultConfig(paths)
	stale.Device = "android"
	if err := SaveConfig(paths, stale); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthUsername != first.AuthUsername || got.AuthPasswordHash != first.AuthPasswordHash {
		t.Fatalf("auth config was not preserved: %+v", got)
	}
	if got.Device != "android" {
		t.Fatalf("expected other config to save, got device=%s", got.Device)
	}
}

func TestSaveConfigRemovesObsoleteKeys(t *testing.T) {
	dir := t.TempDir()
	paths, err := NewPaths(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := openConfigDB(paths)
	if err != nil {
		t.Fatal(err)
	}
	obsoleteValues := map[string]string{
		"emby_direct_preheat":              "true",
		"interaction_transfer_target_path": "/旧目录",
		"organize_after_transfer":          "true",
		"plugin_sub115_enabled":            "true",
		"strm_download_media_exts":         "srt,jpg",
	}
	for key, value := range obsoleteValues {
		if _, err := db.Exec(`INSERT INTO config(key, value) VALUES(?, ?)`, key, value); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	_ = db.Close()

	if err := SaveConfig(paths, Config{}); err != nil {
		t.Fatal(err)
	}
	db, err = openConfigDB(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for key := range obsoleteValues {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM config WHERE key = ?`, key).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("废弃配置键 %s 未删除：%d", key, count)
		}
	}
}

func TestLoadConfigRemovesObsoleteKeys(t *testing.T) {
	dir := t.TempDir()
	paths, err := NewPaths(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := openConfigDB(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	obsoleteValues := map[string]string{
		"emby_direct_preheat":              "true",
		"interaction_transfer_target_path": "/旧目录",
		"organize_after_transfer":          "true",
		"plugin_sub115_enabled":            "true",
		"strm_download_media_exts":         "srt,jpg",
	}
	for key, value := range obsoleteValues {
		if _, err := db.Exec(`INSERT INTO config(key, value) VALUES(?, ?)`, key, value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO config(key, value) VALUES(?, ?)`, "device", "android"); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Device != "android" {
		t.Fatalf("正常配置未按原逻辑加载：device=%s", cfg.Device)
	}
	for key := range obsoleteValues {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM config WHERE key = ?`, key).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("启动加载后废弃配置键 %s 未删除：%d", key, count)
		}
	}
}

func TestNormalizeContainerDataDirValue(t *testing.T) {
	if got := normalizeContainerDataDirValue("config", "/app/config", true); got != "/config" {
		t.Fatalf("container config path should map to /config, got %s", got)
	}
	if got := normalizeContainerDataDirValue("logs", "/app/logs", true); got != "/logs" {
		t.Fatalf("container logs path should map to /logs, got %s", got)
	}
	if got := normalizeContainerDataDirValue("config", "/app/config", false); got != filepath.Clean("/app/config") {
		t.Fatalf("host path should stay unchanged, got %s", got)
	}
}

func TestNormalizeOrganizeSubtitleExts(t *testing.T) {
	got := normalizeOrganizeSubtitleExts("srt,nfo,jpg,ass,SUP,srt")
	if got != "srt,ass,sup" {
		t.Fatalf("unexpected subtitle ext list: %s", got)
	}
	if got := normalizeOrganizeSubtitleExts("nfo,jpg"); got != "srt,ass,ssa,sub,idx,sup,vtt,lrc,smi,sami,ttml,dfxp,stl,scc,mcc,cap,sbv,usf,rt,aqt,jss,mpl,mpl2,pjs,psb,mks" {
		t.Fatalf("empty subtitle ext list should fall back, got %s", got)
	}
	if got := normalizeOrganizeSubtitleExts("bif,smi,ttml"); got != "smi,ttml" {
		t.Fatalf("bif should be ignored, got %s", got)
	}
}
