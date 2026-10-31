package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"flowpan/app/core"
)

func re0Fixture(t *testing.T, handler http.HandlerFunc) *Flowpan {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	dir := t.TempDir()
	f := &Flowpan{paths: core.Paths{ConfigDir: dir, ConfigFile: filepath.Join(dir, "config.db")}, re0Endpoint: s.URL}
	if err := f.saveRE0(RE0Config{Enabled: true, Method: "daily", Cron: "0 0 8 * * *", AccessToken: "old-access", RefreshToken: "old-refresh"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRE0OAuthStatePersistenceAndMasking(t *testing.T) {
	var calls atomic.Int32
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/oauth/token" || body["code"] != "fixture-code" || body["redirect_uri"] != "http://localhost/plugin" {
			t.Errorf("wrong token request: %s %+v", r.URL.Path, body)
		}
		_, _ = w.Write([]byte(`{"success":true,"code":200,"data":{"access_token":"new-access","refresh_token":"new-refresh"}}`))
	})
	link, err := f.RE0AuthorizeURL("http://localhost/plugin")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(link)
	state := u.Query().Get("state")
	if len(state) != 48 || u.Query().Get("scope") != "meta query unlock write vip" {
		t.Fatalf("bad authorize query: %s", link)
	}
	if err := f.RE0Exchange(context.Background(), "fixture-code", "wrong"); err == nil || calls.Load() != 0 {
		t.Fatal("invalid state accepted")
	}
	if err := f.RE0Exchange(context.Background(), "fixture-code", state); err != nil {
		t.Fatal(err)
	}
	if err := f.RE0Exchange(context.Background(), "fixture-code", state); err == nil || calls.Load() != 1 {
		t.Fatal("callback replay accepted")
	}
	public, _ := json.Marshal(f.RE0Config())
	if strings.Contains(string(public), "new-access") || strings.Contains(string(public), "new-refresh") {
		t.Fatal("credentials exposed")
	}
	if _, err := f.SaveRE0Config(RE0Config{Enabled: true, Scheduled: true, Method: "bet", Cron: "0 0 8 * * *", AccessToken: "forged"}); err != nil {
		t.Fatal(err)
	}
	if f.re0Config().AccessToken != "new-access" || f.re0Config().RefreshToken != "new-refresh" {
		t.Fatal("settings overwrote credentials")
	}
	loaded, err := core.LoadConfig(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	restored := &Flowpan{config: loaded}
	if !restored.RE0Config().Authorized || restored.re0Config().Method != "bet" {
		t.Fatal("credentials/settings did not persist")
	}
}

func TestRE0ConcurrentRefreshOnlyOnce(t *testing.T) {
	var refresh, me atomic.Int32
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path == "/oauth/refresh" {
			refresh.Add(1)
			if body["refresh_token"] != "old-refresh" {
				t.Error("wrong refresh token")
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"access_token":"fresh","refresh_token":"rotated"}}`))
			return
		}
		me.Add(1)
		if body["access_token"] == "old-access" {
			_, _ = w.Write([]byte(`{"success":false,"code":"OPENAPI_REFRESH_REQUIRED"}`))
			return
		}
		if body["access_token"] != "fresh" {
			t.Error("wrong replay token")
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"username":"fixture"}}`))
	})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.RE0Action(context.Background(), "me", "", "", ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if refresh.Load() != 1 || me.Load() != 9 || f.re0Config().RefreshToken != "rotated" {
		t.Fatalf("refresh=%d me=%d", refresh.Load(), me.Load())
	}
}

func TestRE0PayloadAndNoSideEffectRetry(t *testing.T) {
	var paths []string
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/checkin":
			if body["is_gambler"] != true {
				t.Error("bet not forwarded")
			}
		case "/resources":
			if body["resource_type"] != "tv" || body["tmdb_id"] != "34627" {
				t.Errorf("bad query: %+v", body)
			}
		case "/resources/unlock":
			if body["slug"] != "fixture-slug" {
				t.Error("wrong slug")
			}
			w.WriteHeader(502)
			_, _ = w.Write([]byte(`{"success":false,"code":502}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
	})
	c := f.re0Config()
	c.Method = "bet"
	if err := f.saveRE0(c); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RE0Action(context.Background(), "checkin", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RE0Action(context.Background(), "resources", "tv", "34627", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RE0Action(context.Background(), "unlock", "", "", "fixture-slug"); err == nil {
		t.Fatal("502 accepted")
	}
	if len(paths) != 3 {
		t.Fatalf("side-effect retried: %v", paths)
	}
	c.Enabled = false
	_ = f.saveRE0(c)
	if _, err := f.RE0Action(context.Background(), "checkin", "", "", ""); err == nil || len(paths) != 3 {
		t.Fatal("disabled plugin made a request")
	}
}
