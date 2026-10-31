package service

import (
	"reflect"
	"testing"
)

func TestAIProviderChoicesOnlyDeepseekAndCustom(t *testing.T) {
	entries := AIDirectoryProviders()
	ids := []string{}
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	t.Logf("providers=%v", ids)
	if !reflect.DeepEqual(ids, []string{"deepseek", "custom"}) {
		t.Fatalf("unexpected providers: %v", ids)
	}
	if entries[1].Name != "自定义 API" {
		t.Fatalf("custom label: %s", entries[1].Name)
	}
}

func TestAIProviderChoicesLegacyBecomesCustomWithoutLosingConnection(t *testing.T) {
	for _, id := range []string{"openai", "qwen", "dashscope", "moonshot", "zhipu", "siliconflow", "openrouter", "gemini", "groq", "together", "opencode", "ollama", "lmstudio"} {
		t.Run(id, func(t *testing.T) {
			before := AIProviderConfig{Name: "saved", Provider: id, BaseURL: "https://fixture.example/v1", Model: "saved-model", APIKey: "fixture-key", WireAPI: "responses", UseProxy: true}
			got := normalizeAIProvider(before)
			if got.Provider != "custom" {
				t.Fatalf("provider=%q want custom", got.Provider)
			}
			before.Provider = "custom"
			if !reflect.DeepEqual(got, before) {
				t.Fatal("connection changed during migration")
			}
			if got := presetAIModels(id); len(got) != 0 {
				t.Fatalf("removed provider still has %d preset models", len(got))
			}
		})
	}
}

func TestAIProviderChoicesInference(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"https://api.deepseek.com/v1", "deepseek"},
		{"https://openrouter.ai/api/v1", "custom"},
		{"http://127.0.0.1:11434/v1", "custom"},
		{"https://deepseek.example/v1", "custom"},
		{"", ""},
	} {
		if got := InferAIProvider(tc.url); got != tc.want {
			t.Errorf("%s -> %s, want %s", tc.url, got, tc.want)
		}
	}
	if got := modelsDevProviderID("custom", "https://opencode.ai/zen/go/v1", "opencode-go"); got != "" {
		t.Errorf("removed provider catalog: %s", got)
	}
}
