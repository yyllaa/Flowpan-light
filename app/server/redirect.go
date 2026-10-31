package server

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"flowpan/app/core"
)

const (
	directRedirectResolveTimeout = 15 * time.Second
	sub115RedirectResolveTimeout = 45 * time.Second
)

func (s *server) handleStrmRedirect(w http.ResponseWriter, r *http.Request) {
	pickcode := r.URL.Query().Get("pickcode")
	s.redirectPickcode(w, r, pickcode)
}

func (s *server) handleDirectStrmRedirect(w http.ResponseWriter, r *http.Request) {
	pickcode := strings.TrimPrefix(r.URL.Path, "/d/")
	if left, _, ok := strings.Cut(pickcode, "/"); ok {
		pickcode = left
	}
	if left, _, ok := strings.Cut(pickcode, "."); ok {
		pickcode = left
	}
	s.redirectPickcode(w, r, pickcode)
}

func (s *server) redirectPickcode(w http.ResponseWriter, r *http.Request, pickcode string) {
	cfg, cfgErr := core.LoadConfig(s.paths)
	logPickcode := strings.ToLower(strings.TrimSpace(pickcode))
	s.appendRuntimeLogThrottled("direct-request:"+logPickcode+"\x00"+r.Method+"\x00"+r.UserAgent(), "[direct] request method=%s pickcode=%s range=%s ua=%s", r.Method, logPickcode, trimLogValue(r.Header.Get("Range")), trimLogValue(r.UserAgent()))
	if cfgErr != nil {
		writeError(w, http.StatusInternalServerError, cfgErr)
		return
	}
	if cfg.EmbyEnabled && isDirectProbeRequest(r, cfg.EmbyBypassLavfProbe) {
		s.appendRuntimeLog("[direct] probe bypass method=%s pickcode=%s range=%q ua=%q cloud_request=0", r.Method, logPickcode, trimLogValue(r.Header.Get("Range")), trimLogValue(r.UserAgent()))
		writeDirectProbeResponse(w, r)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	resolveCtx, cancel := directRedirectResolveContext(r.Context(), cfg.Sub115Enabled)
	defer cancel()
	playback, err := flowpan.PlaybackRedirectURL(resolveCtx, pickcode, r.UserAgent())
	if err != nil {
		s.appendRuntimeLog("[direct][115] resolve failed pickcode=%s fallback=disabled err=%v", logPickcode, err)
		writeJSON(w, http.StatusOK, cloudResponse{Code: 400, Data: map[string]any{}, Msg: err.Error()})
		return
	}
	redirectURL := playback.URL
	if playback.Mode == "sub115" {
		s.appendRuntimeLog("[direct][115-sub] redirect source_pickcode=%s sub_pickcode=%s", playback.SourcePickcode, playback.Pickcode)
	}
	if filename := filenameFromURL(redirectURL); filename != "" {
		w.Header().Set("Content-Disposition", contentDisposition(filename))
	}
	http.Redirect(w, r, redirectURL, http.StatusFound)
}

func directRedirectResolveContext(ctx context.Context, sub115Enabled bool) (context.Context, context.CancelFunc) {
	timeout := directRedirectResolveTimeout
	if sub115Enabled {
		timeout = sub115RedirectResolveTimeout
	}
	if ctx == nil {
		return context.WithTimeout(context.Background(), timeout)
	}
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

func isDirectProbeRequest(r *http.Request, bypassLavfProbe bool) bool {
	if r == nil {
		return false
	}
	if requestPathNeedsRealRange(r.URL.Path) {
		return false
	}
	if r.Method == http.MethodHead {
		return true
	}
	if !bypassLavfProbe || r.Method != http.MethodGet {
		return false
	}
	userAgent := strings.ToLower(strings.TrimSpace(r.UserAgent()))
	rangeHeader := strings.ToLower(strings.TrimSpace(r.Header.Get("Range")))
	return strings.Contains(userAgent, "lavf/") && rangeHeader == "bytes=0-"
}

func requestPathNeedsRealRange(requestPath string) bool {
	requestPath = strings.TrimSpace(requestPath)
	if requestPath == "" {
		return false
	}
	if left, _, ok := strings.Cut(requestPath, "?"); ok {
		requestPath = left
	}
	if left, _, ok := strings.Cut(requestPath, "#"); ok {
		requestPath = left
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(requestPath), "."))
	switch ext {
	case "iso":
		return true
	default:
		return false
	}
}

func writeDirectProbeResponse(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", "1")
	w.Header().Set("Content-Type", "application/octet-stream")
	if r != nil && r.Method == http.MethodGet {
		w.Header().Set("Content-Range", "bytes 0-0/1")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte{0})
		return
	}
	w.WriteHeader(http.StatusOK)
}

func trimLogValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 120 {
		return value
	}
	return value[:120] + "..."
}

func filenameFromURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	filename := path.Base(parsed.Path)
	if filename == "." || filename == "/" {
		return ""
	}
	if decoded, err := url.PathUnescape(filename); err == nil {
		return decoded
	}
	return filename
}

func contentDisposition(filename string) string {
	if isASCII(filename) {
		escaped := strings.NewReplacer("\\", "\\\\", `"`, `\"`).Replace(filename)
		return `attachment; filename="` + escaped + `"`
	}
	return "attachment; filename*=UTF-8''" + url.PathEscape(filename)
}

func isASCII(text string) bool {
	for _, char := range text {
		if char > 127 {
			return false
		}
	}
	return true
}
