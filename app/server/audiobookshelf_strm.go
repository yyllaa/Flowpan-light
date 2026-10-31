package server

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flowpan/app/audiobook"
)

// No environment proxy or browser credentials. The same UA is used by ffprobe,
// the redirect resolver and CDN reads; signed URLs are never persisted here.
var audiobookSTRMClient = &http.Client{
	Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 25 * time.Second,
		IdleConnTimeout: 90 * time.Second, MaxIdleConnsPerHost: 4, DisableCompression: true,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return fmt.Errorf("invalid audio redirect")
		}
		return nil
	},
}

func openAudiobookSTRM(ctx context.Context, pointer io.Reader, headers http.Header) (*http.Response, error) {
	source, err := audiobook.ReadSTRM(pointer)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", audiobook.STRMUserAgent)
	for _, key := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		if value := headers.Get(key); value != "" {
			req.Header.Set(key, value)
		}
	}
	return audiobookSTRMClient.Do(req)
}

func serveAudiobookSTRM(w http.ResponseWriter, r *http.Request, file *os.File, filename, mediaType string, attachment bool) {
	defer file.Close()
	serveAudiobookPointer(w, r, file, filename, mediaType, attachment)
}

func serveAudiobookPointer(w http.ResponseWriter, r *http.Request, pointer io.Reader, filename, mediaType string, attachment bool) {
	headers := r.Header.Clone()
	// Flowpan's ordinary HEAD probe is synthetic. Read one byte to obtain the
	// actual length without downloading the file or returning pointer-file size.
	if r.Method == http.MethodHead && headers.Get("Range") == "" {
		headers.Set("Range", "bytes=0-0")
	}
	response, err := openAudiobookSTRM(r.Context(), pointer, headers)
	if err != nil {
		http.Error(w, "Audio source unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	// CDN authorization is independent of the client's Flowpan session.
	// Never forward a signed-link failure as a client authentication failure.
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		http.Error(w, "Audio source unavailable", http.StatusBadGateway)
		return
	}
	contentType := strings.ToLower(response.Header.Get("Content-Type"))
	if response.StatusCode < 300 && (strings.Contains(contentType, "application/json") || strings.Contains(contentType, "text/html")) {
		http.Error(w, "Audio source unavailable", http.StatusBadGateway)
		return
	}
	for _, key := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified", "Content-Disposition"} {
		if value := response.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	status := response.StatusCode
	if status < 300 {
		// Cloud storage serves audio as binary attachments. Use the scanned
		// format for players, keeping CDN byte ranges and lengths unchanged.
		if strings.HasPrefix(mediaType, "audio/") {
			w.Header().Set("Content-Type", mediaType)
		}
		if !attachment {
			w.Header().Del("Content-Disposition")
		}
	}
	if r.Method == http.MethodHead && r.Header.Get("Range") == "" && status == http.StatusPartialContent {
		if _, total, ok := strings.Cut(response.Header.Get("Content-Range"), "/"); ok {
			if n, err := strconv.ParseInt(total, 10, 64); err == nil && n >= 0 {
				w.Header().Set("Content-Length", total)
			}
		}
		w.Header().Del("Content-Range")
		status = http.StatusOK
	}
	if attachment && status < 300 {
		if name := filenameFromURL(response.Request.URL.String()); name != "" {
			filename = name
		}
		if audiobook.IsSTRM(filename) {
			filename = strings.TrimSuffix(filename, filepath.Ext(filename)) + ".audio"
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, response.Body)
	}
}

func audiobookTrackMIME(track audiobook.Track) string {
	if track.CloudAccountID > 0 && track.MediaMIME != "" {
		return track.MediaMIME
	}
	if !audiobook.IsSTRM(track.Filename) {
		return audioMimeType(track.Filename)
	}
	if track.MediaMIME != "" {
		return track.MediaMIME
	}
	switch strings.ToLower(track.Codec) {
	case "mp3", "mp2":
		return "audio/mpeg"
	case "aac", "alac":
		return "audio/mp4"
	case "flac":
		return "audio/flac"
	case "opus", "vorbis":
		return "audio/ogg"
	case "pcm_s16le", "pcm_s24le", "pcm_f32le":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}

func audiobookSTRMExtension(track audiobook.Track) string {
	switch audiobookTrackMIME(track) {
	case "audio/mpeg":
		return ".mp3"
	case "audio/aac":
		return ".aac"
	case "audio/mp4":
		return ".m4b"
	case "audio/flac":
		return ".flac"
	case "audio/ogg":
		return ".ogg"
	case "audio/wav":
		return ".wav"
	default:
		return ".audio"
	}
}

func audiobookTrackSize(track audiobook.Track) int64 {
	if audiobook.IsSTRM(track.Filename) {
		return track.SourceSize
	}
	return track.Size
}
