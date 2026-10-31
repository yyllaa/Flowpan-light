package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"flowpan/app/core"
)

func TestCoreConfigReportsPersistedMainAccount(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.CookieString = "UID=123; CID=abc"
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	server, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer server.close()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/config/core", nil)
	server.handleCoreConfig(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	var payload struct {
		Code int            `json:"code"`
		Data coreConfigData `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Data.MainAccountConfigured {
		t.Fatal("persisted main account was not reported as configured")
	}
}
