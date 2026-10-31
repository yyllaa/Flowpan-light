package service

import (
	"context"
	"encoding/json"
	"flowpan/app/core"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrganizeAITitleAlias(t *testing.T) {
	for _, tc := range []struct{ name, payload, want string }{
		{"real_gateway_response", `{"title":"神奇动物：邓布利多之谜","original_title":"Fantastic Beasts: The Secrets of Dumbledore","year":2022,"type":"movie","resolution":"2160p","source":"Blu-Ray","codec":"HEVC","confidence":0.99}`, "神奇动物：邓布利多之谜"},
		{"canonical_name_wins", `{"name":"标准片名","title":"其他片名"}`, "标准片名"},
		{"blank_name_fallback", `{"name":"  ","title":"  测试片名  "}`, "测试片名"},
		{"null_name_fallback", `{"name":null,"title":"测试片名"}`, "测试片名"},
		{"empty_remains_empty", `{"title":"  "}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseOrganizeAIResult(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tc.want {
				t.Fatalf("name=%q want=%q", got.Name, tc.want)
			}
		})
	}
}

func TestOrganizeAITitleCacheAvoidsCircuit(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": `{"title":"神奇动物：邓布利多之谜","year":2022,"type":"movie","confidence":0.99}`}}}})
	}))
	defer server.Close()
	rt := organizeRuntime{paths: core.Paths{ConfigDir: t.TempDir()}, ai: &organizeAIClient{httpClient: server.Client(), baseURL: server.URL, model: "fixture", apiKey: "fixture"}, aiCircuit: &organizeAICircuit{}}
	input := "神奇动物(系列)/神奇动物：邓布利多之谜/Fantastic Beasts The Secrets of Dumbledore 2022.mkv"
	for i := 0; i < 6; i++ {
		got := rt.applyAI(context.Background(), organizeVideoInfo{Name: "local title", Type: "movie", Size: 100}, input)
		if !strings.Contains(got.Name, "邓布利多") || got.Year != "2022" {
			t.Errorf("call %d: response rejected: %+v", i+1, got)
		}
	}
	failures, open := rt.aiCircuitState()
	t.Logf("calls=6 outgoing=%d failures=%d circuit_open=%t", requests, failures, open)
	if requests != 1 || failures != 0 || open {
		t.Fatalf("expected one outgoing request then persistent cache hits")
	}
	// A fresh runtime must use the same disk cache without an outgoing request.
	rt.aiCircuit = &organizeAICircuit{}
	rt.applyAI(context.Background(), organizeVideoInfo{Name: "local title", Type: "movie", Size: 100}, input)
	if requests != 1 {
		t.Fatalf("restart repeated outgoing request: %d", requests)
	}
}
