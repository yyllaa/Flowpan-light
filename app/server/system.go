package server

import (
	"net/http"
	"os"
	"time"
)

func (s *server) handleSystemRestart(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	s.appendRuntimeLog("[system] 应用重启请求已接收，进程即将退出")
	writeAPIOK(w, map[string]bool{"restarting": true}, "重启请求已发送")
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	go func() {
		time.Sleep(800 * time.Millisecond)
		os.Exit(0)
	}()
}
