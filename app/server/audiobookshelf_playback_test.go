package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

func TestAudiobookshelfLargeBookManifestAndArchiveGuard(t *testing.T) {
	auth, cfg := newAudiobookshelfTestAuth(t)
	store, book, _, _ := newAudiobookshelfPlaybackFixture(t, auth, 1000)
	db, err := core.OpenSQLiteDB(filepath.Join(auth.paths.ConfigDir, audiobook.DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`
		WITH RECURSIVE numbers(value) AS (
			SELECT 2 UNION ALL SELECT value + 1 FROM numbers WHERE value < 8000
		)
		INSERT INTO tracks(id, book_id, root_path, path, rel_path, filename, title, track_number,
			duration_ms, size, mod_time_ns, fingerprint, last_seen_run_id, created_at, updated_at)
		SELECT printf('large_track_%04d', value), ?, ?, printf('%s/%04d.m4b', ?, value),
			printf('%04d.m4b', value), printf('%04d.m4b', value), printf('Track %04d', value), value,
			1000, 1, value, printf('large_fingerprint_%04d', value), 'seed',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		FROM numbers
	`, book.ID, book.RootPath, book.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE books SET track_count = 8000, duration_ms = 8000000 WHERE id = ?", book.ID); err != nil {
		t.Fatal(err)
	}
	token, _ := audiobookshelfTestLogin(t, auth)
	playback := newAudiobookshelfPlayback(auth, store)
	handler := gzipJSONResponses(playback)
	headers := map[string]string{"Authorization": "Bearer " + token, "Accept-Encoding": "gzip"}
	play := audiobookshelfTestRequest(t, handler, http.MethodPost, "/audiobookshelf/api/items/"+book.ID+"/play", `{}`, headers)
	if play.Code != http.StatusOK || play.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("play code=%d headers=%v body=%s", play.Code, play.Header(), play.Body.String())
	}
	if play.Body.Len() > 5<<20 {
		t.Fatalf("compressed 8000-track manifest is too large: %d bytes", play.Body.Len())
	}
	reader, err := gzip.NewReader(play.Body)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		ID          string `json:"id"`
		AudioTracks []any  `json:"audioTracks"`
	}
	if err := json.NewDecoder(reader).Decode(&payload); err != nil {
		_ = reader.Close()
		t.Fatal(err)
	}
	_ = reader.Close()
	if len(payload.AudioTracks) != 8000 {
		t.Fatalf("audio tracks=%d", len(payload.AudioTracks))
	}
	if payload.ID == "" {
		t.Fatal("playback session ID is empty")
	}
	if _, found := playback.cachedSessionTrackID(payload.ID, 4_000_000); !found {
		t.Fatal("large playback track index was not cached")
	}
	syncResponse := audiobookshelfTestRequest(t, handler, http.MethodPost,
		"/audiobookshelf/api/session/"+payload.ID+"/sync",
		`{"currentTime":4000,"duration":8000,"timeListened":1}`, headers)
	if syncResponse.Code != http.StatusOK || syncResponse.Header().Get("Content-Encoding") != "" || syncResponse.Body.String() != "OK" {
		t.Fatalf("sync code=%d headers=%v body=%s", syncResponse.Code, syncResponse.Header(), syncResponse.Body.String())
	}
	if syncResponse.Body.Len() != 2 {
		t.Fatalf("8000-track sync response bytes=%d want=2", syncResponse.Body.Len())
	}
	restartedPlayback := newAudiobookshelfPlayback(auth, store)
	restartedHandler := gzipJSONResponses(restartedPlayback)
	restartedSync := audiobookshelfTestRequest(t, restartedHandler, http.MethodPost,
		"/audiobookshelf/api/session/"+payload.ID+"/sync",
		`{"currentTime":4001,"duration":8000,"timeListened":1}`, headers)
	if restartedSync.Code != http.StatusOK || restartedSync.Body.String() != "OK" {
		t.Fatalf("restarted sync code=%d headers=%v body=%s", restartedSync.Code, restartedSync.Header(), restartedSync.Body.String())
	}
	if _, found := restartedPlayback.cachedSessionTrackID(payload.ID, 4_001_000); !found {
		t.Fatal("restarted playback did not rebuild the lightweight track index")
	}
	progress, found, err := store.GetProgress(context.Background(), audiobookshelfUserID(cfg.AuthUsername), book.ID)
	if err != nil || !found || progress.PositionMS != 4_001_000 || progress.DurationMS != 8_000_000 ||
		progress.TrackID != "large_track_4002" || progress.Completed {
		t.Fatalf("synced progress=%+v found=%v err=%v", progress, found, err)
	}

	expanded := audiobookshelfTestRequest(t, restartedHandler, http.MethodGet,
		"/audiobookshelf/api/session/"+payload.ID, "", headers)
	if expanded.Code != http.StatusOK || expanded.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expanded session code=%d headers=%v body=%s", expanded.Code, expanded.Header(), expanded.Body.String())
	}
	expandedReader, err := gzip.NewReader(expanded.Body)
	if err != nil {
		t.Fatal(err)
	}
	var expandedPayload struct {
		CurrentTime float64 `json:"currentTime"`
		AudioTracks []any   `json:"audioTracks"`
	}
	if err := json.NewDecoder(expandedReader).Decode(&expandedPayload); err != nil {
		_ = expandedReader.Close()
		t.Fatal(err)
	}
	_ = expandedReader.Close()
	if expandedPayload.CurrentTime != 4001 || len(expandedPayload.AudioTracks) != 8000 {
		t.Fatalf("expanded session currentTime=%v audioTracks=%d", expandedPayload.CurrentTime, len(expandedPayload.AudioTracks))
	}

	downloadURL := "/audiobookshelf/api/items/" + book.ID + "/download?token=" + token
	head := audiobookshelfTestRequest(t, handler, http.MethodHead, downloadURL, "", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Accept-Ranges") != "none" {
		t.Fatalf("head code=%d body=%d headers=%v", head.Code, head.Body.Len(), head.Header())
	}
	ranged := audiobookshelfTestRequest(t, handler, http.MethodGet, downloadURL, "", map[string]string{"Range": "bytes=0-3"})
	if ranged.Code != http.StatusRequestedRangeNotSatisfiable || !strings.Contains(ranged.Body.String(), "retry without Range") {
		t.Fatalf("range code=%d body=%q", ranged.Code, ranged.Body.String())
	}
}

func TestAudiobookshelfDirectPlayRangeAndSessionClose(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	store, book, tracks, contents := newAudiobookshelfPlaybackFixture(t, auth, 1001, 2002)
	handler := newAudiobookshelfPlayback(auth, store)
	handler.now = time.Now
	token, _ := audiobookshelfTestLogin(t, auth)

	play := audiobookshelfTestRequest(t, handler, http.MethodPost,
		"/audiobookshelf/api/items/"+book.ID+"/play", `{ "forceDirectPlay": true, "mediaPlayer": "test" }`,
		map[string]string{"Authorization": "Bearer " + token})
	if play.Code != http.StatusOK {
		t.Fatalf("play code=%d body=%s", play.Code, play.Body.String())
	}
	var payload map[string]any
	decodeAudiobookshelfTestResponse(t, play, &payload)
	sessionID, _ := payload["id"].(string)
	if sessionID == "" || payload["playMethod"] != float64(0) {
		t.Fatalf("playback payload=%#v", payload)
	}
	audioTracks, ok := payload["audioTracks"].([]any)
	if !ok || len(audioTracks) != 2 {
		t.Fatalf("audioTracks=%#v", payload["audioTracks"])
	}
	first := audioTracks[0].(map[string]any)
	second := audioTracks[1].(map[string]any)
	if first["index"] != float64(1) || first["startOffset"] != float64(0) || second["index"] != float64(2) || second["startOffset"] != 1.001 {
		t.Fatalf("track offsets first=%#v second=%#v", first, second)
	}
	contentURL, _ := second["contentUrl"].(string)
	if contentURL != "/public/session/"+sessionID+"/track/2" {
		t.Fatalf("contentUrl=%q", contentURL)
	}

	ranged := audiobookshelfTestRequest(t, handler, http.MethodGet, contentURL, "", map[string]string{"Range": "bytes=1-4"})
	if ranged.Code != http.StatusPartialContent || ranged.Header().Get("Content-Type") != "audio/mp4" || ranged.Body.String() != contents[1][1:5] {
		t.Fatalf("range code=%d type=%q body=%q headers=%v", ranged.Code, ranged.Header().Get("Content-Type"), ranged.Body.String(), ranged.Header())
	}
	if ranged.Header().Get("Content-Range") != fmt.Sprintf("bytes 1-4/%d", len(contents[1])) {
		t.Fatalf("Content-Range=%q", ranged.Header().Get("Content-Range"))
	}
	head := audiobookshelfTestRequest(t, handler, http.MethodHead, contentURL, "", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Accept-Ranges") != "bytes" || head.Header().Get("Content-Length") != fmt.Sprint(len(contents[1])) {
		t.Fatalf("head code=%d body=%q headers=%v", head.Code, head.Body.String(), head.Header())
	}
	invalidRange := audiobookshelfTestRequest(t, handler, http.MethodGet, contentURL, "", map[string]string{"Range": "bytes=999999-"})
	if invalidRange.Code != http.StatusRequestedRangeNotSatisfiable || invalidRange.Header().Get("Content-Range") != fmt.Sprintf("bytes */%d", len(contents[1])) {
		t.Fatalf("invalid range code=%d headers=%v", invalidRange.Code, invalidRange.Header())
	}
	archiveRange := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/items/"+book.ID+"/download?token="+token, "", map[string]string{"Range": "bytes=0-3"})
	if archiveRange.Code != http.StatusPartialContent || archiveRange.Header().Get("Content-Type") != "application/zip" || archiveRange.Body.String() != "PK\x03\x04" {
		t.Fatalf("archive range code=%d type=%q body=%q", archiveRange.Code, archiveRange.Header().Get("Content-Type"), archiveRange.Body.String())
	}
	archive := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/items/"+book.ID+"/download?token="+token, "", nil)
	if archive.Code != http.StatusOK || archive.Header().Get("Accept-Ranges") != "none" || !strings.HasPrefix(archive.Body.String(), "PK\x03\x04") {
		t.Fatalf("streaming archive code=%d headers=%v body=%q", archive.Code, archive.Header(), archive.Body.String())
	}

	closeResponse := audiobookshelfTestRequest(t, handler, http.MethodPost,
		"/audiobookshelf/api/session/"+sessionID+"/close", `{"currentTime":1.5,"duration":3.003,"timeListened":1.5}`,
		map[string]string{"Authorization": "Bearer " + token})
	if closeResponse.Code != http.StatusOK {
		t.Fatalf("close code=%d body=%s", closeResponse.Code, closeResponse.Body.String())
	}
	if _, found := handler.cachedSessionTrackID(sessionID, 0); found {
		t.Fatal("closed session track index was retained")
	}
	revoked := audiobookshelfTestRequest(t, handler, http.MethodGet, contentURL, "", nil)
	if revoked.Code != http.StatusNotFound {
		t.Fatalf("closed public URL code=%d body=%s", revoked.Code, revoked.Body.String())
	}
	progress := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/me/progress/"+book.ID+"?token="+token, "", nil)
	if progress.Code != http.StatusOK {
		t.Fatalf("progress code=%d body=%s", progress.Code, progress.Body.String())
	}
	var progressPayload map[string]any
	decodeAudiobookshelfTestResponse(t, progress, &progressPayload)
	if progressPayload["currentTime"] != 1.5 || progressPayload["duration"] != 3.003 {
		t.Fatalf("progress=%#v", progressPayload)
	}
	if tracks[1].ID == "" {
		t.Fatal("fixture track ID is empty")
	}
}

func TestAudiobookshelfIOSStringPlaybackFlags(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	store, book, _, _ := newAudiobookshelfPlaybackFixture(t, auth, 1001)
	handler := newAudiobookshelfPlayback(auth, store)
	token, _ := audiobookshelfTestLogin(t, auth)

	play := audiobookshelfTestRequest(t, handler, http.MethodPost,
		"/audiobookshelf/api/items/"+book.ID+"/play",
		`{"forceDirectPlay":"1","forceTranscode":"","mediaPlayer":"AVPlayer","deviceInfo":{"manufacturer":"Apple"}}`,
		map[string]string{"Authorization": "Bearer " + token})
	if play.Code != http.StatusOK {
		t.Fatalf("iOS play code=%d body=%s", play.Code, play.Body.String())
	}
}

func TestAudiobookshelfConcurrentRangeRequestsRemainBounded(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	store, book, tracks, _ := newAudiobookshelfPlaybackFixture(t, auth, 1001)
	handler := newAudiobookshelfPlayback(auth, store)
	token, _ := audiobookshelfTestLogin(t, auth)

	var logMu sync.Mutex
	logKeys := make(map[string]struct{})
	handler.logf = func(key, _ string, _ ...any) {
		logMu.Lock()
		logKeys[key] = struct{}{}
		logMu.Unlock()
	}

	const workers = 64
	statuses := make(chan int, workers)
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			target := "/audiobookshelf/api/items/" + book.ID + "/file/" + tracks[0].ID + "?token=" + token
			request := httptest.NewRequest(http.MethodGet, target, nil)
			request.Header.Set("Range", "bytes=0-1")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			statuses <- recorder.Code
		}()
	}
	wait.Wait()
	close(statuses)
	for status := range statuses {
		if status != http.StatusPartialContent {
			t.Fatalf("concurrent range status=%d", status)
		}
	}
	if len(logKeys) != 1 {
		t.Fatalf("range log keys=%d want=1 keys=%v", len(logKeys), logKeys)
	}
}

func TestAudiobookshelfItemFilesCoverAndQueryToken(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	store, book, tracks, contents := newAudiobookshelfPlaybackFixture(t, auth, 1234)
	handler := newAudiobookshelfPlayback(auth, store)
	token, _ := audiobookshelfTestLogin(t, auth)

	fileURL := "/audiobookshelf/api/items/" + book.ID + "/file/" + tracks[0].ID + "?token=" + token
	fileResponse := audiobookshelfTestRequest(t, handler, http.MethodGet, fileURL, "", map[string]string{"Range": "bytes=0-2"})
	if fileResponse.Code != http.StatusPartialContent || fileResponse.Body.String() != contents[0][:3] || fileResponse.Header().Get("Content-Type") != "audio/mp4" {
		t.Fatalf("file code=%d type=%q body=%q", fileResponse.Code, fileResponse.Header().Get("Content-Type"), fileResponse.Body.String())
	}
	download := audiobookshelfTestRequest(t, handler, http.MethodHead,
		"/audiobookshelf/api/items/"+book.ID+"/file/"+tracks[0].ID+"/download?token="+token, "", nil)
	if download.Code != http.StatusOK || !strings.HasPrefix(download.Header().Get("Content-Disposition"), "attachment;") || download.Header().Get("Content-Type") != "audio/mp4" {
		t.Fatalf("download code=%d headers=%v", download.Code, download.Header())
	}
	itemDownload := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/items/"+book.ID+"/download?token="+token, "", map[string]string{"Range": "bytes=2-5"})
	if itemDownload.Code != http.StatusPartialContent || itemDownload.Body.String() != contents[0][2:6] {
		t.Fatalf("item download code=%d body=%q headers=%v", itemDownload.Code, itemDownload.Body.String(), itemDownload.Header())
	}
	cover := audiobookshelfTestRequest(t, handler, http.MethodHead,
		"/audiobookshelf/api/items/"+book.ID+"/cover?token="+token, "", nil)
	if cover.Code != http.StatusOK || cover.Header().Get("Content-Type") != "image/png" || cover.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("cover code=%d headers=%v", cover.Code, cover.Header())
	}
	publicCover := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/items/"+book.ID+"/cover", "", nil)
	if publicCover.Code != http.StatusOK || publicCover.Body.String() != "png-cover" || publicCover.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("public cover code=%d type=%q body=%q", publicCover.Code, publicCover.Header().Get("Content-Type"), publicCover.Body.String())
	}
	unauthorized := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/items/"+book.ID+"/file/"+tracks[0].ID, "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized code=%d body=%s", unauthorized.Code, unauthorized.Body.String())
	}
}

func TestAudiobookshelfProgressCompletionAndCompatibilityRoutes(t *testing.T) {
	auth, cfg := newAudiobookshelfTestAuth(t)
	store, book, _, _ := newAudiobookshelfPlaybackFixture(t, auth, 100000)
	handler := newAudiobookshelfPlayback(auth, store)
	token, _ := audiobookshelfTestLogin(t, auth)
	headers := map[string]string{"Authorization": "Bearer " + token}
	userID := audiobookshelfUserID(cfg.AuthUsername)
	if _, _, err := store.UpsertProgress(context.Background(), audiobook.Progress{
		UserID: userID, BookID: book.ID, PositionMS: book.DurationMS, DurationMS: book.DurationMS,
		Completed: true, UpdatedAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}

	play := audiobookshelfTestRequest(t, handler, http.MethodPost,
		"/audiobookshelf/api/items/"+book.ID+"/play", `{}`, headers)
	if play.Code != http.StatusOK {
		t.Fatalf("completed play code=%d body=%s", play.Code, play.Body.String())
	}
	var session map[string]any
	decodeAudiobookshelfTestResponse(t, play, &session)
	if session["currentTime"] != float64(0) || session["startTime"] != float64(0) {
		t.Fatalf("completed play did not restart: %#v", session)
	}

	unfinish := audiobookshelfTestRequest(t, handler, http.MethodPatch,
		"/audiobookshelf/api/me/progress/"+book.ID, `{"isFinished":false,"currentTime":42}`, headers)
	if unfinish.Code != http.StatusOK {
		t.Fatalf("unfinish code=%d body=%s", unfinish.Code, unfinish.Body.String())
	}
	var unfinishPayload map[string]any
	decodeAudiobookshelfTestResponse(t, unfinish, &unfinishPayload)
	if unfinishPayload["isFinished"] != false || unfinishPayload["currentTime"] != float64(0) {
		t.Fatalf("unfinish payload=%#v", unfinishPayload)
	}

	nearEnd := audiobookshelfTestRequest(t, handler, http.MethodPatch,
		"/audiobookshelf/api/me/progress/"+book.ID, `{"currentTime":91,"duration":100}`, headers)
	if nearEnd.Code != http.StatusOK {
		t.Fatalf("near-end code=%d body=%s", nearEnd.Code, nearEnd.Body.String())
	}
	var nearEndPayload map[string]any
	decodeAudiobookshelfTestResponse(t, nearEnd, &nearEndPayload)
	if nearEndPayload["isFinished"] != true || nearEndPayload["progress"] != float64(1) || nearEndPayload["currentTime"] != float64(91) {
		t.Fatalf("near-end payload=%#v", nearEndPayload)
	}

	boundary := audiobookshelfTestRequest(t, handler, http.MethodPatch,
		"/audiobookshelf/api/me/progress/"+book.ID, `{"currentTime":90}`, headers)
	if boundary.Code != http.StatusOK {
		t.Fatalf("boundary code=%d body=%s", boundary.Code, boundary.Body.String())
	}
	var boundaryPayload map[string]any
	decodeAudiobookshelfTestResponse(t, boundary, &boundaryPayload)
	if boundaryPayload["isFinished"] != false {
		t.Fatalf("exact threshold payload=%#v", boundaryPayload)
	}

	batch := audiobookshelfTestRequest(t, handler, http.MethodPatch,
		"/audiobookshelf/api/me/progress/batch/update", `[{"libraryItemId":"`+book.ID+`","currentTime":20,"duration":100}]`, headers)
	if batch.Code != http.StatusOK {
		t.Fatalf("batch code=%d body=%s", batch.Code, batch.Body.String())
	}
	stored, found, err := store.GetProgress(context.Background(), userID, book.ID)
	if err != nil || !found || stored.PositionMS != 20000 || stored.Completed {
		t.Fatalf("batch stored=%+v found=%v err=%v", stored, found, err)
	}

	playAgain := audiobookshelfTestRequest(t, handler, http.MethodPost,
		"/audiobookshelf/api/items/"+book.ID+"/play", `{}`, headers)
	if playAgain.Code != http.StatusOK {
		t.Fatalf("second play code=%d body=%s", playAgain.Code, playAgain.Body.String())
	}
	var secondSession map[string]any
	decodeAudiobookshelfTestResponse(t, playAgain, &secondSession)
	secondSessionID, _ := secondSession["id"].(string)
	closeResponse := audiobookshelfTestRequest(t, handler, http.MethodPost,
		"/audiobookshelf/api/session/"+secondSessionID+"/close", `{"currentTime":91,"duration":100}`, headers)
	if closeResponse.Code != http.StatusOK {
		t.Fatalf("near-end close code=%d body=%s", closeResponse.Code, closeResponse.Body.String())
	}
	stored, found, err = store.GetProgress(context.Background(), userID, book.ID)
	if err != nil || !found || !stored.Completed {
		t.Fatalf("near-end close stored=%+v found=%v err=%v", stored, found, err)
	}

	removed := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/me/progress/"+book.ID+"/remove-from-continue-listening", "", headers)
	if removed.Code != http.StatusOK {
		t.Fatalf("remove-from-continue-listening code=%d body=%s", removed.Code, removed.Body.String())
	}
	stored, found, err = store.GetProgress(context.Background(), userID, book.ID)
	if err != nil || !found || !stored.HideFromContinueListening {
		t.Fatalf("hidden progress=%+v found=%v err=%v", stored, found, err)
	}
	hiddenItems := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/me/items-in-progress", "", headers)
	if hiddenItems.Code != http.StatusOK || strings.Contains(hiddenItems.Body.String(), `"id":"`+book.ID+`"`) {
		t.Fatalf("hidden item remained in continue listening: code=%d body=%s", hiddenItems.Code, hiddenItems.Body.String())
	}
	resumed := audiobookshelfTestRequest(t, handler, http.MethodPatch,
		"/audiobookshelf/api/me/progress/"+book.ID, `{"currentTime":20,"duration":100,"isFinished":false}`, headers)
	if resumed.Code != http.StatusOK {
		t.Fatalf("resume hidden progress code=%d body=%s", resumed.Code, resumed.Body.String())
	}
	stored, found, err = store.GetProgress(context.Background(), userID, book.ID)
	if err != nil || !found || stored.HideFromContinueListening || stored.Completed {
		t.Fatalf("resumed progress=%+v found=%v err=%v", stored, found, err)
	}
}

func TestAudiobookshelfItemsInProgressContractOrderAndLimit(t *testing.T) {
	auth, cfg := newAudiobookshelfTestAuth(t)
	store, book, _, _ := newAudiobookshelfPlaybackFixture(t, auth, 3000)
	for _, title := range []string{"Second Book", "Third Book"} {
		dir := filepath.Join(book.RootPath, title)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "01.m4b"), []byte(title), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Scan(context.Background(), book.RootPath, audiobook.ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), audiobook.BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 3 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	base := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	rank := map[string]int{"Test Book": 1, "Second Book": 2, "Third Book": 3}
	bookIDs := make(map[string]string, len(books.Items))
	for _, item := range books.Items {
		trackPage, err := store.ListTracks(context.Background(), item.ID, audiobook.TrackListOptions{Limit: 1})
		if err != nil || len(trackPage.Items) != 1 {
			t.Fatalf("tracks for %q=%+v err=%v", item.Title, trackPage.Items, err)
		}
		bookIDs[item.Title] = item.ID
		if _, _, err := store.UpsertProgress(context.Background(), audiobook.Progress{
			UserID: audiobookshelfUserID(cfg.AuthUsername), BookID: item.ID, TrackID: trackPage.Items[0].ID,
			PositionMS: 100, DurationMS: 1000, UpdatedAt: base.Add(time.Duration(rank[item.Title]) * time.Second).Format(time.RFC3339Nano),
		}); err != nil {
			t.Fatal(err)
		}
	}

	handler := newAudiobookshelfPlayback(auth, store)
	token, _ := audiobookshelfTestLogin(t, auth)
	response := audiobookshelfTestRequest(t, handler, http.MethodGet,
		"/audiobookshelf/api/me/items-in-progress?limit=2&token="+token, "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("items-in-progress code=%d body=%s", response.Code, response.Body.String())
	}
	var payload map[string]any
	decodeAudiobookshelfTestResponse(t, response, &payload)
	items, ok := payload["libraryItems"].([]any)
	if len(payload) != 1 || !ok || len(items) != 2 {
		t.Fatalf("items-in-progress payload=%#v", payload)
	}
	for index, title := range []string{"Third Book", "Second Book"} {
		item, ok := items[index].(map[string]any)
		if !ok || item["id"] != bookIDs[title] {
			t.Fatalf("item %d=%#v want title %q id %q", index, items[index], title, bookIDs[title])
		}
		progress, ok := item["userMediaProgress"].(map[string]any)
		if !ok || progress["libraryItemId"] != bookIDs[title] {
			t.Fatalf("item %d progress=%#v", index, item["userMediaProgress"])
		}
		wantUpdate := float64(base.Add(time.Duration(rank[title]) * time.Second).UnixMilli())
		if item["progressLastUpdate"] != wantUpdate || progress["lastUpdate"] != wantUpdate {
			t.Fatalf("item %d update=%#v progress=%#v want=%v", index, item["progressLastUpdate"], progress["lastUpdate"], wantUpdate)
		}
	}
}

func TestAudiobookshelfProgressBookmarksAndOfflineConflict(t *testing.T) {
	auth, cfg := newAudiobookshelfTestAuth(t)
	store, book, _, _ := newAudiobookshelfPlaybackFixture(t, auth, 3000)
	handler := newAudiobookshelfPlayback(auth, store)
	handler.now = time.Now
	token, _ := audiobookshelfTestLogin(t, auth)
	headers := map[string]string{"Authorization": "Bearer " + token}

	progress := audiobookshelfTestRequest(t, handler, http.MethodPatch,
		"/audiobookshelf/api/me/progress/"+book.ID, `{"currentTime":2.5,"duration":3}`, headers)
	if progress.Code != http.StatusOK {
		t.Fatalf("patch progress code=%d body=%s", progress.Code, progress.Body.String())
	}
	oldUpdate := time.Now().Add(-time.Hour).UnixMilli()
	localBody := fmt.Sprintf(`{"id":"offline-old","userId":"%s","libraryItemId":"%s","currentTime":0.5,"duration":3,"updatedAt":%d}`,
		audiobookshelfUserID(cfg.AuthUsername), book.ID, oldUpdate)
	local := audiobookshelfTestRequest(t, handler, http.MethodPost, "/audiobookshelf/api/session/local", localBody, headers)
	if local.Code != http.StatusOK {
		t.Fatalf("local code=%d body=%s", local.Code, local.Body.String())
	}
	var localResult map[string]any
	decodeAudiobookshelfTestResponse(t, local, &localResult)
	if localResult["success"] != true || localResult["progressSynced"] != false {
		t.Fatalf("local result=%#v", localResult)
	}
	localAllBody := fmt.Sprintf(`{"sessions":[{"id":"offline-batch","userId":"%s","libraryItemId":"%s","currentTime":0.75,"duration":3,"updatedAt":%d}]}`,
		audiobookshelfUserID(cfg.AuthUsername), book.ID, oldUpdate)
	localAll := audiobookshelfTestRequest(t, handler, http.MethodPost, "/audiobookshelf/api/session/local-all", localAllBody, headers)
	if localAll.Code != http.StatusOK || !strings.Contains(localAll.Body.String(), `"id":"offline-batch"`) || !strings.Contains(localAll.Body.String(), `"progressSynced":false`) {
		t.Fatalf("local-all code=%d body=%s", localAll.Code, localAll.Body.String())
	}
	stored, found, err := store.GetProgress(context.Background(), audiobookshelfUserID(cfg.AuthUsername), book.ID)
	if err != nil || !found || stored.PositionMS != 2500 {
		t.Fatalf("stored=%+v found=%v err=%v", stored, found, err)
	}
	foreign := audiobookshelfTestRequest(t, handler, http.MethodPost, "/audiobookshelf/api/session/local",
		fmt.Sprintf(`{"id":"foreign","userId":"other","libraryItemId":"%s","duration":3}`, book.ID), headers)
	if foreign.Code != http.StatusForbidden {
		t.Fatalf("foreign code=%d body=%s", foreign.Code, foreign.Body.String())
	}

	bookmarkURL := "/audiobookshelf/api/me/item/" + book.ID + "/bookmark"
	created := audiobookshelfTestRequest(t, handler, http.MethodPost, bookmarkURL, `{"time":1.25,"title":"first"}`, headers)
	if created.Code != http.StatusOK {
		t.Fatalf("create bookmark code=%d body=%s", created.Code, created.Body.String())
	}
	updated := audiobookshelfTestRequest(t, handler, http.MethodPatch, bookmarkURL, `{"time":1.25,"title":"updated"}`, headers)
	if updated.Code != http.StatusOK {
		t.Fatalf("update bookmark code=%d body=%s", updated.Code, updated.Body.String())
	}
	listed := audiobookshelfTestRequest(t, handler, http.MethodGet, bookmarkURL+"?token="+token, "", nil)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"title":"updated"`) {
		t.Fatalf("list bookmark code=%d body=%s", listed.Code, listed.Body.String())
	}
	deleted := audiobookshelfTestRequest(t, handler, http.MethodDelete, bookmarkURL+"/1.25", "", headers)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete bookmark code=%d body=%s", deleted.Code, deleted.Body.String())
	}
}

func TestAudiobookshelfMeAndUserUpdatedEvents(t *testing.T) {
	auth, cfg := newAudiobookshelfTestAuth(t)
	store, book, _, _ := newAudiobookshelfPlaybackFixture(t, auth, 3000)
	handler := newAudiobookshelfPlayback(auth, store)
	handler.now = time.Now
	var progressEvents []map[string]any
	var userEvents []map[string]any
	handler.onProgress = func(userID string, payload any) {
		if userID != audiobookshelfUserID(cfg.AuthUsername) {
			t.Fatalf("progress event user=%q", userID)
		}
		progressEvents = append(progressEvents, payload.(map[string]any))
	}
	handler.onUserUpdated = func(userID string, payload any) {
		if userID != audiobookshelfUserID(cfg.AuthUsername) {
			t.Fatalf("user event user=%q", userID)
		}
		userEvents = append(userEvents, payload.(map[string]any))
	}
	token, _ := audiobookshelfTestLogin(t, auth)
	headers := map[string]string{"Authorization": "Bearer " + token}

	progress := audiobookshelfTestRequest(t, handler, http.MethodPatch,
		"/audiobookshelf/api/me/progress/"+book.ID, `{"currentTime":1.5,"duration":3}`, headers)
	if progress.Code != http.StatusOK || len(progressEvents) != 1 || len(userEvents) != 0 {
		t.Fatalf("progress code=%d progressEvents=%d userEvents=%d body=%s", progress.Code, len(progressEvents), len(userEvents), progress.Body.String())
	}
	progressData := progressEvents[0]["data"].(map[string]any)
	if progressData["userId"] != audiobookshelfUserID(cfg.AuthUsername) || progressData["mediaItemType"] != "book" {
		t.Fatalf("progress event=%#v", progressEvents[0])
	}

	meHandler := newAudiobookshelfPlayback(auth, nil)
	openCalled := false
	meHandler.open = func() (*audiobook.Store, error) {
		openCalled = true
		return nil, fmt.Errorf("unexpected playback store open")
	}
	me := audiobookshelfTestRequest(t, meHandler, http.MethodGet, "/audiobookshelf/api/me", "", headers)
	if me.Code != http.StatusOK || openCalled {
		t.Fatalf("me code=%d playbackStoreOpened=%v body=%s", me.Code, openCalled, me.Body.String())
	}
	var mePayload map[string]any
	decodeAudiobookshelfTestResponse(t, me, &mePayload)
	if got := len(mePayload["mediaProgress"].([]any)); got != 1 {
		t.Fatalf("me progress count=%d payload=%#v", got, mePayload)
	}
	if got := len(mePayload["bookmarks"].([]any)); got != 0 {
		t.Fatalf("me bookmark count=%d payload=%#v", got, mePayload)
	}

	bookmarkURL := "/audiobookshelf/api/me/item/" + book.ID + "/bookmark"
	created := audiobookshelfTestRequest(t, handler, http.MethodPost, bookmarkURL, `{"time":1.25,"title":"first"}`, headers)
	updated := audiobookshelfTestRequest(t, handler, http.MethodPatch, bookmarkURL, `{"time":1.25,"title":"updated"}`, headers)
	deleted := audiobookshelfTestRequest(t, handler, http.MethodDelete, bookmarkURL+"/1.25", "", headers)
	progressDeleted := audiobookshelfTestRequest(t, handler, http.MethodDelete, "/audiobookshelf/api/me/progress/"+book.ID, "", headers)
	for name, response := range map[string]*httptest.ResponseRecorder{
		"bookmark create": created, "bookmark update": updated, "bookmark delete": deleted, "progress delete": progressDeleted,
	} {
		if response.Code != http.StatusOK {
			t.Fatalf("%s code=%d body=%s", name, response.Code, response.Body.String())
		}
	}
	if len(userEvents) != 4 {
		t.Fatalf("user_updated count=%d events=%#v", len(userEvents), userEvents)
	}
	if bookmarks := userEvents[0]["bookmarks"].([]any); len(bookmarks) != 1 || bookmarks[0].(map[string]any)["title"] != "first" {
		t.Fatalf("create event bookmarks=%#v", bookmarks)
	}
	if bookmarks := userEvents[1]["bookmarks"].([]any); len(bookmarks) != 1 || bookmarks[0].(map[string]any)["title"] != "updated" {
		t.Fatalf("update event bookmarks=%#v", bookmarks)
	}
	if bookmarks := userEvents[2]["bookmarks"].([]any); len(bookmarks) != 0 {
		t.Fatalf("delete event bookmarks=%#v", bookmarks)
	}
	if progress := userEvents[3]["mediaProgress"].([]any); len(progress) != 0 {
		t.Fatalf("progress delete event=%#v", progress)
	}
	if len(progressEvents) != 1 {
		t.Fatalf("progress event was replaced or duplicated: %#v", progressEvents)
	}
}

func newAudiobookshelfPlaybackFixture(t *testing.T, auth *audiobookshelfAuth, durations ...int64) (*audiobook.Store, audiobook.Book, []audiobook.Track, []string) {
	t.Helper()
	root := t.TempDir()
	bookDir := filepath.Join(root, "Test Book")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := make([]string, len(durations))
	for index := range durations {
		contents[index] = fmt.Sprintf("m4b-track-%d-contents", index+1)
		if err := os.WriteFile(filepath.Join(bookDir, fmt.Sprintf("%02d.m4b", index+1)), []byte(contents[index]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bookDir, "cover.png"), []byte("png-cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := audiobook.Open(auth.paths.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.Scan(context.Background(), root, audiobook.ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), audiobook.BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	book := books.Items[0]
	trackPage, err := store.ListTracks(context.Background(), book.ID, audiobook.TrackListOptions{Limit: 10})
	if err != nil || len(trackPage.Items) != len(durations) {
		t.Fatalf("tracks=%+v err=%v", trackPage.Items, err)
	}
	db, err := core.OpenSQLiteDB(filepath.Join(auth.paths.ConfigDir, audiobook.DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var total int64
	for index, track := range trackPage.Items {
		if _, err := db.Exec("UPDATE tracks SET duration_ms = ? WHERE id = ?", durations[index], track.ID); err != nil {
			t.Fatal(err)
		}
		trackPage.Items[index].DurationMS = durations[index]
		total += durations[index]
	}
	if _, err := db.Exec("UPDATE books SET duration_ms = ? WHERE id = ?", total, book.ID); err != nil {
		t.Fatal(err)
	}
	book.DurationMS = total
	return store, book, trackPage.Items, contents
}
