package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

func fuseTestRequest(t *testing.T, s *server, method, body string) (int, service.FuseConfig) {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleFuseConfig(w, httptest.NewRequest(method, "/api/config/fuse", strings.NewReader(body)))
	var result struct {
		Code int `json:"code"`
		Data struct {
			Config service.FuseConfig `json:"config"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return result.Code, result.Data.Config
}

func TestFuseSettingsRoundTripAndIsolation(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	home := t.TempDir()
	s := &server{paths: core.Paths{ConfigDir: home}}
	code, cfg := fuseTestRequest(t, s, "GET", "")
	if code != 200 || cfg.Enabled || cfg.Writable || cfg.PollSeconds != 0 || cfg.CacheBytes != 1<<30 || cfg.DiskCacheBytes != 8<<30 {
		t.Fatalf("defaults: %d %+v", code, cfg)
	}
	if _, err := os.Stat(s.fuseConfigFile()); !os.IsNotExist(err) {
		t.Fatal("GET wrote configuration")
	}
	cfg.Enabled = false
	cfg.Writable = true
	cfg.PanPath = "/测试/媒体"
	data, _ := json.Marshal(cfg)
	code, got := fuseTestRequest(t, s, "POST", string(data))
	if code != 200 || got != cfg {
		t.Fatalf("save: %d %+v", code, got)
	}
	// Saving again must replace the existing file on Windows as well as Linux.
	cfg.PanPath = "/测试/新目录"
	data, _ = json.Marshal(cfg)
	code, got = fuseTestRequest(t, s, "POST", string(data))
	if code != 200 || got != cfg {
		t.Fatalf("replace: %d %+v", code, got)
	}
	reopened := &server{paths: s.paths}
	code, got = fuseTestRequest(t, reopened, "GET", "")
	if code != 200 || got != cfg {
		t.Fatalf("reopen: %d %+v", code, got)
	}
	if s.flowpan != nil || reopened.flowpan != nil || s.fuseActive != nil {
		t.Fatal("config initialized cloud or mounted")
	}
	files, _ := os.ReadDir(home)
	if len(files) != 1 || files[0].Name() != "fuse.json" {
		t.Fatalf("unexpected files: %v", files)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(s.fuseConfigFile())
		if info.Mode().Perm() != 0600 {
			t.Fatal("config mode", info.Mode())
		}
	}
}

func TestFuseSettingsRejectInvalidWithoutOverwriting(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}}
	valid := `{"enabled":false,"pan_path":"/媒体","mountpoint":"/mnt/cloud","poll_seconds":60,"chunk_bytes":1048576,"cache_bytes":67108864}`
	if code, _ := fuseTestRequest(t, s, "POST", valid); code != 200 {
		t.Fatal(code)
	}
	original, _ := os.ReadFile(s.fuseConfigFile())
	for _, body := range []string{
		`null`, `{}`, valid + `{}`, strings.Replace(valid, `"enabled":false`, `"unknown":false`, 1),
		strings.Replace(valid, `"/媒体"`, `"relative"`, 1),
		strings.Replace(valid, `"/mnt/cloud"`, `"relative"`, 1),
		strings.Replace(valid, `:1048576`, `:1`, 1),
		strings.Replace(valid, `:67108864`, `:1`, 1),
		strings.Replace(valid, `:67108864`, `:1073741825`, 1),
		valid + strings.Repeat(" ", 65536),
	} {
		if code, _ := fuseTestRequest(t, s, "POST", body); code != 400 {
			t.Fatalf("accepted invalid body (length %d): %d", len(body), code)
		}
		data, _ := os.ReadFile(s.fuseConfigFile())
		if string(data) != string(original) {
			t.Fatal("invalid request changed saved config")
		}
	}
	if code, _ := fuseTestRequest(t, s, "DELETE", ""); code != 405 {
		t.Fatal(code)
	}
}

func TestFuseSettingsEnvironmentAndRuntimeStatus(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "custom.json")
	t.Setenv("FLOWPAN_FUSE_CONFIG", filename)
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}}
	if s.fuseConfigFile() != filename {
		t.Fatal("environment config ignored")
	}
	_, cfg := fuseTestRequest(t, s, "GET", "")
	cfg.Enabled = false
	data, _ := json.Marshal(cfg)
	if code, _ := fuseTestRequest(t, s, "POST", string(data)); code != 200 {
		t.Fatal(code)
	}
	cfg.Enabled = true
	get := func() map[string]any {
		b, _ := json.Marshal(s.fuseSettingsResponse(cfg))
		var result map[string]any
		_ = json.Unmarshal(b, &result)
		return result
	}
	if get()["mounted"] != false || get()["apply_required"] != true {
		t.Fatal("saved config presented as mounted")
	}
	s.fuseActive = &cfg
	if get()["mounted"] != true || get()["apply_required"] != false {
		t.Fatal("active config status incorrect")
	}
	cfg.Writable = !cfg.Writable
	// Copy the previously active config, rather than aliasing it to the edit.
	active := cfg
	active.Writable = !cfg.Writable
	s.fuseActive = &active
	if get()["apply_required"] != true {
		t.Fatal("changed configuration not marked pending")
	}
	s.fuseActive = nil
	if runtime.GOOS != "linux" {
		data, _ = json.Marshal(cfg)
		if err := saveFuseSettings(filename, data); err != nil {
			t.Fatal(err)
		}
		if _, err := s.startFuse(); err == nil {
			t.Fatal("unsupported platform mounted")
		}
		if s.flowpan != nil {
			t.Fatal("unsupported platform initialized cloud")
		}
	}
}

func TestFuseSettingsAuthAndCSRF(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}, authSessions: map[string]authSession{
		"fuse-session": {Username: "admin", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: "fuse-csrf"},
	}}
	handler := s.authMiddleware(http.HandlerFunc(s.handleFuseConfig))
	for _, tc := range []struct {
		method        string
		session, csrf bool
		status        int
	}{
		{"GET", false, false, 401}, {"POST", false, false, 401}, {"POST", true, false, 403}, {"GET", true, false, 200},
	} {
		r := httptest.NewRequest(tc.method, "/api/config/fuse", nil)
		if tc.session {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fuse-session"})
		}
		if tc.csrf {
			r.Header.Set(authCSRFHeaderName, "fuse-csrf")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body.String())
		}
	}
}
