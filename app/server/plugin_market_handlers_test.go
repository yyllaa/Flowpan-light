package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"flowpan/app/plugins"
)

type pluginMarketTestResponse struct {
	Code int `json:"code"`
	Data struct {
		Sources       []plugins.Source       `json:"sources"`
		Catalog       []plugins.CatalogItem  `json:"catalog"`
		Installations []plugins.Installation `json:"installations"`
	} `json:"data"`
	Msg string `json:"msg"`
}

func TestPluginMarketUsesBuiltinSourceOnly(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)

	response := pluginMarketRequest(t, s, http.MethodGet, "/api/plugins/market", nil)
	if response.Code != 200 {
		t.Fatalf("market code = %d, message = %q", response.Code, response.Msg)
	}
	if len(response.Data.Sources) != 1 || response.Data.Sources[0].Kind != plugins.SourceKindBuiltin {
		t.Fatalf("market sources = %#v", response.Data.Sources)
	}
	if len(response.Data.Catalog) != len(plugins.BuiltinIndex().Plugins) {
		t.Fatalf("market catalog length = %d, want %d", len(response.Data.Catalog), len(plugins.BuiltinIndex().Plugins))
	}
	for _, item := range response.Data.Catalog {
		if item.Source.Kind != plugins.SourceKindBuiltin {
			t.Fatalf("catalog source = %#v", item.Source)
		}
	}

	builtinSourceID := response.Data.Sources[0].ID
	body := []byte(`{"source_id":` + jsonNumber(builtinSourceID) + `,"plugin_id":"strm-url"}`)
	installed := pluginMarketRequest(t, s, http.MethodPost, "/api/plugins/market/install", body)
	if installed.Code != 200 {
		t.Fatalf("install code = %d, message = %q", installed.Code, installed.Msg)
	}

	response = pluginMarketRequest(t, s, http.MethodGet, "/api/plugins/market", nil)
	if len(response.Data.Installations) != 1 {
		t.Fatalf("installations = %#v", response.Data.Installations)
	}
	installation := response.Data.Installations[0]
	if installation.PluginID != "strm-url" || installation.State != plugins.InstallStateInstalled {
		t.Fatalf("installation = %#v", installation)
	}
	if _, err := os.Stat(filepath.Join(s.paths.ConfigDir, plugins.DatabaseName)); err != nil {
		t.Fatalf("plugin database stat error = %v", err)
	}
	if _, err := os.Stat(installation.DataDir); err != nil {
		t.Fatalf("plugin data dir stat error = %v", err)
	}
	if _, err := os.Stat(installation.PackageDir); err != nil {
		t.Fatalf("plugin package dir stat error = %v", err)
	}
}

func TestPluginMarketRejectsForeignSourceID(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)

	response := pluginMarketRequest(t, s, http.MethodGet, "/api/plugins/market", nil)
	body := []byte(`{"source_id":` + jsonNumber(response.Data.Sources[0].ID+1) + `,"plugin_id":"strm-url"}`)
	installed := pluginMarketRequest(t, s, http.MethodPost, "/api/plugins/market/install", body)
	if installed.Code != http.StatusBadRequest {
		t.Fatalf("install code = %d, message = %q", installed.Code, installed.Msg)
	}
	if installed.Msg != "仅支持内置插件源" {
		t.Fatalf("install message = %q", installed.Msg)
	}
}

func pluginMarketRequest(t *testing.T, s *server, method string, target string, body []byte) pluginMarketTestResponse {
	t.Helper()
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("%s %s status = %d, body = %s", method, target, recorder.Code, recorder.Body.String())
	}
	var payload pluginMarketTestResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %s %s response: %v", method, target, err)
	}
	return payload
}

func jsonNumber(value int64) string {
	return strconv.FormatInt(value, 10)
}
