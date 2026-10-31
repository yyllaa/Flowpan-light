package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestAIDirectoryCustomDoesNotUseVendorCatalog(t *testing.T) {
	if got := InferAIProvider("https://opencode.ai/zen/go/v1"); got != "custom" {
		t.Fatalf("InferAIProvider() = %q, want custom", got)
	}
	if got := modelsDevProviderID("custom", "https://opencode.ai/zen/go/v1", ""); got != "" {
		t.Fatalf("custom API should use its own model list, got %q", got)
	}
}

func TestCachedRemoteAIModelsSurviveRefreshFailure(t *testing.T) {
	flowpan := &Flowpan{paths: core.Paths{ConfigDir: t.TempDir()}}
	req := AIModelListRequest{
		Provider:      "opencode",
		BaseURL:       "https://opencode.ai/zen/go/v1",
		BaseURLPreset: "opencode-go",
	}
	flowpan.writeCachedRemoteAIModels(req, []AIModelDirectoryEntry{
		{ID: "deepseek-v4-flash", Name: "deepseek-v4-flash", Source: "remote", Transport: "openai"},
	})
	models, ok := flowpan.readCachedRemoteAIModels(req)
	if !ok {
		t.Fatal("expected cached models to be readable")
	}
	if len(models) != 1 || models[0].ID != "deepseek-v4-flash" || models[0].Source != "cache" {
		t.Fatalf("cached models = %#v", models)
	}
}

func TestListAIModelsUsesProviderCacheOnlyAfterForcedRefreshFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer server.Close()

	flowpan := &Flowpan{paths: core.Paths{ConfigDir: t.TempDir()}}
	req := AIModelListRequest{
		Provider:      "opencode",
		BaseURL:       server.URL,
		BaseURLPreset: "opencode-go",
		APIKey:        "key",
		ForceRefresh:  true,
	}
	flowpan.writeCachedRemoteAIModels(req, []AIModelDirectoryEntry{
		{ID: "cached-model", Name: "cached-model", Source: "remote", Transport: "openai"},
	})

	response := flowpan.ListAIModels(context.Background(), req)
	if response.Source != "cache" || len(response.Models) == 0 || response.Models[0].ID != "cached-model" {
		t.Fatalf("response = %#v", response)
	}
}

func TestListAIModelsForcedRefreshUsesConfiguredProxy(t *testing.T) {
	proxyCalled := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.String(), "models.dev") {
			http.Error(w, "skip catalog", http.StatusBadGateway)
			return
		}
		proxyCalled = true
		if r.URL.String() != "http://models.example/v1/models" {
			t.Fatalf("proxied URL = %q", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"proxied-model"}]}`))
	}))
	defer proxy.Close()

	flowpan := &Flowpan{
		paths:  core.Paths{ConfigDir: t.TempDir()},
		config: core.Config{HTTPProxy: proxy.URL},
	}
	response := flowpan.ListAIModels(context.Background(), AIModelListRequest{
		Provider:     "opencode",
		BaseURL:      "http://models.example/v1",
		APIKey:       "key",
		ForceRefresh: true,
		UseProxy:     true,
	})
	if !proxyCalled {
		t.Fatal("expected model refresh to use configured proxy")
	}
	if response.Source != "remote" || len(response.Models) == 0 || response.Models[0].ID != "proxied-model" {
		t.Fatalf("response = %#v", response)
	}
}

func TestListAIModelsDoesNotCallRemoteWithoutForceRefresh(t *testing.T) {
	remoteCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteCalled = true
		http.Error(w, "should not be called", http.StatusBadGateway)
	}))
	defer server.Close()

	flowpan := &Flowpan{paths: core.Paths{ConfigDir: t.TempDir()}}
	response := flowpan.ListAIModels(context.Background(), AIModelListRequest{
		Provider:      "custom",
		BaseURL:       server.URL,
		BaseURLPreset: "",
		APIKey:        "key",
		ForceRefresh:  false,
	})
	if remoteCalled {
		t.Fatal("non-forced model lookup should not call remote /models")
	}
	if response.Source != "preset" {
		t.Fatalf("source = %q, want preset", response.Source)
	}
}
