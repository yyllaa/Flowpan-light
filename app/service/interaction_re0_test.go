package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInteractionRE0TitleSelectionAndDirectUnlock(t *testing.T) {
	unlockCalls := 0
	broker := func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/resources":
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if payload["tmdb_id"] != "1" || payload["resource_type"] != "tv" {
				t.Errorf("wrong selected media: %+v", payload)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":[{"slug":"paid","pan_type":"115","title":"盗墓笔记","unlock_points":2},{"slug":"free","pan_type":"115","title":"盗墓笔记","unlock_points":0},{"slug":"other","pan_type":"123","unlock_points":0}]}`))
		case "/resources/unlock":
			unlockCalls++
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"success":false}`))
		default:
			t.Errorf("unexpected broker request: %s", r.URL.Path)
		}
	}
	f := re0Fixture(t, broker)
	tmdb := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/search/multi" || r.URL.Query().Get("query") != "盗墓笔记" {
			t.Errorf("wrong search: %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"results":[{"id":9,"media_type":"person","name":"person"},{"id":1,"media_type":"tv","name":"盗墓笔记","first_air_date":"2015-01-01"}]}`))
	}))
	t.Cleanup(tmdb.Close)
	original := http.DefaultTransport
	http.DefaultTransport = tmdb.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = original })
	f.config.OrganizeTMDBDomain = strings.TrimPrefix(tmdb.URL, "https://")
	f.config.OrganizeTMDBAPIKey = "fixture-key"
	msg := InteractionInboundMessage{Channel: "telegram", Sender: "one", ChatID: "group", Text: "盗墓笔记"}
	run := func(text string) InteractionTask {
		msg.Text = text
		task, err := f.ProcessInteractionMessage(context.Background(), msg, "")
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		if task.Stage != "re0" {
			t.Fatalf("not RE0: %+v", task)
		}
		return task
	}
	if task := run("盗墓笔记"); !strings.Contains(task.Message, "1. 盗墓笔记 (2015)") {
		t.Fatal(task.Message)
	}
	if task := run("选择1"); !strings.Contains(task.Message, "0积分") || strings.Contains(task.Message, "3.") {
		t.Fatal(task.Message)
	}
	// Other users must not inherit a group member's selection.
	other := msg
	other.Sender = "two"
	other.Text = "2"
	if task, err := f.ProcessInteractionMessage(context.Background(), other, ""); err == nil || !strings.Contains(task.Message, "没有有效搜索结果") || unlockCalls != 0 {
		t.Fatal("group selection leaked")
	}
	msg.Text = "2"
	if task, err := f.ProcessInteractionMessage(context.Background(), msg, ""); err == nil || !strings.Contains(task.Message, "HTTP 502") {
		t.Fatal("resource selection must unlock immediately and report failure")
	}
	if _, err := f.ProcessInteractionMessage(context.Background(), msg, ""); err == nil || unlockCalls != 1 {
		t.Fatal("paid unlock retried")
	}
	run("搜盗墓笔记")
	run("取消")
	if loadInteractionState(f.paths, interactionRE0SessionKey(msg)) != "" {
		t.Fatal("cancel left selection")
	}
}

func TestInteractionRE0ExpiredAndUnauthorized(t *testing.T) {
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) { t.Fatal("must not make broker requests") })
	msg := InteractionInboundMessage{Channel: "telegram", Sender: "one", Text: "1"}
	session := interactionRE0Session{CreatedAt: time.Now().Add(-11 * time.Minute).Unix(), Stage: "resources", Resources: []map[string]any{{"slug": "old"}}}
	_ = saveInteractionState(f.paths, interactionRE0SessionKey(msg), jsonCompact(session))
	if task, err := f.ProcessInteractionMessage(context.Background(), msg, ""); err == nil || !strings.Contains(task.Message, "已过期") {
		t.Fatal("expired selection accepted")
	}
	_ = f.saveRE0(RE0Config{Enabled: true})
	msg.Text = "盗墓笔记"
	if task, err := f.ProcessInteractionMessage(context.Background(), msg, ""); err == nil || !strings.Contains(task.Message, "授权 RE0") {
		t.Fatal("missing auth not reported")
	}
}

func TestInteractionRE0SearchErrorsHideKey(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer s.Close()
	c := &organizeTMDBClient{httpClient: s.Client(), baseURL: s.URL, apiKey: "private-key"}
	_, err := searchInteractionRE0Media(context.Background(), c, "盗墓笔记")
	if err == nil || strings.Contains(err.Error(), "private-key") {
		t.Fatal("search error invalid")
	}
}
