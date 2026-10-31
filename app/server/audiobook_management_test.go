package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/audiobook"
)

func TestAudiobookManagementMethodsMetadata(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryFixture(t, store)
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	handler := api.flowpanHandler()

	response := serveAudiobookManagementRequest(t, handler, http.MethodPost, "/api/audiobooks/books/"+book.ID, nil, "")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, PATCH" {
		t.Fatalf("unexpected method response status=%d allow=%q body=%s", response.Code, response.Header().Get("Allow"), response.Body.String())
	}

	response = serveAudiobookManagementRequest(t, handler, http.MethodPatch, "/api/audiobooks/books/"+book.ID,
		strings.NewReader(`{"title":"Managed Book","author":"Jane Doe","tags":["favorite"],"explicit":true}`), "application/json")
	var updated map[string]any
	if code := decodeAudiobookManagementResponse(t, response, &updated); code != http.StatusOK || updated["title"] != "Managed Book" || updated["author"] != "Jane Doe" || updated["explicit"] != true {
		t.Fatalf("unexpected metadata response code=%d data=%#v body=%s", code, updated, response.Body.String())
	}

}

func TestAudiobookManagementMethodMatrix(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryFixture(t, store)
	handler := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil).flowpanHandler()
	for _, test := range []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPost, "/api/audiobooks/books/" + book.ID, "GET, PATCH"},
		{http.MethodPost, "/api/audiobooks/books/" + book.ID + "/chapters", "GET, PATCH"},
		{http.MethodPatch, "/api/audiobooks/books/" + book.ID + "/files", "GET"},
		{http.MethodGet, "/api/audiobooks/books/" + book.ID + "/cover", "POST"},
		{http.MethodGet, "/api/audiobooks/books/" + book.ID + "/rescan", "POST"},
	} {
		response := serveAudiobookManagementRequest(t, handler, test.method, test.path, nil, "")
		if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != test.allow {
			t.Fatalf("%s %s status=%d allow=%q body=%s", test.method, test.path, response.Code, response.Header().Get("Allow"), response.Body.String())
		}
	}
}

func TestAudiobookManagementChaptersPaginationAndUpdate(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryTracksFixture(t, store, 3)
	tracks, err := store.AllTracks(context.Background(), book.ID)
	if err != nil || len(tracks) != 3 {
		t.Fatalf("tracks=%d err=%v", len(tracks), err)
	}
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	handler := api.flowpanHandler()

	response := serveAudiobookManagementRequest(t, handler, http.MethodGet, "/api/audiobooks/books/"+book.ID+"/chapters?offset=1&limit=1", nil, "")
	var page struct {
		Items  []audiobookChapterDTO `json:"items"`
		Offset int                   `json:"offset"`
		Limit  int                   `json:"limit"`
		Total  int                   `json:"total"`
	}
	if code := decodeAudiobookManagementResponse(t, response, &page); code != http.StatusOK || page.Offset != 1 || page.Limit != 1 || page.Total != 3 || len(page.Items) != 1 || page.Items[0].TrackID != tracks[1].ID || page.Items[0].TrackNumber != tracks[1].TrackNumber || page.Items[0].Order != 2 {
		t.Fatalf("unexpected chapter page code=%d page=%+v body=%s", code, page, response.Body.String())
	}

	body, err := json.Marshal(audiobookChapterUpdateRequest{Items: []audiobook.ChapterUpdate{{
		TrackID: tracks[1].ID, Title: "Updated Chapter",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte(`"track_number"`)) {
		t.Fatalf("optional track_number was serialized: %s", body)
	}
	response = serveAudiobookManagementRequest(t, handler, http.MethodPatch, "/api/audiobooks/books/"+book.ID+"/chapters", bytes.NewReader(body), "application/json")
	var result struct {
		Updated int `json:"updated"`
	}
	if code := decodeAudiobookManagementResponse(t, response, &result); code != http.StatusOK || result.Updated != 1 {
		t.Fatalf("unexpected chapter update code=%d data=%+v body=%s", code, result, response.Body.String())
	}
	track, found, err := store.GetTrack(context.Background(), tracks[1].ID)
	if err != nil || !found || track.Title != "Updated Chapter" || track.TrackNumber != tracks[1].TrackNumber {
		t.Fatalf("updated track found=%t track=%+v err=%v", found, track, err)
	}

	trackNumber := 9
	body, err = json.Marshal(audiobookChapterUpdateRequest{Items: []audiobook.ChapterUpdate{{
		TrackID: tracks[1].ID, Title: "Updated Chapter", TrackNumber: &trackNumber,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	response = serveAudiobookManagementRequest(t, handler, http.MethodPatch, "/api/audiobooks/books/"+book.ID+"/chapters", bytes.NewReader(body), "application/json")
	if code := decodeAudiobookManagementResponse(t, response, &result); code != http.StatusOK || result.Updated != 1 {
		t.Fatalf("unexpected track number update code=%d data=%+v body=%s", code, result, response.Body.String())
	}
	track, found, err = store.GetTrack(context.Background(), tracks[1].ID)
	if err != nil || !found || track.TrackNumber != trackNumber {
		t.Fatalf("updated track number found=%t track=%+v err=%v", found, track, err)
	}

	response = serveAudiobookManagementRequest(t, handler, http.MethodPost, "/api/audiobooks/books/"+book.ID+"/chapters", nil, "")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, PATCH" {
		t.Fatalf("unexpected chapter method response status=%d allow=%q", response.Code, response.Header().Get("Allow"))
	}
}

func TestAudiobookManagementFilesPaginationAndFullPathVisibility(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryTracksFixture(t, store, 3)
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	api.authenticated = func(*http.Request) bool { return true }
	handler := api.flowpanHandler()

	path := "/api/audiobooks/books/" + book.ID + "/files?offset=1&limit=1"
	response := serveAudiobookManagementRequest(t, handler, http.MethodGet, path, nil, "")
	var page struct {
		Items  []audiobookFileDTO `json:"items"`
		Offset int                `json:"offset"`
		Limit  int                `json:"limit"`
		Total  int                `json:"total"`
	}
	if code := decodeAudiobookManagementResponse(t, response, &page); code != http.StatusOK || page.Offset != 1 || page.Limit != 1 || page.Total != 3 || len(page.Items) != 1 || page.Items[0].ID == "" || page.Items[0].Name == "" || page.Items[0].RelPath == "" || page.Items[0].FullPath == "" {
		t.Fatalf("unexpected file page code=%d page=%+v body=%s", code, page, response.Body.String())
	}

	api.authenticated = func(*http.Request) bool { return false }
	response = serveAudiobookManagementRequest(t, handler, http.MethodGet, path, nil, "")
	if code := decodeAudiobookManagementResponse(t, response, nil); code != http.StatusOK || strings.Contains(response.Body.String(), `"full_path"`) {
		t.Fatalf("full path leaked code=%d body=%s", code, response.Body.String())
	}

	response = serveAudiobookManagementRequest(t, handler, http.MethodPatch, "/api/audiobooks/books/"+book.ID+"/files", nil, "")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("unexpected files method response status=%d allow=%q", response.Code, response.Header().Get("Allow"))
	}
}

func TestAudiobookManagementCoverValidationAndPrivateURLBlocking(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryFixture(t, store)
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	handler := api.flowpanHandler()
	path := "/api/audiobooks/books/" + book.ID + "/cover"

	var imageData bytes.Buffer
	coverImage := image.NewRGBA(image.Rect(0, 0, 2, 2))
	coverImage.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	if err := png.Encode(&imageData, coverImage); err != nil {
		t.Fatal(err)
	}
	body, contentType := audiobookMultipartCover(t, imageData.Bytes())
	response := serveAudiobookManagementRequest(t, handler, http.MethodPost, path, body, contentType)
	if code := decodeAudiobookManagementResponse(t, response, nil); code != http.StatusOK {
		t.Fatalf("valid cover rejected code=%d body=%s", code, response.Body.String())
	}
	updated, found, err := store.GetBook(context.Background(), book.ID)
	if err != nil || !found || filepath.Base(updated.CoverPath) != "cover.jpg" {
		t.Fatalf("cover metadata found=%t book=%+v err=%v", found, updated, err)
	}
	cover, err := os.Open(updated.CoverPath)
	if err != nil {
		t.Fatal(err)
	}
	_, format, decodeErr := image.DecodeConfig(cover)
	_ = cover.Close()
	if decodeErr != nil || format != "jpeg" {
		t.Fatalf("stored cover format=%q err=%v", format, decodeErr)
	}

	body, contentType = audiobookMultipartCover(t, []byte("not an image"))
	response = serveAudiobookManagementRequest(t, handler, http.MethodPost, path, body, contentType)
	if code := decodeAudiobookManagementResponse(t, response, nil); code != http.StatusBadRequest {
		t.Fatalf("invalid image accepted code=%d body=%s", code, response.Body.String())
	}

	response = serveAudiobookManagementRequest(t, handler, http.MethodPost, path,
		strings.NewReader(`{"url":"http://127.0.0.1/cover.jpg"}`), "application/json")
	if code := decodeAudiobookManagementResponse(t, response, nil); code != http.StatusBadRequest {
		t.Fatalf("private URL accepted code=%d body=%s", code, response.Body.String())
	}

	requests := 0
	client := newAudiobookManagementHTTPClient(audiobookRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"http://127.0.0.1/private.jpg"}},
			Body:       http.NoBody,
			Request:    request,
		}, nil
	}))
	if _, err := fetchAudiobookCover(context.Background(), client, "https://public.example/cover.jpg"); err == nil || requests != 1 {
		t.Fatalf("private redirect was not blocked requests=%d err=%v", requests, err)
	}

	for _, rawURL := range []string{
		"http://localhost/cover.jpg",
		"http://10.0.0.1/cover.jpg",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]/cover.jpg",
		"http://[fe80::1]/cover.jpg",
	} {
		if err := validateAudiobookRemoteURL(rawURL); err == nil {
			t.Fatalf("restricted URL accepted: %s", rawURL)
		}
	}
	if _, err := readAudiobookCoverBytes(bytes.NewReader(make([]byte, audiobookCoverMaxBytes+1))); err == nil {
		t.Fatal("oversized cover was accepted")
	}
}

func TestWriteAudiobookCoverAtomicRejectsUnsafePaths(t *testing.T) {
	root := t.TempDir()
	bookPath := filepath.Join(root, "book")
	outside := t.TempDir()
	if err := os.Mkdir(bookPath, 0o755); err != nil {
		t.Fatal(err)
	}
	book := audiobook.Book{RootPath: root, Path: bookPath}

	coverPath, err := writeAudiobookCoverAtomic(book, []byte("first"))
	if err != nil || coverPath != filepath.Join(bookPath, "cover.jpg") {
		t.Fatalf("write cover path=%q err=%v", coverPath, err)
	}
	if _, err := writeAudiobookCoverAtomic(book, []byte("second")); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(bookPath, "cover.jpg"))
	if err != nil || string(stored) != "second" {
		t.Fatalf("stored cover=%q err=%v", stored, err)
	}
	if temporary, err := filepath.Glob(filepath.Join(bookPath, ".cover-*.tmp")); err != nil || len(temporary) != 0 {
		t.Fatalf("temporary cover files=%v err=%v", temporary, err)
	}

	if _, err := writeAudiobookCoverAtomic(audiobook.Book{RootPath: root, Path: outside}, []byte("escape")); err == nil {
		t.Fatal("cover path outside the library root was accepted")
	}

	t.Run("cover symlink", func(t *testing.T) {
		symlinkBookPath := filepath.Join(root, "symlink-cover-book")
		if err := os.Mkdir(symlinkBookPath, 0o755); err != nil {
			t.Fatal(err)
		}
		victim := filepath.Join(outside, "victim.jpg")
		if err := os.WriteFile(victim, []byte("sentinel"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, filepath.Join(symlinkBookPath, "cover.jpg")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := writeAudiobookCoverAtomic(audiobook.Book{RootPath: root, Path: symlinkBookPath}, []byte("overwrite")); err == nil {
			t.Fatal("cover.jpg symlink was accepted")
		}
		data, err := os.ReadFile(victim)
		if err != nil || string(data) != "sentinel" {
			t.Fatalf("symlink target changed data=%q err=%v", data, err)
		}
	})

	t.Run("book directory symlink escape", func(t *testing.T) {
		linkedBook := filepath.Join(root, "linked-book")
		if err := os.Symlink(outside, linkedBook); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := writeAudiobookCoverAtomic(audiobook.Book{RootPath: root, Path: linkedBook}, []byte("escape")); err == nil {
			t.Fatal("book directory symlink escape was accepted")
		}
	})
}

func TestAudiobookManagementRootRescan(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryFixture(t, store)
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	handler := api.flowpanHandler()

	api.rescan = func(_ *audiobook.Store, got audiobook.Book) bool {
		if got.ID != book.ID || got.RootPath != book.RootPath {
			t.Fatalf("unexpected rescan book=%+v", got)
		}
		return true
	}
	response := serveAudiobookManagementRequest(t, handler, http.MethodPost, "/api/audiobooks/books/"+book.ID+"/rescan", nil, "")
	var scheduled struct {
		Scheduled bool   `json:"scheduled"`
		Scope     string `json:"scope"`
		RootPath  string `json:"root_path"`
		BookID    string `json:"book_id"`
	}
	if code := decodeAudiobookManagementResponse(t, response, &scheduled); code != http.StatusOK || !scheduled.Scheduled || scheduled.Scope != "root" || scheduled.RootPath != book.RootPath || scheduled.BookID != book.ID {
		t.Fatalf("unexpected rescan code=%d data=%+v body=%s", code, scheduled, response.Body.String())
	}
}

type audiobookRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f audiobookRoundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func serveAudiobookManagementRequest(t *testing.T, handler http.Handler, method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, body)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decodeAudiobookManagementResponse(t *testing.T, response *httptest.ResponseRecorder, data any) int {
	t.Helper()
	var envelope struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response status=%d body=%s: %v", response.Code, response.Body.String(), err)
	}
	if data != nil {
		if err := json.Unmarshal(envelope.Data, data); err != nil {
			t.Fatalf("decode response data body=%s: %v", response.Body.String(), err)
		}
	}
	return envelope.Code
}

func audiobookMultipartCover(t *testing.T, data []byte) (*bytes.Reader, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "cover.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(body.Bytes()), writer.FormDataContentType()
}
