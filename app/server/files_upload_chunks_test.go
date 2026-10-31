package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/service"
)

func receiveCall(t *testing.T, s *server, method, url string, body []byte, checksum string) map[string]any {
	t.Helper()
	r := httptest.NewRequest(method, url, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Upload-CRC32", checksum)
	w := httptest.NewRecorder()
	if strings.Contains(url, "/chunks") {
		s.handleFilesUploadChunks(w, r)
	} else {
		s.handleFilesUpload(w, r)
	}
	var reply struct {
		Code int
		Msg  string
		Data map[string]any
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatal(err, w.Body.String())
	}
	if reply.Code != 200 {
		t.Fatalf("%s %s: %s", method, url, w.Body.String())
	}
	return reply.Data
}

func TestFileReceiveRestartAndExactBytes(t *testing.T) {
	dir := t.TempDir()
	s, err := newServer(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	f, _ := s.flowpanService()
	scope := f.FileBrowserScope()
	content := make([]byte, int(fileReceiveChunk)+37)
	for i := range content {
		content[i] = byte(i % 251)
	}
	in := fileReceiveInit{Name: "音频.flac", Parent: "346948501234567891", Scope: scope, Relative: "书籍/音频.flac", Batch: strings.Repeat("a", 32), Size: int64(len(content)), Modified: 123456, Fingerprint: "1234abcd"}
	payload, _ := json.Marshal(struct {
		Action string `json:"action"`
		fileReceiveInit
	}{"init", in})
	receipt := receiveCall(t, s, "POST", "/api/files/upload", payload, "")
	id := receipt["id"].(string)
	url := "/api/files/upload/chunks?id=" + id + "&scope=" + scope
	first := content[:fileReceiveChunk]
	receiveCall(t, s, "PUT", url+"&offset=0", first, formatCRC32(first))
	path, _ := s.fileUploadPath(id)
	// A crash can leave bytes without a committed receipt; they must be replaced.
	file, _ := os.OpenFile(path+".data", os.O_APPEND|os.O_WRONLY, 0600)
	file.Write([]byte("unacknowledged-tail"))
	file.Close()
	s.close()
	s, err = newServer(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	receipt = receiveCall(t, s, "GET", url, nil, "")
	if int64(receipt["offset"].(float64)) != fileReceiveChunk {
		t.Fatal(receipt)
	}
	in.UploadID = id
	in.Batch = strings.Repeat("b", 32)
	payload, _ = json.Marshal(struct {
		Action string `json:"action"`
		fileReceiveInit
	}{"init", in})
	reused := receiveCall(t, s, "POST", "/api/files/upload", payload, "")
	if reused["id"] != id || reused["batch"] != strings.Repeat("a", 32) {
		t.Fatal("lost original folder batch", reused)
	}
	last := content[fileReceiveChunk:]
	receipt = receiveCall(t, s, "PUT", url+"&offset=8388608", last, formatCRC32(last))
	got, _ := os.ReadFile(path + ".data")
	if !bytes.Equal(got, content) || receipt["phase"] != "staged" {
		t.Fatal("payload mismatch", len(got), receipt)
	}
	rec, _ := readFileUpload(path)
	if rec.Parent != in.Parent || rec.Scope != scope || rec.Receive.Offset != int64(len(content)) {
		t.Fatal(rec)
	}
	t.Logf("restart offset=%d; exact bytes=%d; original parent and folder batch preserved", fileReceiveChunk, len(got))
}

func TestFileReceiveRejectsCorruptionReplayAndIncompleteCommit(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	f, _ := s.flowpanService()
	scope := f.FileBrowserScope()
	data := []byte("seven77")
	in := fileReceiveInit{Name: "test.txt", Parent: "0", Scope: scope, Size: 7, Fingerprint: "12345678"}
	b, _ := json.Marshal(struct {
		Action string `json:"action"`
		fileReceiveInit
	}{"init", in})
	result := receiveCall(t, s, "POST", "/api/files/upload", b, "")
	id := result["id"].(string)
	url := "/api/files/upload/chunks?id=" + id + "&scope=" + scope
	cases := []struct {
		method, url string
		body        []byte
		checksum    string
	}{
		{"PUT", url + "&offset=1", data, formatCRC32(data)},
		{"PUT", url + "&offset=0", data, "00000000"},
		{"PUT", url + "&offset=0", data[:3], formatCRC32(data[:3])},
		{"PUT", strings.Replace(url, scope, "old-scope", 1) + "&offset=0", data, formatCRC32(data)},
		{"POST", "/api/files/upload", []byte(`{"action":"commit","id":"` + id + `"}`), ""},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.url, bytes.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Upload-CRC32", c.checksum)
		w := httptest.NewRecorder()
		if strings.Contains(c.url, "chunks") {
			s.handleFilesUploadChunks(w, r)
		} else {
			s.handleFilesUpload(w, r)
		}
		var response struct{ Code int }
		json.Unmarshal(w.Body.Bytes(), &response)
		if response.Code == 200 {
			t.Fatal("invalid write accepted", w.Body.String())
		}
	}
	path, _ := s.fileUploadPath(id)
	rec, _ := readFileUpload(path)
	info, _ := os.Stat(path + ".data")
	if rec.Receive.Offset != 0 || info.Size() != 0 {
		t.Fatal("invalid write changed receipt or bytes")
	}
	receiveCall(t, s, "PUT", url+"&offset=0", data, formatCRC32(data))
	r := httptest.NewRequest("PUT", url+"&offset=0", bytes.NewReader(data))
	r.Header.Set("X-Upload-CRC32", formatCRC32(data))
	w := httptest.NewRecorder()
	s.handleFilesUploadChunks(w, r)
	if w.Code != 409 {
		t.Fatal("duplicate completed chunk accepted", w.Code)
	}
	if formatCRC32([]byte("123456789")) != "cbf43926" {
		t.Fatal("CRC standard vector")
	}
}

func TestFileReceiveReservationMatchingAndEmptyFile(t *testing.T) {
	s := taskFixture(t)
	account := &service.FileAccount{ID: "main", Scope: "fixture-scope"}
	in := fileReceiveInit{Name: "large.m4b", Parent: "0", Scope: account.Scope, Size: 3 << 30, Fingerprint: "12345678"}
	receipt, err := s.initFileReceive(account, in)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := s.fileUploadPath(receipt["id"].(string))
	info, _ := os.Stat(path + ".data")
	if info.Size() != 0 || receipt["size"] != int64(3<<30) {
		t.Fatal("large upload preallocated or rejected")
	}
	in.UploadID = receipt["id"].(string)
	in.Fingerprint = "87654321"
	if _, err = s.initFileReceive(account, in); err == nil {
		t.Fatal("wrong file resumed")
	}
	in.UploadID = ""
	in.Size = fileReceiveLimit + 1
	if _, err = s.initFileReceive(account, in); err == nil {
		t.Fatal("limit bypass")
	}
	in.Size = 0
	in.Name = "empty.txt"
	empty, err := s.initFileReceive(account, in)
	if err != nil || empty["phase"] != "staged" {
		t.Fatal(empty, err)
	}
	in.Size = fileReceiveLimit
	in.Name = "one.m4b"
	if _, err = s.initFileReceive(account, in); err != nil {
		t.Fatal(err)
	}
	in.Name = "two.m4b"
	if _, err = s.initFileReceive(account, in); err == nil {
		t.Fatal("reservation budget ignored")
	}
	t.Log("3 GiB accepted without allocating payload; total reservations bounded; mismatched resume denied; empty file staged")
}

func TestFileReceiveRouteAuthAndCSRF(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	s.authSessions["fixture"] = authSession{Username: "fixture", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: "csrf"}
	for _, method := range []string{"GET", "PUT"} {
		r := httptest.NewRequest(method, "/api/files/upload/chunks", nil)
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("%s unauthenticated=%d", method, w.Code)
		}
	}
	r := httptest.NewRequest("PUT", "/api/files/upload/chunks", strings.NewReader("chunk"))
	r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fixture"})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("chunk write accepted without CSRF", w.Code)
	}
	r = httptest.NewRequest("PUT", "/api/files/upload/chunks", strings.NewReader("chunk"))
	r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fixture"})
	r.Header.Set(authCSRFHeaderName, "csrf")
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "上传记录不属于当前账号") {
		t.Fatal("authenticated request missed chunk handler", w.Code, w.Body.String())
	}
}

// Opt-in browser fixture: isolated temporary configuration, loopback only.
func TestFileReceiveBrowserFixture(t *testing.T) {
	if os.Getenv("FLOWPAN_RECEIVE_BROWSER_FIXTURE") != "1" {
		t.Skip("browser fixture not requested")
	}
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	f, _ := s.flowpanService()
	scope := f.FileBrowserScope()
	root, _ := filepath.Abs("../..")
	var fail atomic.Bool
	var mu sync.Mutex
	var offsets []string
	stop := make(chan struct{})
	var once sync.Once
	files := http.FileServer(http.Dir(root))
	assets := http.StripPrefix("/assets/", http.FileServer(http.Dir(filepath.Join(root, "web/assets"))))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fixture":
			mu.Lock()
			defer mu.Unlock()
			writeAPIOK(w, map[string]any{"scope": scope, "offsets": offsets})
		case "/fixture/control":
			fail.Store(r.URL.Query().Get("fail") == "1")
			writeAPIOK(w, nil)
		case "/fixture/stop":
			once.Do(func() { close(stop) })
			writeAPIOK(w, nil)
		case "/api/files/upload/chunks":
			if r.Method == "PUT" {
				mu.Lock()
				offsets = append(offsets, r.URL.Query().Get("offset"))
				mu.Unlock()
				if fail.Load() && r.URL.Query().Get("offset") != "0" {
					writeError(w, 503, os.ErrDeadlineExceeded)
					return
				}
			}
			s.handleFilesUploadChunks(w, r)
		case "/api/files/upload":
			// Keep the cloud handoff local to this fixture; no cloud credentials.
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["action"] == "commit" {
				p, _ := s.fileUploadPath(body["id"].(string))
				rec, e := readFileUpload(p)
				if e != nil || rec.Receive.Offset != rec.Size {
					writeAPIBadRequest(w, "文件尚未接收完整")
					return
				}
				rec.Phase = "queued"
				saveFileUpload(p, rec)
				writeAPIOK(w, map[string]any{"phase": "queued"})
				return
			}
			b, _ := json.Marshal(body)
			r.Body = http.NoBody
			r.Body = io.NopCloser(bytes.NewReader(b))
			s.handleFilesUpload(w, r)
		case "/api/files/transfers":
			rows := []map[string]any{}
			for _, rec := range s.fileTransfers(map[string]string{"main": scope}) {
				rows = append(rows, transferPublic(rec))
			}
			writeAPIOK(w, rows)
		default:
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				assets.ServeHTTP(w, r)
			} else {
				files.ServeHTTP(w, r)
			}
		}
	})
	listener, err := net.Listen("tcp", "127.0.0.1:18117")
	if err != nil {
		t.Fatal(err)
	}
	httpServer := &http.Server{Handler: h}
	go httpServer.Serve(listener)
	defer httpServer.Close()
	t.Log("BROWSER_FIXTURE_READY=http://127.0.0.1:18117")
	select {
	case <-stop:
	case <-time.After(5 * time.Minute):
		t.Log("browser fixture lifetime ended")
	}
}
