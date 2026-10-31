package server

import (
	"net/http"

	"flowpan/app/vfs"
)

func (s *server) handleFuseCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, "GET")
		return
	}
	s.fuseMu.Lock()
	v := s.fuseVolume
	s.fuseMu.Unlock()
	data := vfs.CacheReport{Files: []vfs.CacheFile{}}
	if v != nil {
		data = v.CacheReport()
	}
	writeAPIOK(w, data)
}
