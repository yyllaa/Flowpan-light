package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

type audiobookWebTestResponse struct {
	status int
	header http.Header
	body   []byte
}

type audiobookWebTestEnvelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

type audiobookWebTestStatus struct {
	Running   bool                   `json:"running"`
	Status    string                 `json:"status"`
	Phase     string                 `json:"phase"`
	LatestRun *audiobook.ScanRun     `json:"latest_run"`
	Library   audiobook.LibraryStats `json:"library"`
}

type audiobookWebTestBook struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	CoverURL   string `json:"cover_url"`
	TrackCount int    `json:"track_count"`
}

type audiobookWebTestTrack struct {
	ID        string `json:"id"`
	StreamURL string `json:"stream_url"`
}

type audiobookWebTestProgress struct {
	BookID       string `json:"book_id"`
	TrackID      string `json:"track_id"`
	PositionMS   int64  `json:"position_ms"`
	ChapterIndex *int   `json:"chapter_index"`
}

type audiobookWebTestListening struct {
	Items []struct {
		ID       string                   `json:"id"`
		Title    string                   `json:"title"`
		Progress audiobookWebTestProgress `json:"progress"`
	} `json:"items"`
	Total    int `json:"total"`
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
}

func TestAudiobookWebAPIIntegration(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FLOWPAN_ROOT", root)
	home := filepath.Join(root, "config")
	libraryRoot := filepath.Join(root, "library")
	bookDir := filepath.Join(libraryRoot, "Test Book")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Four MPEG-1 Layer III frames make a tiny on-disk audio fixture without ffmpeg.
	audio := make([]byte, 417*4)
	for offset := 0; offset < len(audio); offset += 417 {
		copy(audio[offset:], []byte{0xff, 0xfb, 0x90, 0x64})
	}
	if err := os.WriteFile(filepath.Join(bookDir, "01.mp3"), audio, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bookDir, "cover.png"), []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AudiobookEnabled = true
	cfg.AudiobookRoot = libraryRoot
	cfg.AuthUsername = "audiobook-web-test"
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	const sessionToken = "audiobook-web-test-session"
	s.authSessions[sessionToken] = authSession{
		Username:  cfg.AuthUsername,
		ExpiresAt: time.Now().Add(time.Hour),
		CSRFToken: "audiobook-web-test-csrf",
	}

	httpServer := httptest.NewServer(s.handler())
	client := httpServer.Client()
	t.Cleanup(func() {
		client.CloseIdleConnections()
		httpServer.Close()
		s.audiobookshelfSocket.Close()
		s.audiobookScan.Close()
		deadline := time.Now().Add(5 * time.Second)
		for s.audiobookScan.Status().Running && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if s.audiobookScan.Status().Running {
			t.Error("audiobook scan did not stop during cleanup")
			return
		}
		s.audiobookMu.Lock()
		store := s.audiobookLibrary
		s.audiobookLibrary = nil
		s.audiobookMu.Unlock()
		if store != nil {
			if err := store.Close(); err != nil {
				t.Errorf("close audiobook store: %v", err)
			}
		}
	})

	var initial audiobookWebTestStatus
	envelope := audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/status", nil, &initial)
	if envelope.Code != http.StatusOK || initial.Running || initial.Status != audiobookScanPhaseIdle {
		t.Fatalf("initial status: code=%d data=%+v body=%s", envelope.Code, initial, envelope.Data)
	}

	lockDB, err := core.OpenSQLiteDB(filepath.Join(paths.ConfigDir, audiobook.DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	lockConn, err := lockDB.Conn(context.Background())
	if err != nil {
		_ = lockDB.Close()
		t.Fatal(err)
	}
	lockHeld := true
	t.Cleanup(func() {
		if lockHeld {
			_, _ = lockConn.ExecContext(context.Background(), "ROLLBACK")
		}
		_ = lockConn.Close()
		_ = lockDB.Close()
	})
	if _, err := lockConn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}

	var started audiobookWebTestStatus
	envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodPost, "/api/audiobooks/scan", nil, &started)
	if envelope.Code != http.StatusOK || !started.Running || started.Phase != audiobookScanPhaseScanning {
		t.Fatalf("scan start: code=%d data=%+v body=%s", envelope.Code, started, envelope.Data)
	}

	envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodPost, "/api/audiobooks/scan", nil, nil)
	if envelope.Code != http.StatusBadRequest {
		t.Fatalf("duplicate scan was not rejected: code=%d body=%s", envelope.Code, envelope.Data)
	}

	if _, err := lockConn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	lockHeld = false

	completed := waitAudiobookWebScan(t, client, httpServer.URL, sessionToken)
	if completed.Status != audiobookScanPhaseCompleted || completed.LatestRun == nil || completed.LatestRun.Status != "completed" {
		t.Fatalf("completed status: %+v", completed)
	}
	if completed.LatestRun.FilesSeen != 1 {
		t.Fatalf("completed run: %+v", completed.LatestRun)
	}
	var settled audiobookWebTestStatus
	envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/status", nil, &settled)
	if envelope.Code != http.StatusOK || settled.Running || settled.Library.BookCount != 1 || settled.Library.TrackCount != 1 {
		t.Fatalf("settled library status: code=%d data=%+v", envelope.Code, settled)
	}

	var books struct {
		Items []audiobookWebTestBook `json:"items"`
	}
	envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/books", nil, &books)
	if envelope.Code != http.StatusOK || len(books.Items) != 1 {
		t.Fatalf("books list: code=%d data=%+v", envelope.Code, books)
	}
	book := books.Items[0]
	wantCoverURL := "/api/audiobooks/books/" + book.ID + "/cover"
	if book.Title != "Test Book" || book.TrackCount != 1 || book.CoverURL != wantCoverURL {
		t.Fatalf("book list item: %+v, want cover_url %q", book, wantCoverURL)
	}

	var detail struct {
		Book   audiobookWebTestBook    `json:"book"`
		Tracks []audiobookWebTestTrack `json:"tracks"`
	}
	envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/books/"+book.ID, nil, &detail)
	if envelope.Code != http.StatusOK || detail.Book.ID != book.ID || len(detail.Tracks) != 1 {
		t.Fatalf("book detail: code=%d data=%+v", envelope.Code, detail)
	}
	track := detail.Tracks[0]
	wantStreamURL := "/api/audiobooks/books/" + book.ID + "/file/" + track.ID
	if track.StreamURL != wantStreamURL {
		t.Fatalf("stream_url=%q want %q", track.StreamURL, wantStreamURL)
	}

	rangeResponse := audiobookWebTestRequest(t, client, httpServer.URL, sessionToken, http.MethodGet, track.StreamURL, nil, map[string]string{"Range": "bytes=0-3"})
	if rangeResponse.status != http.StatusPartialContent {
		t.Fatalf("range status=%d body=%s", rangeResponse.status, rangeResponse.body)
	}
	if got, want := rangeResponse.header.Get("Content-Range"), "bytes 0-3/1668"; got != want {
		t.Fatalf("Content-Range=%q want %q", got, want)
	}
	if !bytes.Equal(rangeResponse.body, audio[:4]) {
		t.Fatalf("range body=%x want %x", rangeResponse.body, audio[:4])
	}

	progressBody, err := json.Marshal(map[string]any{
		"book_id": book.ID, "track_id": track.ID, "position_ms": int64(25), "completed": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	var progress audiobookWebTestProgress
	envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodPost, "/api/audiobooks/progress", progressBody, &progress)
	if envelope.Code != http.StatusOK || progress.BookID != book.ID || progress.TrackID != track.ID || progress.PositionMS != 25 || progress.ChapterIndex == nil || *progress.ChapterIndex != 0 {
		t.Fatalf("progress response: code=%d data=%+v", envelope.Code, progress)
	}

	var listening audiobookWebTestListening
	// Delayed offline progress must not overwrite a newer save. A newer seek
	// backwards is intentional and must remain valid, including an exact retry.
	stamp := time.Now().UTC().Add(time.Second)
	for _, step := range []struct {
		offset         time.Duration
		position, want int64
	}{
		{0, 30, 30}, {-time.Second, 10, 30}, {time.Second, 5, 5}, {time.Second, 35, 5},
	} {
		body, err := json.Marshal(map[string]any{"book_id": book.ID, "track_id": track.ID, "position_ms": step.position, "updated_at": stamp.Add(step.offset).Format(time.RFC3339Nano)})
		if err != nil {
			t.Fatal(err)
		}
		envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodPost, "/api/audiobooks/progress", body, &progress)
		if envelope.Code != http.StatusOK || progress.PositionMS != step.want {
			t.Fatalf("ordered progress offset=%s sent=%d got=%d want=%d code=%d", step.offset, step.position, progress.PositionMS, step.want, envelope.Code)
		}
	}
	t.Log("WEB_PROGRESS stale_replay=ignored newer_backward_seek=accepted equal_timestamp_retry=idempotent")
	envelope = audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/listening", nil, &listening)
	if envelope.Code != http.StatusOK || listening.Total != 1 || listening.Page != 1 || listening.PageSize != audiobook.DefaultPageSize || len(listening.Items) != 1 || listening.Items[0].ID != book.ID || listening.Items[0].Progress.BookID != book.ID {
		t.Fatalf("listening response: code=%d data=%+v", envelope.Code, listening)
	}

	for _, title := range []string{"Second Book", "Third Book"} {
		dir := filepath.Join(libraryRoot, title)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "01.mp3"), audio, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store, err := s.audiobookService()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Scan(context.Background(), libraryRoot, audiobook.ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	bookPage, err := store.ListBooks(context.Background(), audiobook.BookListOptions{Limit: 10})
	if err != nil || len(bookPage.Items) != 3 {
		t.Fatalf("books after rescan=%+v err=%v", bookPage.Items, err)
	}
	baseProgressTime := time.Now().UTC().Add(time.Hour)
	for index, item := range bookPage.Items {
		if _, _, err := store.UpsertProgress(context.Background(), audiobook.Progress{
			UserID: audiobookshelfUserID(cfg.AuthUsername), BookID: item.ID,
			PositionMS: 100, DurationMS: 1000,
			UpdatedAt: baseProgressTime.Add(time.Duration(index) * time.Second).Format(time.RFC3339Nano),
		}); err != nil {
			t.Fatal(err)
		}
	}

	var firstPage, secondPage, offsetPage audiobookWebTestListening
	audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/listening?page=1&limit=1", nil, &firstPage)
	audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/listening?page=2&limit=1", nil, &secondPage)
	audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/listening?offset=1&limit=1", nil, &offsetPage)
	if firstPage.Total != 3 || firstPage.Page != 1 || firstPage.PageSize != 1 || len(firstPage.Items) != 1 {
		t.Fatalf("first listening page=%+v", firstPage)
	}
	if secondPage.Total != 3 || secondPage.Page != 2 || secondPage.PageSize != 1 || len(secondPage.Items) != 1 || secondPage.Items[0].ID == firstPage.Items[0].ID {
		t.Fatalf("second listening page: first=%+v second=%+v", firstPage, secondPage)
	}
	if offsetPage.Page != 2 || len(offsetPage.Items) != 1 || offsetPage.Items[0].ID != secondPage.Items[0].ID {
		t.Fatalf("offset listening page: second=%+v offset=%+v", secondPage, offsetPage)
	}

	var filtered audiobookWebTestListening
	audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/listening?query=Second&limit=1", nil, &filtered)
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Title != "Second Book" {
		t.Fatalf("filtered listening page=%+v", filtered)
	}
	var missing audiobookWebTestListening
	audiobookWebTestAPI(t, client, httpServer.URL, sessionToken, http.MethodGet, "/api/audiobooks/listening?query=no-such-audiobook&limit=1", nil, &missing)
	if missing.Total != 0 || missing.Items == nil || len(missing.Items) != 0 || missing.Page != 1 || missing.PageSize != 1 {
		t.Fatalf("missing listening page=%+v", missing)
	}
}

func waitAudiobookWebScan(t *testing.T, client *http.Client, baseURL, sessionToken string) audiobookWebTestStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var status audiobookWebTestStatus
		envelope := audiobookWebTestAPI(t, client, baseURL, sessionToken, http.MethodGet, "/api/audiobooks/status", nil, &status)
		if envelope.Code != http.StatusOK {
			t.Fatalf("scan status code=%d body=%s", envelope.Code, envelope.Data)
		}
		if !status.Running {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan did not complete: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func audiobookWebTestAPI(t *testing.T, client *http.Client, baseURL, sessionToken, method, path string, body []byte, target any) audiobookWebTestEnvelope {
	t.Helper()
	response := audiobookWebTestRequest(t, client, baseURL, sessionToken, method, path, body, nil)
	if response.status != http.StatusOK {
		t.Fatalf("%s %s status=%d body=%s", method, path, response.status, response.body)
	}
	var envelope audiobookWebTestEnvelope
	if err := json.Unmarshal(response.body, &envelope); err != nil {
		t.Fatalf("decode %s %s response: %v; body=%s", method, path, err, response.body)
	}
	if target != nil {
		if err := json.Unmarshal(envelope.Data, target); err != nil {
			t.Fatalf("decode %s %s data: %v; body=%s", method, path, err, response.body)
		}
	}
	return envelope
}

func audiobookWebTestRequest(t *testing.T, client *http.Client, baseURL, sessionToken, method, path string, body []byte, headers map[string]string) audiobookWebTestResponse {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequest(method, baseURL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: authCookieName, Value: sessionToken})
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		request.Header.Set(authCSRFHeaderName, "audiobook-web-test-csrf")
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read %s %s response: %v", method, path, err)
	}
	return audiobookWebTestResponse{status: response.StatusCode, header: response.Header.Clone(), body: responseBody}
}
