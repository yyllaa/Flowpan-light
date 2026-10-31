package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"flowpan/app/audiobook"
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
)

func TestAudiobookCloudRealProbeNativePlaybackAndRestart(t *testing.T) {
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal("ffprobe required for cloud contract", err)
	}
	var data bytes.Buffer
	data.WriteString("RIFF")
	_ = binary.Write(&data, binary.LittleEndian, uint32(36+16000))
	data.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(8000), uint32(16000), uint16(2), uint16(16)} {
		_ = binary.Write(&data, binary.LittleEndian, v)
	}
	data.WriteString("data")
	_ = binary.Write(&data, binary.LittleEndian, uint32(16000))
	data.Write(make([]byte, 16000))
	var reads, resolves atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if r.UserAgent() != audiobook.STRMUserAgent || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("UA or credential isolation: %v", r.Header)
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/audio.wav", 302)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "audio.wav", time.Time{}, bytes.NewReader(data.Bytes()))
	}))
	defer source.Close()
	home := t.TempDir()
	store, err := audiobook.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	catalog := filepath.Join(home, "cloud-catalog")
	entries := []audiobook.CloudAudioEntry{{AccountID: 123, ID: 30, BookID: 20, Pickcode: "p30", Name: "01.wav", RelativePath: "Book/01.wav", BookName: "Cloud Book", Size: int64(data.Len()), SHA1: "fixture-hash"}, {AccountID: 123, ID: 31, BookID: 20, Pickcode: "p31", Name: "02.wav", RelativePath: "Book/02.wav", BookName: "Cloud Book", Size: int64(data.Len()), SHA1: "fixture-hash"}}
	opts := audiobook.CloudScanOptions{FFprobePath: probe, Resolve: func(context.Context, audiobook.CloudAudioEntry) (string, error) {
		resolves.Add(1)
		return source.URL + "/redirect", nil
	}}
	if _, err = store.ScanCloud(context.Background(), catalog, entries, nil, opts); err != nil {
		t.Fatal(err)
	}
	before := reads.Load()
	run, err := store.ScanCloud(context.Background(), catalog, entries, nil, opts)
	if err != nil || run.UnchangedTracks != 2 || before != reads.Load() || resolves.Load() != 2 {
		t.Fatal(run, err, reads.Load(), resolves.Load())
	}
	books, _ := store.ListBooks(context.Background(), audiobook.BookListOptions{})
	book := books.Items[0]
	tracks, _ := store.AllTracks(context.Background(), book.ID)
	if book.DurationMS != 2000 || book.Title != "Cloud Book" || tracks[0].Filename != "01.wav" || tracks[0].MediaMIME != "audio/wav" {
		t.Fatal(book, tracks)
	}
	auth, cfg := newAudiobookshelfTestAuth(t)
	token, _ := audiobookshelfTestLogin(t, auth)
	p := newAudiobookshelfPlayback(auth, store)
	p.cloudURL = func(context.Context, audiobook.Track) (string, error) { return source.URL + "/redirect", nil }
	play := audiobookshelfTestRequest(t, p, "POST", "/api/items/"+book.ID+"/play", `{}`, map[string]string{"Authorization": "Bearer " + token})
	var session struct {
		ID          string `json:"id"`
		AudioTracks []struct {
			ContentURL string `json:"contentUrl"`
			MIME       string `json:"mimeType"`
		} `json:"audioTracks"`
	}
	if err = json.Unmarshal(play.Body.Bytes(), &session); err != nil || play.Code != 200 || len(session.AudioTracks) != 2 || session.AudioTracks[0].MIME != "audio/wav" {
		t.Fatal(play.Code, play.Body.String(), err)
	}
	for _, tc := range []struct {
		method, rng string
		code        int
		body        string
	}{{"GET", "bytes=0-3", 206, "RIFF"}, {"HEAD", "", 200, ""}, {"GET", "bytes=999999-", 416, "invalid range: failed to overlap\n"}} {
		response := audiobookshelfTestRequest(t, p, tc.method, session.AudioTracks[0].ContentURL+"?token="+token, "", map[string]string{"Range": tc.rng})
		if response.Code != tc.code || response.Body.String() != tc.body {
			t.Fatal(tc.method, response.Code, response.Body.String())
		}
	}
	response := audiobookshelfTestRequest(t, p, "POST", "/api/session/"+session.ID+"/sync", `{"currentTime":0.5,"duration":2,"timeListened":0.5}`, map[string]string{"Authorization": "Bearer " + token})
	progress, found, _ := store.GetProgress(context.Background(), audiobookshelfUserID(cfg.AuthUsername), book.ID)
	if response.Code != 200 || !found || progress.PositionMS != 500 {
		t.Fatal(response.Code, progress)
	}
	var archive bytes.Buffer
	if err = p.writeBookArchive(context.Background(), &archive, book, tracks); err != nil {
		t.Fatal(err)
	}
	zipReader, err := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
	if err != nil || len(zipReader.File) != 2 {
		t.Fatal(err)
	}
	for _, file := range zipReader.File {
		reader, _ := file.Open()
		got, _ := io.ReadAll(reader)
		reader.Close()
		if !bytes.Equal(got, data.Bytes()) || !strings.HasSuffix(file.Name, ".wav") {
			t.Fatal(file.Name)
		}
	}
	store.Close()
	store, err = audiobook.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	before = reads.Load()
	if _, err = store.ScanCloud(context.Background(), catalog, entries, nil, opts); err != nil || reads.Load() != before || resolves.Load() != 2 {
		t.Fatal("restart requested audio", err)
	}
	strms := 0
	_ = filepath.WalkDir(catalog, func(path string, d os.DirEntry, err error) error {
		if strings.HasSuffix(path, ".strm") {
			strms++
		}
		return err
	})
	if strms != 0 {
		t.Fatal(strms)
	}
	t.Log("REAL ffprobe 2 tracks=2000ms; repeat/restart CDN=0 resolve=0; native session=200 MIME=audio/wav; Range=206 RIFF HEAD=200 invalid=416; progress=500ms; ZIP=2 real audio; STRM_files=0")
}
func TestAudiobookCloudRouteRequiresLogin(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	w := audiobookshelfTestRequest(t, s.handler(), "POST", "/api/audiobooks/cloud/sync", `{"full":true}`, nil)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
