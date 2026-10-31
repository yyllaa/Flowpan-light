package tests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
	"flowpan/app/emby"
)

func TestEmbyProxyRedirectsToSTRMValue(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	strmRoot := filepath.Join(t.TempDir(), "strm")
	strmFile := filepath.Join(strmRoot, "Library", "Movie.strm")
	if err := os.MkdirAll(filepath.Dir(strmFile), 0o755); err != nil {
		t.Fatal(err)
	}
	wantLocation := "http://127.0.0.1:8080/d/abc123.mp4?/Movie.mp4"
	if err := os.WriteFile(strmFile, []byte(wantLocation+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Items" {
			t.Fatalf("unexpected upstream path: %s", r.URL.String())
		}
		if got := r.URL.Query().Get("Ids"); got != "123" {
			t.Fatalf("expected Ids=123, got %q", got)
		}
		if got := r.Header.Get("X-Emby-Token"); got != "secret-token" {
			t.Fatalf("expected injected api key, got %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{"Path": "/media/Library/Movie.strm"},
			},
		})
	}))
	defer upstream.Close()

	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmLocalPath:       strmRoot,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyAPIKey:          "secret-token",
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		StrmRequestInterval: 1.5,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	handler := emby.NewProxy(home, "http://127.0.0.1:8080", nil)
	req := httptest.NewRequest(http.MethodGet, "/Videos/123/stream.mp4", nil)
	req.Host = "127.0.0.1:8081"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != wantLocation {
		t.Fatalf("unexpected redirect location: %s", got)
	}
}

func TestEmbyProxyPassesPlaybackInfoThrough(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	strmRoot := filepath.Join(t.TempDir(), "strm")
	strmFile := filepath.Join(strmRoot, "Library", "Movie.strm")
	if err := os.MkdirAll(filepath.Dir(strmFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strmFile, []byte("http://127.0.0.1:8080/d/abc123abc123abc12.mkv?/Movie.mkv\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/u1/Items/123":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Path": "/media/Library/Movie.strm",
			})
		case "/Users/u1/Items/123/PlaybackInfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MediaSources": []map[string]any{
					{
						"Id":        "mediasource_123",
						"Path":      "/media/Library/Movie.strm",
						"Container": "mkv",
					},
				},
			})
		default:
			t.Fatalf("unexpected upstream path: %s", r.URL.String())
		}
	}))
	defer upstream.Close()

	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmLocalPath:       strmRoot,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyAPIKey:          "secret-token",
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		StrmRequestInterval: 1.5,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	handler := emby.NewProxy(home, "http://127.0.0.1:8080", nil)
	req := httptest.NewRequest(http.MethodGet, "/Users/u1/Items/123/PlaybackInfo", nil)
	req.Host = "127.0.0.1:8081"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected playback info to pass through, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Fatalf("playback info should not redirect, got location %q", got)
	}
	var payload struct {
		MediaSources []map[string]any `json:"MediaSources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.MediaSources) != 1 || payload.MediaSources[0]["Container"] != "mkv" {
		t.Fatalf("unexpected playback info payload: %s", rec.Body.String())
	}
}
