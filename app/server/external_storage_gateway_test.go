package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestExternalStorage115RouteAutoDriver(t *testing.T) {
	driver, action, ok := externalStorage115Route("/api/v1/storage/115/auto/dir/list", core.Config{})
	if !ok || driver != externalStorageDriverCookie || action != "dir/list" {
		t.Fatalf("cookie auto route driver=%q action=%q ok=%v", driver, action, ok)
	}
	driver, action, ok = externalStorage115Route("/api/v1/storage/115/auto/dir/list", core.Config{
		UseOpenAPI:       true,
		OpenAppID:        1001,
		OpenRefreshToken: "refresh-token",
	})
	if !ok || driver != externalStorageDriverOpen || action != "dir/list" {
		t.Fatalf("open auto route driver=%q action=%q ok=%v", driver, action, ok)
	}
}

func TestExternalStorage115AuthorizationUsesIndependentTokenAndScopes(t *testing.T) {
	cfg := core.Config{
		ExternalAPIEnabled:   true,
		ExternalAPIToken:     "external-secret",
		ExternalAPIScopes:    "read,write",
		StrmEventNotifyToken: "event-secret",
	}
	cases := []struct {
		name       string
		header     string
		scope      externalStorageScope
		wantStatus int
	}{
		{name: "bearer ok", header: "Bearer external-secret", scope: externalStorageScopeRead, wantStatus: http.StatusOK},
		{name: "event token rejected", header: "Bearer event-secret", scope: externalStorageScopeRead, wantStatus: http.StatusUnauthorized},
		{name: "scope denied", header: "Bearer external-secret", scope: externalStorageScopeDelete, wantStatus: http.StatusForbidden},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/storage/115/cookie/usage", nil)
			req.Header.Set("Authorization", tt.header)
			rec := httptest.NewRecorder()
			ok := externalStorage115Authorized(rec, req, cfg, tt.scope)
			if tt.wantStatus == http.StatusOK {
				if !ok || rec.Code != http.StatusOK {
					t.Fatalf("authorized=%v code=%d", ok, rec.Code)
				}
				return
			}
			if ok || rec.Code != tt.wantStatus {
				t.Fatalf("authorized=%v code=%d want %d body=%s", ok, rec.Code, tt.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestExternalStorage115HandlerRejectsDisabledBeforeService(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{ExternalAPIEnabled: false}); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(t.TempDir(), "flowpan.log")
	s := &server{paths: paths, runtimeLogFile: logFile}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/storage/115/cookie/usage", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer whatever")
	req.Header.Set("User-Agent", "sdk-test")
	rec := httptest.NewRecorder()
	s.handleExternalStorage115(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logText := string(logData)
	for _, want := range []string{"[external-api][115]", "driver=cookie", "action=usage", "状态=403", "ua=sdk-test"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("log missing %q: %s", want, logText)
		}
	}
}
