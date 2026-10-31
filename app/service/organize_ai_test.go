package service

import (
	"context"
	"encoding/json"
	"flowpan/app/core"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseOrganizeAIResultNormalizesFields(t *testing.T) {
	result, err := parseOrganizeAIResult("```json\n{\"name\":\"Test Title\",\"year\":\"2025\",\"type\":\"TV\",\"season\":1,\"episode\":2,\"tmdb_id\":\"83533\",\"confidence\":1.2,\"reason\":\"ok\"}\n```")
	if err != nil {
		t.Fatal(err)
	}
	if result.Name != "Test Title" || result.Type != "tv" || result.Year != "2025" || result.TMDBID != "83533" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.Season == nil || *result.Season != 1 || result.Episode == nil || *result.Episode != 2 {
		t.Fatalf("season/episode not parsed: %+v", result)
	}
	if result.confidence() != 1 {
		t.Fatalf("confidence should be clamped to 1, got %.2f", result.confidence())
	}
}

func TestOrganizeAIGroupCacheKeepsCurrentEpisode(t *testing.T) {
	rt := organizeRuntime{aiGroupCache: map[string]organizeAIResult{}}
	season := 4
	episode := 1
	first := organizeVideoInfo{
		Name:            "Love Apartment",
		Year:            "2009",
		Type:            "tv",
		SeasonNum:       season,
		EpisodeNum:      episode,
		ParentName:      "Season 4",
		GrandParentName: "Love Apartment (2009)",
	}
	result := organizeAIResult{
		Name:    "Love Apartment",
		Year:    "2009",
		Type:    "tv",
		Season:  &season,
		Episode: &episode,
	}
	rt.rememberAIGroup(first, result)

	second := organizeVideoInfo{
		Name:            "Love Apartment",
		Year:            "2009",
		Type:            "tv",
		SeasonNum:       3,
		EpisodeNum:      12,
		ParentName:      "Season 3",
		GrandParentName: "Love Apartment (2009)",
	}
	cached, ok := rt.cachedAIGroup(second)
	if !ok {
		t.Fatal("expected series AI cache hit")
	}
	applied := applyOrganizeAIGroupResult(second, cached)
	if applied.SeasonNum != 3 || applied.EpisodeNum != 12 || applied.SeasonEpisode != "S03E12" {
		t.Fatalf("group cache should not copy cached episode: %+v", applied)
	}
}

func TestApplyOrganizeAIUsesGroupCacheForSeries(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": `{"name":"Love Apartment","year":"2009","type":"tv","season":4,"episode":1,"confidence":0.99}`}},
			},
		})
	}))
	defer server.Close()

	rt := organizeRuntime{
		paths:        core.Paths{ConfigDir: t.TempDir()},
		ai:           &organizeAIClient{httpClient: server.Client(), baseURL: server.URL, model: "test-model", apiKey: "key"},
		aiCircuit:    &organizeAICircuit{},
		aiGroupCache: map[string]organizeAIResult{},
	}
	first := rt.applyAI(context.Background(), organizeVideoInfo{
		Name:            "Love Apartment",
		Year:            "2009",
		Type:            "tv",
		SeasonNum:       4,
		EpisodeNum:      1,
		SeasonEpisode:   "S04E01",
		ParentName:      "Season 4",
		GrandParentName: "Love Apartment (2009)",
	}, "Love Apartment (2009)/Season 4/Love Apartment - S04E01.mp4")
	second := rt.applyAI(context.Background(), organizeVideoInfo{
		Name:            "Love Apartment",
		Year:            "2009",
		Type:            "tv",
		SeasonNum:       3,
		EpisodeNum:      12,
		SeasonEpisode:   "S03E12",
		ParentName:      "Season 3",
		GrandParentName: "Love Apartment (2009)",
	}, "Love Apartment (2009)/Season 3/Love Apartment - S03E12.mp4")

	if requests != 1 {
		t.Fatalf("expected one AI request, got %d", requests)
	}
	if first.EpisodeNum != 1 || second.EpisodeNum != 12 || second.SeasonEpisode != "S03E12" {
		t.Fatalf("unexpected episode data first=%+v second=%+v", first, second)
	}
}

func TestApplyOrganizeAIGroupLowConfidenceRetriesFourTimes(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": `{"name":"Unknown Series","year":"2009","type":"tv","season":1,"episode":1,"confidence":0.1}`}},
			},
		})
	}))
	defer server.Close()

	rt := organizeRuntime{
		paths:           core.Paths{ConfigDir: t.TempDir()},
		ai:              &organizeAIClient{httpClient: server.Client(), baseURL: server.URL, model: "test-model", apiKey: "key"},
		aiCircuit:       &organizeAICircuit{},
		aiGroupCache:    map[string]organizeAIResult{},
		aiGroupFailures: map[string]int{},
	}
	for episode := 1; episode <= organizeAIGroupMaxFailures+2; episode++ {
		input := fmt.Sprintf("Love Apartment (2009)/Season 1/Love Apartment - S01E%02d.mp4", episode)
		out := rt.applyAI(context.Background(), organizeVideoInfo{
			Name:            "Love Apartment",
			Year:            "2009",
			Type:            "tv",
			SeasonNum:       1,
			EpisodeNum:      episode,
			SeasonEpisode:   fmt.Sprintf("S01E%02d", episode),
			ParentName:      "Season 1",
			GrandParentName: "Love Apartment (2009)",
		}, input)
		if out.EpisodeNum != episode || out.SeasonEpisode != fmt.Sprintf("S01E%02d", episode) {
			t.Fatalf("low-confidence AI should keep local episode: %+v", out)
		}
	}
	if requests != organizeAIGroupMaxFailures {
		t.Fatalf("expected %d retries, got %d", organizeAIGroupMaxFailures, requests)
	}
}

func TestParseOrganizeAIResultMissingConfidenceDefaultsHighOnlyWithName(t *testing.T) {
	result, err := parseOrganizeAIResult(`{"name":"Test","year":"","type":"movie","season":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if result.confidence() != 1 {
		t.Fatalf("named result without confidence should be accepted, got %.2f", result.confidence())
	}
	result.Name = ""
	if result.confidence() != 0 {
		t.Fatalf("empty result should have zero confidence, got %.2f", result.confidence())
	}
}

func TestOrganizeAIRecognizeResponsesAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["store"] != false {
			t.Fatalf("store should be false, got %#v", payload["store"])
		}
		reasoning, ok := payload["reasoning"].(map[string]any)
		if !ok || reasoning["effort"] != "xhigh" {
			t.Fatalf("unexpected reasoning: %#v", payload["reasoning"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"output_text": `{"name":"Test Movie","year":"2026","type":"movie","season":null,"episode":null,"confidence":0.9}`,
		})
	}))
	defer server.Close()

	client := &organizeAIClient{
		httpClient:             server.Client(),
		baseURL:                server.URL,
		model:                  "gpt-5.5",
		apiKey:                 "test-key",
		wireAPI:                "responses",
		reasoningEffort:        "xhigh",
		disableResponseStorage: true,
	}
	result, err := client.recognize(context.Background(), "Test.Movie.2026.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if result.Name != "Test Movie" || result.Type != "movie" || result.Year != "2026" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestOrganizeAIRecognizeRetriesWithoutResponseFormat(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		requests++
		if requests == 1 {
			if _, ok := payload["response_format"]; !ok {
				t.Fatal("first request should include response_format")
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"response_format is not supported"}`))
			return
		}
		if _, ok := payload["response_format"]; ok {
			t.Fatal("fallback request should omit response_format")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": `{"name":"Off Campus","year":"2026","type":"tv","season":1,"episode":2,"confidence":0.95}`}},
			},
		})
	}))
	defer server.Close()

	client := &organizeAIClient{
		httpClient: server.Client(),
		baseURL:    server.URL,
		model:      "test-model",
		apiKey:     "test-key",
	}
	result, err := client.recognize(context.Background(), "Off Campus S01E02.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("requests=%d, want 2", requests)
	}
	if result.Name != "Off Campus" || result.Type != "tv" || result.Episode == nil || *result.Episode != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
}
