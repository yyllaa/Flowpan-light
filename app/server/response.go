package server

import (
	"compress/gzip"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

type gzipJSONResponseWriter struct {
	http.ResponseWriter
	writer      *gzip.Writer
	wroteHeader bool
}

func (w *gzipJSONResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	if strings.HasPrefix(strings.ToLower(w.Header().Get("Content-Type")), "application/json") {
		w.Header().Set("Content-Encoding", "gzip")
		w.writer, _ = gzip.NewWriterLevel(w.ResponseWriter, gzip.BestSpeed)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *gzipJSONResponseWriter) Write(payload []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.writer != nil {
		return w.writer.Write(payload)
	}
	return w.ResponseWriter.Write(payload)
}

func gzipJSONResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		compressed := &gzipJSONResponseWriter{ResponseWriter: w}
		next.ServeHTTP(compressed, r)
		if compressed.writer != nil {
			_ = compressed.writer.Close()
		}
	})
}

func acceptsGzip(value string) bool {
	for _, item := range strings.Split(strings.ToLower(value), ",") {
		parts := strings.Split(strings.TrimSpace(item), ";")
		if len(parts) == 0 || parts[0] != "gzip" {
			continue
		}
		quality := 1.0
		for _, parameter := range parts[1:] {
			key, raw, ok := strings.Cut(strings.TrimSpace(parameter), "=")
			if ok && key == "q" {
				if parsed, err := strconv.ParseFloat(raw, 64); err == nil {
					quality = parsed
				}
			}
		}
		return quality > 0
	}
	return false
}

func baseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto == "http" || proto == "https" {
		scheme = proto
	}
	return scheme + "://" + r.Host
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeAPIOK(w http.ResponseWriter, data any, message ...string) {
	if data == nil {
		data = map[string]any{}
	}
	response := cloudResponse{Code: 200, Data: data}
	if len(message) > 0 {
		response.Msg = message[0]
	}
	writeJSON(w, http.StatusOK, response)
}

func writeAPIBadRequest(w http.ResponseWriter, message string) {
	if strings.TrimSpace(message) == "" {
		message = "\u8bf7\u6c42\u5931\u8d25"
	}
	writeJSON(w, http.StatusOK, cloudResponse{Code: 400, Data: map[string]any{}, Msg: message})
}

func writeAPIBadRequestErr(w http.ResponseWriter, err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	writeAPIBadRequest(w, message)
}

func writeAPIMethodNotAllowed(w http.ResponseWriter, methods ...string) {
	label := strings.Join(methods, "/")
	if label == "" {
		label = "GET/POST"
	}
	writeJSON(w, http.StatusMethodNotAllowed, cloudResponse{
		Code: 405,
		Data: map[string]any{},
		Msg:  "\u53ea\u652f\u6301 " + label + " \u8bf7\u6c42",
	})
}

func decodeRequestJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		writeAPIBadRequest(w, "\u8bf7\u6c42\u4f53\u683c\u5f0f\u9519\u8bef")
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, status int, err error) {
	message := "\u5185\u90e8\u9519\u8bef"
	if err != nil {
		message = err.Error()
	}
	writeJSON(w, status, cloudResponse{Code: status, Data: map[string]any{}, Msg: message})
}

func recoverJSON(w http.ResponseWriter) {
	if recover() != nil {
		writeJSON(w, http.StatusOK, cloudResponse{Code: 500, Data: map[string]any{}, Msg: "\u670d\u52a1\u5668\u5185\u90e8\u9519\u8bef"})
	}
}
