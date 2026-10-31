package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Opt-in smoke test: no credentials or account URLs are embedded in the test.
func TestAudiobookRemoteDecodeSmoke(t *testing.T) {
	source := os.Getenv("FLOWPAN_AUDIOBOOK_TEST_SOURCE")
	if source == "" {
		t.Skip("remote audio smoke test not requested")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		serveAudiobookPointer(w, r, strings.NewReader(source), "chapter.m4b", "audio/mp4", false)
	}))
	defer proxy.Close()
	request, _ := http.NewRequest("GET", proxy.URL, nil)
	request.Header.Set("Range", "bytes=0-1")
	response, err := proxy.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 206 || response.Header.Get("Content-Type") != "audio/mp4" || response.Header.Get("Content-Disposition") != "" || len(body) != 2 {
		t.Fatalf("probe status=%d type=%s bytes=%d err=%v", response.StatusCode, response.Header.Get("Content-Type"), len(body), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-http_proxy", "", "-rw_timeout", "15000000", "-i", proxy.URL, "-t", "2", "-map", "0:a:0", "-f", "s16le", "-ac", "1", "-ar", "8000", "pipe:1")
	pcm, err := command.Output()
	if err != nil {
		if failure, ok := err.(*exec.ExitError); ok {
			t.Logf("decoder: %s", failure.Stderr)
		}
		t.Fatal(err)
	}
	if len(pcm) != 32000 {
		t.Fatalf("PCM bytes=%d want=32000", len(pcm))
	}
	t.Logf("REAL_AUDIO probe=206 type=audio/mp4 attachment=false bytes=2 decoded_seconds=2 pcm_bytes=32000 player_requests=%d", calls.Load())
}
