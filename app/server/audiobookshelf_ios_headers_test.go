package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flowpan/app/audiobook"
)

func TestAudiobookIOSMediaResponse(t *testing.T) {
	data := "\x00\x00\x00\x1cftypM4A \x00\x00\x02\x00M4A isomiso2"
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != audiobook.STRMUserAgent || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("upstream isolation failed")
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		http.ServeContent(w, r, "chapter", time.Time{}, strings.NewReader(data))
	}))
	defer source.Close()
	p := newAudiobookshelfPlayback(nil, nil)
	p.cloudURL = func(context.Context, audiobook.Track) (string, error) { return source.URL, nil }
	for _, origin := range []string{"cloud", "strm"} {
		for _, media := range []struct{ ext, mime string }{{"m4b", "audio/mp4"}, {"mp3", "audio/mpeg"}, {"flac", "audio/flac"}} {
			for _, tc := range []struct {
				name, method, rng string
				attachment        bool
				status            int
			}{
				{"probe", "GET", "bytes=0-1", false, 206},
				{"seek", "GET", "bytes=8-11", false, 206},
				{"head", "HEAD", "", false, 200},
				{"download", "GET", "bytes=0-1", true, 206},
			} {
				t.Run(origin+"/"+media.ext+"/"+tc.name, func(t *testing.T) {
					r := httptest.NewRequest(tc.method, "/audio", nil)
					r.Header.Set("Range", tc.rng)
					r.Header.Set("User-Agent", "AppleCoreMedia/1.0")
					r.Header.Set("Authorization", "Bearer synthetic-client-token")
					r.Header.Set("Cookie", "client=private")
					w := httptest.NewRecorder()
					if origin == "cloud" {
						p.serveTrack(w, r, nil, audiobook.Track{CloudAccountID: 1, Filename: "chapter." + media.ext, MediaMIME: media.mime}, tc.attachment)
					} else {
						path := filepath.Join(t.TempDir(), "chapter.strm")
						if err := os.WriteFile(path, []byte(source.URL), 0600); err != nil {
							t.Fatal(err)
						}
						f, err := os.Open(path)
						if err != nil {
							t.Fatal(err)
						}
						serveAudiobookshelfFile(w, r, f, "chapter.strm", media.mime, tc.attachment)
					}
					if w.Code != tc.status || w.Header().Get("Content-Type") != media.mime {
						t.Errorf("status=%d type=%s want=%s", w.Code, w.Header().Get("Content-Type"), media.mime)
					}
					if got := strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment"); got != tc.attachment {
						t.Errorf("attachment=%t want=%t", got, tc.attachment)
					}
					if tc.name == "probe" && (w.Body.String() != data[:2] || w.Header().Get("Content-Range") != fmt.Sprintf("bytes 0-1/%d", len(data)) || w.Header().Get("Content-Length") != "2") {
						t.Error("AVPlayer probe bytes/range changed")
					}
					if tc.name == "seek" && w.Body.String() != data[8:12] {
						t.Error("seek bytes changed")
					}
					if tc.name == "head" && (w.Body.Len() != 0 || w.Header().Get("Content-Length") != fmt.Sprint(len(data))) {
						t.Error("HEAD body/length changed")
					}
				})
			}
		}
	}
}

func TestAudiobookCDNAuthFailureIsNotClientLogout(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "CDN authorization failed", status) }))
			defer source.Close()
			w := httptest.NewRecorder()
			serveAudiobookPointer(w, httptest.NewRequest("GET", "/audio", nil), strings.NewReader(source.URL), "chapter.m4b", "audio/mp4", false)
			if w.Code != http.StatusBadGateway {
				t.Fatalf("upstream=%d downstream=%d want=502", status, w.Code)
			}
		})
	}
}
