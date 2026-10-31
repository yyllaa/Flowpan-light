package server

import (
	"net/http"
	"strings"
)

func (s *server) audiobookshelfHandler() http.Handler {
	mux := http.NewServeMux()
	library := s.audiobookshelfLibraryHandler()
	playback := s.audiobookshelfPlayback
	mux.Handle("/status", s.audiobookshelfAuth)
	mux.Handle("/init", s.audiobookshelfAuth)
	mux.Handle("/ping", s.audiobookshelfAuth)
	mux.Handle("/login", s.audiobookshelfAuth)
	mux.Handle("/auth/refresh", s.audiobookshelfAuth)
	mux.Handle("/api/authorize", s.audiobookshelfAuth)
	mux.Handle("/api/libraries", library)
	mux.Handle("/api/libraries/", library)
	mux.Handle("/api/search", library)
	mux.Handle("/api/authors", library)
	mux.Handle("/api/authors/", library)
	mux.Handle("/api/series", library)
	mux.Handle("/api/series/", library)
	mux.Handle("/api/collections", library)
	mux.Handle("/api/playlists", library)
	mux.Handle("/api/tags", library)
	mux.Handle("/api/genres", library)
	mux.Handle("/api/items/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimSuffix(r.URL.Path, "/")
		if strings.Contains(path, "/file/") || strings.HasSuffix(path, "/play") ||
			strings.HasSuffix(path, "/cover") || strings.HasSuffix(path, "/download") {
			playback.ServeHTTP(w, r)
			return
		}
		library.ServeHTTP(w, r)
	}))
	mux.Handle("/api/session/", playback)
	mux.Handle("/api/me", playback)
	mux.Handle("/api/me/", playback)
	mux.Handle("/public/session/", playback)
	return mux
}

func mountAudiobookshelfRootRoutes(mux *http.ServeMux, handler http.Handler) {
	for _, pattern := range []string{
		"/status", "/init", "/ping", "/login", "/auth/refresh", "/api/authorize",
		"/api/libraries", "/api/libraries/", "/api/search",
		"/api/authors", "/api/authors/", "/api/series", "/api/series/",
		"/api/collections", "/api/playlists", "/api/tags", "/api/genres",
		"/api/items/", "/api/session/", "/api/me", "/api/me/",
	} {
		mux.Handle(pattern, handler)
	}
}
