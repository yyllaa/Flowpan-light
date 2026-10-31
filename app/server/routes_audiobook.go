package server

import "net/http"

func (s *server) registerAudiobookRoutes() {
	s.mux.HandleFunc("/api/audiobooks/config", s.handleAudiobookConfig)
	s.mux.Handle("/api/audiobooks/", s.audiobookWebHandler())
	audiobookshelfHandler := gzipJSONResponses(s.audiobookshelfHandler())
	mountAudiobookshelfRootRoutes(s.mux, audiobookshelfHandler)
	s.mux.Handle(audiobookshelfRootSocketPath, http.HandlerFunc(s.audiobookshelfSocket.ServeRootHTTP))
	s.mux.Handle(audiobookshelfSocketPath, s.audiobookshelfSocket)
	s.mux.Handle("/public/session/", s.audiobookshelfPlayback)
	s.mux.Handle("/audiobookshelf/", http.StripPrefix(audiobookshelfBasePath, audiobookshelfHandler))
}
