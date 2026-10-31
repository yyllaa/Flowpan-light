package server

import (
	"bytes"
	webdist "flowpan/web"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var obsoleteWebAssetPaths = []string{
	"/assets/sub115-account.js",
	"/assets/downloader-panel.js",
	"/assets/downloader-panel.css",
	"/assets/pt-site-panel.js",
	"/assets/pt-site-panel.css",
	"/assets/pt-site-panel.test.js",
	"/assets/subscription-panel.js",
	"/assets/subscription-panel.css",
	"/assets/subscription-panel.test.js",
	"/assets/tmdb-explore-panel.js",
	"/assets/tmdb-explore-panel.css",
	"/assets/tmdb-explore-panel.test.js",
}

func (s *server) handleWeb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	cleanPath := r.URL.Path
	if cleanPath == "" {
		cleanPath = "/"
	}
	if isObsoleteWebAssetPath(cleanPath) {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(cleanPath, "/api/") ||
		strings.HasPrefix(cleanPath, "/d/") {
		http.NotFound(w, r)
		return
	}
	if cleanPath == "/" || !isWebAssetPath(cleanPath) {
		s.serveWebIndex(w, r)
		return
	}
	s.serveWebAsset(w, r, cleanPath)
}

func removeObsoleteWebAssets(webDir string) {
	for _, requestPath := range obsoleteWebAssetPaths {
		diskPath := filepath.Join(webDir, filepath.FromSlash(strings.TrimPrefix(requestPath, "/")))
		_ = os.Remove(diskPath)
	}
}

func isObsoleteWebAssetPath(requestPath string) bool {
	for _, obsoletePath := range obsoleteWebAssetPaths {
		if requestPath == obsoletePath {
			return true
		}
	}
	return false
}

func (s *server) serveWebIndex(w http.ResponseWriter, r *http.Request) {
	if webDir := s.webDiskDir(); webDir != "" {
		indexPath := filepath.Join(webDir, "index.html")
		if data, err := os.ReadFile(indexPath); err == nil {
			s.serveRenderedWebIndex(w, r, data)
			return
		}
	}
	data, err := webdist.Files.ReadFile("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveRenderedWebIndex(w, r, data)
}

func (s *server) serveRenderedWebIndex(w http.ResponseWriter, r *http.Request, data []byte) {
	bodyClass := ""
	if _, ok := s.currentAuth(r); !ok {
		bodyClass = "auth-start"
	}
	page := strings.ReplaceAll(string(data), "{{AUTH_BODY_CLASS}}", bodyClass)
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader([]byte(page)))
}

func (s *server) serveWebAsset(w http.ResponseWriter, r *http.Request, requestPath string) {
	if strings.HasSuffix(requestPath, ".webmanifest") {
		w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	}
	if requestPath == "/service-worker.js" {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Service-Worker-Allowed", "/")
	}
	if webDir := s.webDiskDir(); webDir != "" {
		diskPath := filepath.Join(webDir, filepath.FromSlash(strings.TrimPrefix(requestPath, "/")))
		if _, err := os.Stat(diskPath); err == nil {
			http.FileServer(http.Dir(webDir)).ServeHTTP(w, r)
			return
		}
	}
	http.FileServer(http.FS(webdist.Files)).ServeHTTP(w, r)
}

func (s *server) webDiskDir() string {
	value := strings.TrimSpace(os.Getenv("FLOWPAN_WEB_DIR"))
	if value == "" {
		value = strings.TrimSpace(s.paths.WebDir)
	}
	if value == "" {
		return ""
	}
	return filepath.Clean(value)
}

func isWebAssetPath(requestPath string) bool {
	return strings.HasPrefix(requestPath, "/assets/") ||
		strings.HasSuffix(requestPath, ".html") ||
		strings.HasSuffix(requestPath, ".ico") ||
		strings.HasSuffix(requestPath, ".png") ||
		strings.HasSuffix(requestPath, ".jpg") ||
		strings.HasSuffix(requestPath, ".jpeg") ||
		strings.HasSuffix(requestPath, ".webp") ||
		strings.HasSuffix(requestPath, ".webmanifest") ||
		strings.HasSuffix(requestPath, ".svg") ||
		strings.HasSuffix(requestPath, ".css") ||
		strings.HasSuffix(requestPath, ".js")
}
