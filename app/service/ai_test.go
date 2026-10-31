package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestNormalizeAIConfig(t *testing.T) {
	cfg := normalizeAIConfig(AIConfigPayload{
		OpenAIBaseURL:                " https://example.com/v1/ ",
		OpenAIModel:                  " model ",
		OpenAIAPIKey:                 " key ",
		OpenAIWireAPI:                "response",
		OpenAIReasoningEffort:        " XHIGH ",
		OpenAIDisableResponseStorage: true,
	})
	if cfg.OpenAIBaseURL != "https://example.com/v1" ||
		cfg.OpenAIModel != "model" ||
		cfg.OpenAIAPIKey != "key" ||
		cfg.OpenAIWireAPI != "responses" ||
		cfg.OpenAIReasoningEffort != "xhigh" ||
		!cfg.OpenAIDisableResponseStorage {
		t.Fatalf("unexpected config: %#v", cfg)
	}
}

func TestAIHTTPClientReusesMatchingNetworkConfig(t *testing.T) {
	first := newAIHTTPClientWithProxy(2*time.Second, false, "http://127.0.0.1:19001")
	second := newAIHTTPClientWithProxy(2*time.Second, false, "http://127.0.0.1:19001")
	if first != second {
		t.Fatal("matching AI network config should reuse the HTTP client")
	}
	if other := newAIHTTPClientWithProxy(2*time.Second, true, "http://127.0.0.1:19001"); other == first {
		t.Fatal("IPv4 fallback client must use an isolated HTTP client")
	}
}

func TestOrganizeAIRecognitionCacheScopeTracksProviderChain(t *testing.T) {
	base := AIConfigPayload{Primary: AIProviderConfig{
		BaseURL: "https://ai-one.example/v1",
		Model:   "shared-model",
		APIKey:  "first-key",
		WireAPI: "chat_completions",
	}}
	first := organizeAIRecognitionCacheScope(base)
	if first == "" || first != organizeAIRecognitionCacheScope(base) {
		t.Fatal("same AI provider chain should produce a stable cache scope")
	}
	changedEndpoint := base
	changedEndpoint.Primary.BaseURL = "https://ai-two.example/v1"
	if first == organizeAIRecognitionCacheScope(changedEndpoint) {
		t.Fatal("different endpoint must not reuse recognition cache")
	}
	changedWireAPI := base
	changedWireAPI.Primary.WireAPI = "responses"
	if first == organizeAIRecognitionCacheScope(changedWireAPI) {
		t.Fatal("different wire API must not reuse recognition cache")
	}
	changedSecret := base
	changedSecret.Primary.APIKey = "second-key"
	if first != organizeAIRecognitionCacheScope(changedSecret) {
		t.Fatal("API key rotation should retain the existing recognition cache")
	}
}

func TestAITextCallUsesProviderProxy(t *testing.T) {
	proxyCalled := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalled = true
		if r.URL.String() != "http://ai.example/v1/chat/completions" {
			t.Fatalf("proxied URL = %q", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer proxy.Close()

	cfg := normalizeAIConfig(AIConfigPayload{
		HTTPProxy: proxy.URL,
		Primary: AIProviderConfig{
			BaseURL:  "http://ai.example/v1",
			Model:    "test-model",
			APIKey:   "key",
			WireAPI:  "chat_completions",
			UseProxy: true,
		},
		TimeoutMS: 3000,
	})
	reply, info, err := runAITextWithFallback(context.Background(), cfg, "", "hello", 3000)
	if err != nil {
		t.Fatalf("runAITextWithFallback() error = %v; info=%#v", err, info)
	}
	if !proxyCalled {
		t.Fatal("expected AI text call to use configured proxy")
	}
	if reply != "ok" {
		t.Fatalf("reply = %q, want ok", reply)
	}
}

func TestNormalizeAIStatus(t *testing.T) {
	if normalizeAIStatus("assist") != "assist_use" {
		t.Fatal("assist should normalize to assist_use")
	}
	if normalizeAIStatus("force") != "force_use" {
		t.Fatal("force should normalize to force_use")
	}
	if normalizeAIStatus("bad") != "disabled" {
		t.Fatal("bad status should normalize to disabled")
	}
}

func TestSaveAIConfigKeepsSavedValuesWhenPayloadBlank(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			OrganizeOpenAIBaseURL:         "https://ai.example/v1",
			OrganizeOpenAIModel:           "saved-model",
			OrganizeOpenAIAPIKey:          "saved-key",
			OrganizeOpenAIWireAPI:         "responses",
			OrganizeOpenAIReasoningEffort: "xhigh",
		},
	}

	if _, err := f.SaveAIConfig(AIConfigPayload{}); err != nil {
		t.Fatal(err)
	}
	if f.config.OrganizeOpenAIBaseURL != "https://ai.example/v1" ||
		f.config.OrganizeOpenAIModel != "saved-model" ||
		f.config.OrganizeOpenAIAPIKey != "saved-key" ||
		f.config.OrganizeOpenAIWireAPI != "responses" ||
		f.config.OrganizeOpenAIReasoningEffort != "xhigh" {
		t.Fatalf("saved ai config was cleared: %#v", f.config)
	}
}

func TestSaveAIConfigKeepsSavedFallbackSecretWhenPayloadBlank(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			OrganizeOpenAIBaseURL:      "https://ai.example/v1",
			OrganizeOpenAIModel:        "saved-model",
			OrganizeOpenAIAPIKey:       "saved-key",
			OrganizeOpenAIWireAPI:      "responses",
			OrganizeAIFallbacksJSON:    encodeAIProviderFallbacks([]AIProviderConfig{{Name: "backup", BaseURL: "https://backup.example/v1", Model: "backup-model", APIKey: "backup-key", WireAPI: "chat_completions"}}),
			OrganizeAITimeoutMS:        defaultAITimeoutMS,
			OrganizeAISummaryTimeoutMS: defaultAISummaryTimeoutMS,
			OrganizeAICooldownSeconds:  defaultAICooldownSeconds,
		},
	}

	got, err := f.SaveAIConfig(AIConfigPayload{
		Primary: AIProviderConfig{
			Name:    "primary",
			BaseURL: "https://ai.example/v1",
			Model:   "saved-model",
			APIKey:  "saved-key",
			WireAPI: "responses",
		},
		Fallbacks: []AIProviderConfig{{
			Name:    "backup",
			BaseURL: "https://backup.example/v1",
			Model:   "backup-model",
			WireAPI: "chat_completions",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Fallbacks) != 1 || got.Fallbacks[0].APIKey != "backup-key" {
		t.Fatalf("fallback secret was not preserved: %#v", got.Fallbacks)
	}
}

func TestClassifyAIErrorDistinguishesFailureTypes(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantKind    string
		wantMessage string
	}{
		{
			name:        "bad gateway is upstream error",
			err:         &organizeAIHTTPError{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway"},
			wantKind:    aiErrorBadGateway,
			wantMessage: "网关",
		},
		{
			name:        "gateway timeout is timeout",
			err:         &organizeAIHTTPError{StatusCode: http.StatusGatewayTimeout, Status: "504 Gateway Timeout"},
			wantKind:    aiErrorTimeout,
			wantMessage: "超时",
		},
		{
			name:        "context timeout is timeout",
			err:         context.DeadlineExceeded,
			wantKind:    aiErrorTimeout,
			wantMessage: "超时",
		},
		{
			name:        "unauthorized is auth failed",
			err:         &organizeAIHTTPError{StatusCode: http.StatusUnauthorized, Status: "401 Unauthorized"},
			wantKind:    aiErrorAuthFailed,
			wantMessage: "鉴权",
		},
		{
			name:        "bad request is protocol mismatch",
			err:         &organizeAIHTTPError{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"},
			wantKind:    aiErrorProtocolMismatch,
			wantMessage: "协议",
		},
		{
			name:        "connection reset is network error",
			err:         errors.New("read tcp: wsarecv: An existing connection was forcibly closed by the remote host"),
			wantKind:    aiErrorNetwork,
			wantMessage: "网络",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyAIError(tt.err)
			if got.Kind != tt.wantKind {
				t.Fatalf("Kind = %q, want %q (%v)", got.Kind, tt.wantKind, got)
			}
			kind, message := friendlyAIError(tt.err)
			if kind != tt.wantKind {
				t.Fatalf("friendly kind = %q, want %q", kind, tt.wantKind)
			}
			if !strings.Contains(message, tt.wantMessage) {
				t.Fatalf("friendly message = %q, want contains %q", message, tt.wantMessage)
			}
		})
	}
}

func TestProbeAIRecognitionReportsGatewayAsUpstreamNotKeyError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer upstream.Close()
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{
		paths: paths,
		config: core.Config{
			OrganizeOpenAIBaseURL: upstream.URL,
			OrganizeOpenAIModel:   "test-model",
			OrganizeOpenAIAPIKey:  "valid-looking-key",
			OrganizeOpenAIWireAPI: "chat_completions",
		},
	}

	result := flowpan.ProbeAIRecognition(context.Background(), "西虹市首富")
	if result.AI.ErrorType != aiErrorBadGateway {
		t.Fatalf("AI.ErrorType = %q, want %q; message=%q", result.AI.ErrorType, aiErrorBadGateway, result.AI.Message)
	}
	if strings.Contains(result.AI.Message, "Key") || strings.Contains(result.AI.Message, "鉴权") {
		t.Fatalf("AI.Message = %q, should not look like API Key error", result.AI.Message)
	}
}

func TestProbeAIRecognitionReportsAuthFailureOnlyForUnauthorized(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer upstream.Close()
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{
		paths: paths,
		config: core.Config{
			OrganizeOpenAIBaseURL: upstream.URL,
			OrganizeOpenAIModel:   "test-model",
			OrganizeOpenAIAPIKey:  "bad-key",
			OrganizeOpenAIWireAPI: "chat_completions",
		},
	}

	result := flowpan.ProbeAIRecognition(context.Background(), "西虹市首富")
	if result.AI.ErrorType != aiErrorAuthFailed {
		t.Fatalf("AI.ErrorType = %q, want %q; message=%q", result.AI.ErrorType, aiErrorAuthFailed, result.AI.Message)
	}
	if !strings.Contains(result.AI.Message, "鉴权") {
		t.Fatalf("AI.Message = %q, want auth hint", result.AI.Message)
	}
}
