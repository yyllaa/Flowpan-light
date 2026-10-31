package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/audiobook"
)

func TestAudiobookshelfSTRMRangeHEADAndIsolation(t *testing.T) {
	var calls atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.UserAgent() != audiobook.STRMUserAgent || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("upstream credentials/UA: %v", r.Header)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		http.ServeContent(w, r, "track.mp3", time.Time{}, strings.NewReader("0123456789"))
	}))
	defer source.Close()
	path := filepath.Join(t.TempDir(), "01.strm")
	if err := os.WriteFile(path, []byte(source.URL+"/track.mp3"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		method, rangeValue, body string
		status                   int
	}{
		{"GET", "bytes=3-5", "345", 206}, {"HEAD", "", "", 200}, {"GET", "bytes=99-", "invalid range: failed to overlap\n", 416},
	} {
		r := httptest.NewRequest(test.method, "/file", nil)
		r.Header.Set("Range", test.rangeValue)
		r.Header.Set("Authorization", "Bearer private")
		r.Header.Set("Cookie", "private=1")
		w := httptest.NewRecorder()
		file, _ := os.Open(path)
		serveAudiobookshelfFile(w, r, file, "01.strm", "application/octet-stream", false)
		if w.Code != test.status || w.Body.String() != test.body {
			t.Fatalf("%s range=%s got %d %q", test.method, test.rangeValue, w.Code, w.Body.String())
		}
		if test.method == "HEAD" && w.Header().Get("Content-Length") != "10" {
			t.Fatal(w.Header())
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
	t.Log("GET Range=3-5 -> 206 body=345; HEAD -> 200 length=10 body=empty; unsatisfiable -> 416; upstream UA fixed; browser credentials absent")
}

func TestAudiobookshelfSTRMRealProbePlaybackContract(t *testing.T) {
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}
	// A real, tagged 1-second PCM WAV. No account, cloud writes or external media.
	var audio bytes.Buffer
	audio.WriteString("RIFF")
	_ = binary.Write(&audio, binary.LittleEndian, uint32(36+16000))
	audio.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(8000), uint32(16000), uint16(2), uint16(16)} {
		_ = binary.Write(&audio, binary.LittleEndian, v)
	}
	audio.WriteString("data")
	_ = binary.Write(&audio, binary.LittleEndian, uint32(16000))
	audio.Write(make([]byte, 16000))
	var count atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.UserAgent() != audiobook.STRMUserAgent {
			t.Errorf("UA %q", r.UserAgent())
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/audio.wav", 302)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "audio.wav", time.Time{}, bytes.NewReader(audio.Bytes()))
	}))
	defer source.Close()
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	root := t.TempDir()
	bookDir := filepath.Join(root, "STRM Book")
	_ = os.MkdirAll(bookDir, 0700)
	for _, name := range []string{"01.strm", "02.STRM"} {
		if err := os.WriteFile(filepath.Join(bookDir, name), []byte(source.URL+"/redirect\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := s.audiobookService()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Scan(context.Background(), root, audiobook.ScanOptions{FFprobePath: probe}); err != nil {
		t.Fatal(err)
	}
	before := count.Load()
	run, err := store.Scan(context.Background(), root, audiobook.ScanOptions{FFprobePath: probe})
	if err != nil || run.UnchangedTracks != 2 || count.Load() != before {
		t.Fatalf("scan %+v err=%v extra_requests=%d", run, err, count.Load()-before)
	}
	books, _ := store.ListBooks(context.Background(), audiobook.BookListOptions{Limit: 10})
	book := books.Items[0]
	tracks, _ := store.ListTracks(context.Background(), book.ID, audiobook.TrackListOptions{Limit: 10})
	if book.DurationMS != 2000 || tracks.Items[0].Codec != "pcm_s16le" || tracks.Items[0].SourceSize != int64(audio.Len()) || tracks.Items[0].MediaMIME != "audio/wav" {
		t.Fatalf("probe %+v %+v", book, tracks)
	}
	// Native authenticated session, seekable audio, progress, and ZIP download.
	auth, cfg := newAudiobookshelfTestAuth(t)
	token, _ := audiobookshelfTestLogin(t, auth)
	p := newAudiobookshelfPlayback(auth, store)
	play := audiobookshelfTestRequest(t, p, "POST", "/api/items/"+book.ID+"/play", `{}`, map[string]string{"Authorization": "Bearer " + token})
	var session struct {
		ID          string `json:"id"`
		AudioTracks []struct {
			ContentURL string `json:"contentUrl"`
			MIME       string `json:"mimeType"`
		} `json:"audioTracks"`
	}
	if err := json.Unmarshal(play.Body.Bytes(), &session); err != nil || play.Code != 200 || len(session.AudioTracks) != 2 || session.AudioTracks[0].MIME != "audio/wav" {
		t.Fatalf("play %d %s", play.Code, play.Body.String())
	}
	stream := audiobookshelfTestRequest(t, p, "GET", session.AudioTracks[0].ContentURL+"?token="+token, "", map[string]string{"Range": "bytes=0-3"})
	if stream.Code != 206 || stream.Body.String() != "RIFF" {
		t.Fatalf("stream %d %q", stream.Code, stream.Body.String())
	}
	sync := audiobookshelfTestRequest(t, p, "POST", "/api/session/"+session.ID+"/sync", `{"currentTime":0.5,"duration":2,"timeListened":0.5}`, map[string]string{"Authorization": "Bearer " + token})
	progress, found, _ := store.GetProgress(context.Background(), audiobookshelfUserID(cfg.AuthUsername), book.ID)
	if sync.Code != 200 || !found || progress.PositionMS != 500 {
		t.Fatalf("sync %d %+v", sync.Code, progress)
	}
	var output bytes.Buffer
	if err := p.writeBookArchive(context.Background(), &output, book, tracks.Items); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		reader, _ := f.Open()
		content, _ := io.ReadAll(reader)
		reader.Close()
		if !bytes.Equal(content, audio.Bytes()) || !strings.HasSuffix(f.Name, ".wav") {
			t.Fatalf("ZIP contains pointer instead of audio: %s", f.Name)
		}
	}
	t.Logf("real ffprobe: books=1 tracks=2 duration_ms=2000 codec=pcm_s16le; repeat_scan_extra_requests=0; play=200 Range=206 RIFF; progress_ms=500; archive_audio_files=%d", len(z.File))
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := audiobook.Open(s.paths.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	before = count.Load()
	if _, err := reopened.Scan(context.Background(), root, audiobook.ScanOptions{FFprobePath: probe}); err != nil || count.Load() != before {
		t.Fatalf("reopen scan err=%v extra_requests=%d", err, count.Load()-before)
	}
	t.Log("restart_scan_extra_requests=0; metadata_and_progress=persisted")
}

func TestAudiobookshelfRestoredVersionAndAuthBoundary(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	status := audiobookshelfTestRequest(t, s.handler(), "GET", "/status", "", nil)
	var payload map[string]any
	if err := json.Unmarshal(status.Body.Bytes(), &payload); err != nil || status.Code != 200 || payload["serverVersion"] != "2.37.2" {
		t.Fatalf("status %d %s", status.Code, status.Body.String())
	}
	for _, route := range []string{"/api/libraries", "/api/collections", "/api/items/example", "/api/audiobooks/config"} {
		response := audiobookshelfTestRequest(t, s.handler(), "GET", route, "", nil)
		if response.Code != 401 {
			t.Fatalf("unauthenticated %s returned %d", route, response.Code)
		}
	}
	t.Log("GET /status -> 200 serverVersion=2.37.2; native library and Flowpan config without credentials -> 401")
}
