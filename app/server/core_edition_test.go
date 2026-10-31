package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCoreEditionRemovedRoutes(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	for _, target := range []string{
		"/api/share-import/config", "/api/share-import/playback",
		"/api/scrape/config", "/api/music/config", "/api/music/library",
		"/api/audiobook/config",
		"/api/ffmpeg/status", "/api/ffmpeg/install",
	} {
		_, pattern := s.mux.Handler(httptest.NewRequest(http.MethodGet, target, nil))
		if pattern != "/" && pattern != "" {
			t.Errorf("removed route %s still registered as %s", target, pattern)
		}
	}
}
