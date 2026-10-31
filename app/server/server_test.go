package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestContentDisposition(t *testing.T) {
	if got := contentDisposition("movie.mkv"); got != `attachment; filename="movie.mkv"` {
		t.Fatalf("ASCII 文件名响应头错误：%s", got)
	}
	if got := contentDisposition("南部档案.mp4"); got != "attachment; filename*=UTF-8''%E5%8D%97%E9%83%A8%E6%A1%A3%E6%A1%88.mp4" {
		t.Fatalf("中文文件名响应头错误：%s", got)
	}
}

func TestWriteJSONDisablesCaching(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]any{"ok": true})

	if got := rec.Header().Get("Cache-Control"); got != "no-store, no-cache, must-revalidate, max-age=0" {
		t.Fatalf("unexpected cache-control: %q", got)
	}
	if got := rec.Header().Get("Pragma"); got != "no-cache" {
		t.Fatalf("unexpected pragma: %q", got)
	}
	if got := rec.Header().Get("Expires"); got != "0" {
		t.Fatalf("unexpected expires: %q", got)
	}
}

func TestGzipJSONResponsesOnlyCompressesJSON(t *testing.T) {
	handler := gzipJSONResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	request := httptest.NewRequest(http.MethodGet, "/api/strm/status", nil)
	request.Header.Set("Accept-Encoding", "gzip, deflate")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("content-encoding=%q", recorder.Header().Get("Content-Encoding"))
	}
	reader, err := gzip.NewReader(recorder.Body)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]bool
	if err := json.Unmarshal(payload, &response); err != nil || !response["ok"] {
		t.Fatalf("payload=%s err=%v", payload, err)
	}
}

func TestListLocalDirsFallsBackForInvalidPath(t *testing.T) {
	data, err := listLocalDirs(`D:\??\115\Flowpan\media`, false)
	if err != nil {
		t.Fatal(err)
	}
	expectedCurrent := ""
	if runtime.GOOS != "windows" {
		expectedCurrent = "/"
	}
	if data.Current != expectedCurrent || data.Parent != "" {
		t.Fatalf("无效路径应回退到根目录列表：%+v", data)
	}
	if len(data.Items) == 0 {
		t.Fatal("回退后应至少返回一个本地根目录")
	}
}

func TestListLocalDirsIncludesFilesAndMetadata(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "movie.mkv"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := listLocalDirs(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items=%d want 2: %+v", len(data.Items), data.Items)
	}
	if !data.Items[0].IsDir || data.Items[0].Type != "dir" {
		t.Fatalf("folder should be listed first: %+v", data.Items)
	}
	file := data.Items[1]
	if file.IsDir || file.Type != "file" || file.Size != 3 || file.SizeText == "" || file.ModifiedAt == "" {
		t.Fatalf("file metadata incomplete: %+v", file)
	}
}

func TestLocalPickerCreateAndRename(t *testing.T) {
	root := t.TempDir()
	created, err := createLocalPickerFolder(root, "新目录")
	if err != nil {
		t.Fatal(err)
	}
	if !created.IsDir || created.Name != "新目录" {
		t.Fatalf("created item=%+v", created)
	}
	renamed, err := renameLocalPickerItem(created.Path, "新目录2")
	if err != nil {
		t.Fatal(err)
	}
	if !renamed.IsDir || renamed.Name != "新目录2" {
		t.Fatalf("renamed item=%+v", renamed)
	}
}

func TestCountDashboardFiles(t *testing.T) {
	root := t.TempDir()
	files := []string{
		filepath.Join(root, "movie.strm"),
		filepath.Join(root, "show", "episode.strm"),
		filepath.Join(root, "show", "episode.srt"),
		filepath.Join(root, "show", "episode.ass"),
		filepath.Join(root, "poster.jpg"),
	}
	for _, filename := range files {
		if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stats := countDashboardFiles(root)
	if stats.Files != 2 {
		t.Fatalf("expected 2 strm files, got %d", stats.Files)
	}
	if stats.Subtitles != 2 {
		t.Fatalf("expected 2 subtitle files, got %d", stats.Subtitles)
	}
}

func TestFormatDashboardInteractionStatus(t *testing.T) {
	text := formatDashboardInteractionStatus(dashboardData{
		Strm: dashboardStrmStats{Path: "/media", Files: 12, Subtitles: 7},
		System: dashboardSystemStats{
			CPU:     dashboardCPUStats{Percent: 3.2},
			Memory:  dashboardStorageStat(512, 1024),
			Storage: dashboardStorageStat(2048, 4096),
			Network: dashboardNetworkStats{ReceiveSpeed: "1.00MB/s", TransmitSpeed: "2.00KB/s"},
		},
		APICalls: dashboardAPICallStats{
			Total:     9,
			ByAccount: map[string]uint64{"main": 6, "sub115": 3},
		},
	})
	for _, want := range []string{"Flowpan 状态", "STRM 文件：12", "字幕文件：7", "账号 API 调用：9", "115大号=6", "CPU：3.2%", "内存：50.0%", "储存：50.0%", "网络实时速度：↓ 1.00MB/s / ↑ 2.00KB/s"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status text missing %q: %s", want, text)
		}
	}
}

func TestDashboardRefreshesStrmOnlyWhenRequested(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard", nil)
	if dashboardRefreshesStrm(req) {
		t.Fatal("dashboard should not force-refresh strm by default")
	}
	req = httptest.NewRequest(http.MethodGet, "/api/dashboard?refresh_strm=1", nil)
	if !dashboardRefreshesStrm(req) {
		t.Fatal("refresh_strm=1 should force-refresh strm")
	}
}

func TestCachedDashboardStrmReturnsCachedValueWithoutWalk(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "actual.strm"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &server{
		dashboardStrmPath: root,
		dashboardStrmCache: dashboardStrmStats{
			Path:  root,
			Files: 7,
		},
		dashboardStrmCachedAt: time.Now().Add(-time.Hour),
	}
	got := s.cachedDashboardStrm(root, false)
	if got.Files != 7 {
		t.Fatalf("expected cached strm count, got %+v", got)
	}
	refreshed := s.cachedDashboardStrm(root, true)
	if refreshed.Files != 1 {
		t.Fatalf("expected forced strm refresh, got %+v", refreshed)
	}
}

func TestSyncEmbyProxyReloadsRuntimeWithoutRestart(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmRequestInterval: 1.5,
		EmbyEnabled:         true,
		EmbyTargetURL:       "http://127.0.0.1:9",
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		EmbyPort:            freeTCPPort(t),
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.syncEmbyProxy(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		s.embyProxyMu.Lock()
		s.stopEmbyProxyLocked()
		s.embyProxyMu.Unlock()
	}()
	firstServer := s.embyProxy
	firstHandler := s.embyProxyHandler
	if firstServer == nil || firstHandler == nil {
		t.Fatal("expected emby proxy to start")
	}

	cfg.EmbyPlaybackMode = core.EmbyModeProxy
	cfg.EmbyBypassLavfProbe = true
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.syncEmbyProxy(); err != nil {
		t.Fatal(err)
	}
	if s.embyProxy != firstServer || s.embyProxyHandler != firstHandler {
		t.Fatal("runtime-only config change should reload without restarting proxy")
	}
}

func TestSyncEmbyProxyRestartsWhenPortChanges(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmRequestInterval: 1.5,
		EmbyEnabled:         true,
		EmbyTargetURL:       "http://127.0.0.1:9",
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		EmbyPort:            freeTCPPort(t),
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.syncEmbyProxy(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		s.embyProxyMu.Lock()
		s.stopEmbyProxyLocked()
		s.embyProxyMu.Unlock()
	}()
	firstServer := s.embyProxy

	cfg.EmbyPort = freeTCPPort(t)
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.syncEmbyProxy(); err != nil {
		t.Fatal(err)
	}
	if s.embyProxy == nil || s.embyProxy == firstServer {
		t.Fatal("port change should restart emby proxy")
	}
}

func TestDirectProbeHeadBypassesRedirectResolve(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		EmbyEnabled:         true,
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		StrmRequestInterval: 1.5,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodHead, "/d/abc123def456ghi78.mkv", nil)
	rec := httptest.NewRecorder()
	s.handleDirectStrmRedirect(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected direct probe bypass, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("expected range-capable probe response, got %q", rec.Header().Get("Accept-Ranges"))
	}
}

func TestLavfRangeProbeBypassRequiresToggle(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/d/abc123def456ghi78.mkv", nil)
	req.Header.Set("User-Agent", "Lavf/59.27.100")
	req.Header.Set("Range", "bytes=0-")

	if isDirectProbeRequest(req, false) {
		t.Fatal("Lavf range probe should not bypass while toggle is disabled")
	}
	if !isDirectProbeRequest(req, true) {
		t.Fatal("Lavf range probe should bypass while toggle is enabled")
	}

	rec := httptest.NewRecorder()
	writeDirectProbeResponse(rec, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected partial content probe response, got %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Range"); got != "bytes 0-0/1" {
		t.Fatalf("unexpected content range: %s", got)
	}
}

func TestOriginalDiscProbeDoesNotBypassResolve(t *testing.T) {
	head := httptest.NewRequest(http.MethodHead, "/d/abc123def456ghi78.iso", nil)
	if isDirectProbeRequest(head, true) {
		t.Fatal("ISO HEAD probe must resolve real direct URL instead of returning fake size")
	}

	get := httptest.NewRequest(http.MethodGet, "/d/abc123def456ghi78.iso", nil)
	get.Header.Set("User-Agent", "Lavf/59.27.100")
	get.Header.Set("Range", "bytes=0-")
	if isDirectProbeRequest(get, true) {
		t.Fatal("ISO Lavf range probe must resolve real direct URL instead of returning fake bytes")
	}
}

func TestDirectLavfRangeProbeBypassesRedirectResolveWhenEnabled(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		EmbyEnabled:         true,
		EmbyBypassLavfProbe: true,
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		StrmRequestInterval: 1.5,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/d/abc123def456ghi78.mkv", nil)
	req.Header.Set("User-Agent", "Lavf/59.27.100")
	req.Header.Set("Range", "bytes=0-")
	rec := httptest.NewRecorder()
	s.handleDirectStrmRedirect(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected Lavf probe bypass, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDirectRedirectResolveContextIgnoresParentCancel(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := directRedirectResolveContext(parent, false)
	defer cancel()

	cancelParent()
	select {
	case <-ctx.Done():
		t.Fatalf("direct redirect resolve context should not be canceled by request cancel: %v", ctx.Err())
	default:
	}
}
