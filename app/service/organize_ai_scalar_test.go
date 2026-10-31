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

func TestOrganizeAIScalarReplay(t *testing.T) {
	for _, tc := range []struct{ name, payload, year, id string }{
		{"numeric_year", `{"name":"神奇动物：邓布利多之谜","year":2022,"type":"movie","confidence":0.99}`, "2022", ""},
		{"numeric_id", `{"name":"神奇动物：格林德沃之罪","year":"2018","tmdb_id":338952}`, "2018", "338952"},
		{"both_numeric", `{"name":"哈利·波特与魔法石","year":2001,"tmdb_id":671}`, "2001", "671"},
		{"strings", `{"name":"Test","year":" 2022 ","tmdb_id":" 338952 "}`, "2022", "338952"},
		{"null", `{"name":"Test","year":null,"tmdb_id":null}`, "", ""},
		{"missing", `{"name":"Test"}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseOrganizeAIResult(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			if got.Year != tc.year || got.TMDBID != tc.id {
				t.Fatalf("unexpected result: %+v", got)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if _, ok := fields["year"].(string); !ok {
				t.Fatalf("cache year must remain string: %s", encoded)
			}
		})
	}
}

func TestOrganizeAIScalarRejectsInvalid(t *testing.T) {
	for _, field := range []string{"year", "tmdb_id"} {
		for _, value := range []string{`true`, `{}`, `[]`, `2022.5`, `2.022e3`, `-1`} {
			t.Run(field+"_"+value, func(t *testing.T) {
				_, err := parseOrganizeAIResult(`{"name":"Test","` + field + `":` + value + `}`)
				if err == nil {
					t.Fatalf("accepted invalid %s=%s", field, value)
				}
			})
		}
	}
}

func TestOrganizeAIScalarWireAPIs(t *testing.T) {
	for _, wire := range []string{"chat", "responses"} {
		t.Run(wire, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				content := `{"name":"神奇动物：格林德沃之罪","year":2018,"tmdb_id":338952,"type":"movie","confidence":0.99}`
				if wire == "responses" {
					json.NewEncoder(w).Encode(map[string]any{"output_text": content})
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": content}}}})
			}))
			defer server.Close()
			client := &organizeAIClient{httpClient: server.Client(), baseURL: server.URL, model: "fixture", apiKey: "fixture"}
			if wire == "responses" {
				client.wireAPI = wire
			}
			got, err := client.recognize(context.Background(), "Fantastic Beasts The Crimes of Grindelwald 2018.mkv")
			if err != nil {
				t.Fatal(err)
			}
			if got.Year != "2018" || got.TMDBID != "338952" || requests != 1 {
				t.Fatalf("result=%+v requests=%d", got, requests)
			}
		})
	}
}

func TestOrganizeAIScalarCacheAvoidsCircuit(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": `{"name":"神奇动物：邓布利多之谜","year":2022,"type":"movie","confidence":0.99}`}}}})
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
