package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flowpan/app/audiobook"
)

const (
	audiobookCoverMaxBytes     = 10 << 20
	audiobookCoverMaxPixels    = 40_000_000
	audiobookManagementJSONMax = 1 << 20
	audiobookManagementTimeout = 10 * time.Second
	audiobookMaximumRedirects  = 5
	audiobookMultipartOverhead = 1 << 20
)

type audiobookRescanScheduler func(*audiobook.Store, audiobook.Book) bool
type audiobookChapterUpdateRequest struct {
	Items []audiobook.ChapterUpdate `json:"items"`
}

type audiobookChapterDTO struct {
	TrackID     string `json:"track_id"`
	Title       string `json:"title"`
	TrackNumber int    `json:"track_number"`
	StartMS     int64  `json:"start_ms"`
	DurationMS  int64  `json:"duration_ms"`
	Order       int    `json:"order"`
}

type audiobookFileDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	RelPath    string `json:"rel_path"`
	FullPath   string `json:"full_path,omitempty"`
	Size       int64  `json:"size"`
	Codec      string `json:"codec"`
	DurationMS int64  `json:"duration_ms"`
}

func allowAudiobookMethods(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, method := range methods {
		if r.Method == method {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeAPIMethodNotAllowed(w, methods...)
	return false
}

func (a *audiobookLibraryAPI) handleFlowpanBookRoute(w http.ResponseWriter, r *http.Request, store *audiobook.Store, tail string) {
	parts := strings.Split(strings.Trim(tail, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, nil)
		return
	}
	id, err := url.PathUnescape(parts[0])
	if err != nil || strings.TrimSpace(id) == "" {
		writeAPIBadRequest(w, "有声书 ID 无效")
		return
	}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			a.handleFlowpanBook(w, r, store, id)
		case http.MethodPatch:
			a.handleAudiobookMetadataPatch(w, r, store, id)
		default:
			allowAudiobookMethods(w, r, http.MethodGet, http.MethodPatch)
		}
		return
	}
	if len(parts) != 2 {
		writeError(w, http.StatusNotFound, nil)
		return
	}

	switch parts[1] {
	case "chapters":
		switch r.Method {
		case http.MethodGet:
			a.handleAudiobookChapters(w, r, store, id)
		case http.MethodPatch:
			a.handleAudiobookChapterPatch(w, r, store, id)
		default:
			allowAudiobookMethods(w, r, http.MethodGet, http.MethodPatch)
		}
	case "files":
		if allowAudiobookMethods(w, r, http.MethodGet) {
			a.handleAudiobookFiles(w, r, store, id)
		}
	case "cover":
		if allowAudiobookMethods(w, r, http.MethodPost) {
			a.handleAudiobookCoverUpload(w, r, store, id)
		}
	case "rescan":
		if allowAudiobookMethods(w, r, http.MethodPost) {
			a.handleAudiobookRescan(w, r, store, id)
		}
	default:
		writeError(w, http.StatusNotFound, nil)
	}
}

func (a *audiobookLibraryAPI) handleAudiobookMetadataPatch(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	raw, ok := readAudiobookJSONMap(w, r)
	if !ok {
		return
	}
	patch, err := audiobookMetadataPatch(raw)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	book, found, err := updateAudiobookBookMetadata(r.Context(), store, id, patch)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, nil)
		return
	}
	writeAPIOK(w, flowpanAudiobookBookDTO(book), "有声书详情已更新")
}

func (a *audiobookLibraryAPI) handleAudiobookChapters(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	book, ok := audiobookBookForManagement(w, r, store, id)
	if !ok {
		return
	}
	offset := audiobookOffset(r)
	limit := requestLimit(r)
	page, err := store.ListTracks(r.Context(), id, audiobook.TrackListOptions{Offset: offset, Limit: limit})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	items := make([]audiobookChapterDTO, 0, len(page.Items))
	var startMS int64
	if len(page.Items) > 0 {
		if trackOffset, found, offsetErr := store.TrackOffset(r.Context(), id, page.Items[0].ID); offsetErr != nil {
			writeError(w, http.StatusInternalServerError, offsetErr)
			return
		} else if found {
			startMS = trackOffset.OffsetMS
		}
	}
	for index, track := range page.Items {
		duration := max(track.DurationMS, 0)
		items = append(items, audiobookChapterDTO{
			TrackID: track.ID, Title: track.Title, TrackNumber: track.TrackNumber,
			StartMS: startMS, DurationMS: duration, Order: offset + index + 1,
		})
		startMS += duration
	}
	total := max(book.TrackCount, offset+len(items))
	writeAPIOK(w, map[string]any{
		"items": items, "offset": offset, "limit": limit, "total": total,
	})
}

func (a *audiobookLibraryAPI) handleAudiobookChapterPatch(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	if _, ok := audiobookBookForManagement(w, r, store, id); !ok {
		return
	}
	var input audiobookChapterUpdateRequest
	if !decodeAudiobookJSON(w, r, &input) {
		return
	}
	if len(input.Items) == 0 {
		writeAPIBadRequest(w, "章节更新不能为空")
		return
	}
	seen := make(map[string]struct{}, len(input.Items))
	for _, item := range input.Items {
		trackID := strings.TrimSpace(item.TrackID)
		if trackID == "" {
			writeAPIBadRequest(w, "track_id 不能为空")
			return
		}
		if _, exists := seen[trackID]; exists {
			writeAPIBadRequest(w, "track_id 不能重复")
			return
		}
		seen[trackID] = struct{}{}
	}
	if err := updateAudiobookBookChapters(r.Context(), store, id, input.Items); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"updated": len(input.Items)}, "章节已更新")
}

func (a *audiobookLibraryAPI) handleAudiobookFiles(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	book, ok := audiobookBookForManagement(w, r, store, id)
	if !ok {
		return
	}
	offset := audiobookOffset(r)
	limit := requestLimit(r)
	page, err := store.ListTracks(r.Context(), id, audiobook.TrackListOptions{Offset: offset, Limit: limit})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	showFullPath := a.authenticated != nil && a.authenticated(r)
	items := make([]audiobookFileDTO, 0, len(page.Items))
	for _, track := range page.Items {
		item := audiobookFileDTO{
			ID: track.ID, Name: track.Filename, RelPath: track.RelPath,
			Size: audiobookTrackSize(track), Codec: track.Codec, DurationMS: track.DurationMS,
		}
		if showFullPath {
			item.FullPath = track.Path
		}
		items = append(items, item)
	}
	total := max(book.TrackCount, offset+len(items))
	writeAPIOK(w, map[string]any{
		"items": items, "offset": offset, "limit": limit, "total": total,
	})
}

func (a *audiobookLibraryAPI) handleAudiobookCoverUpload(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	book, ok := audiobookBookForManagement(w, r, store, id)
	if !ok {
		return
	}
	data, err := a.readAudiobookCover(w, r)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	cover, err := normalizeAudiobookCover(data)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	coverPath, err := writeAudiobookCoverAtomic(book, cover)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	patch, err := audiobookCoverMetadataPatch(coverPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	updated, found, err := updateAudiobookBookMetadata(r.Context(), store, id, patch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, nil)
		return
	}
	writeAPIOK(w, flowpanAudiobookBookDTO(updated), "封面已更新")
}

func writeAudiobookCoverAtomic(book audiobook.Book, data []byte) (string, error) {
	rootPath := filepath.Clean(strings.TrimSpace(book.RootPath))
	bookPath := filepath.Clean(strings.TrimSpace(book.Path))
	relativeBook, err := filepath.Rel(rootPath, bookPath)
	if !filepath.IsAbs(rootPath) || !filepath.IsAbs(bookPath) || err != nil || relativeBook == ".." || strings.HasPrefix(relativeBook, ".."+string(filepath.Separator)) {
		return "", errors.New("有声书封面路径不安全")
	}
	libraryRoot, err := os.OpenRoot(rootPath)
	if err != nil {
		return "", fmt.Errorf("打开有声书根目录失败: %w", err)
	}
	defer func() { _ = libraryRoot.Close() }()
	bookRoot, err := libraryRoot.OpenRoot(relativeBook)
	if err != nil {
		return "", fmt.Errorf("打开有声书目录失败: %w", err)
	}
	defer func() { _ = bookRoot.Close() }()

	if err := validateAudiobookCoverDestination(bookRoot); err != nil {
		return "", err
	}
	temporaryName := ".cover-" + rand.Text() + ".tmp"
	temporary, err := bookRoot.OpenFile(temporaryName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("创建封面临时文件失败: %w", err)
	}
	removeTemporary := true
	defer func() {
		_ = temporary.Close()
		if removeTemporary {
			_ = bookRoot.Remove(temporaryName)
		}
	}()
	if err := temporary.Chmod(0o644); err != nil {
		return "", fmt.Errorf("设置封面临时文件权限失败: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		return "", fmt.Errorf("写入封面临时文件失败: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return "", fmt.Errorf("同步封面临时文件失败: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return "", fmt.Errorf("关闭封面临时文件失败: %w", err)
	}
	if err := validateAudiobookCoverDestination(bookRoot); err != nil {
		return "", err
	}
	if err := bookRoot.Rename(temporaryName, "cover.jpg"); err != nil {
		return "", fmt.Errorf("替换有声书封面失败: %w", err)
	}
	removeTemporary = false
	return filepath.Join(bookPath, "cover.jpg"), nil
}

func validateAudiobookCoverDestination(root *os.Root) error {
	info, err := root.Lstat("cover.jpg")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("检查有声书封面失败: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("cover.jpg 不能是符号链接")
	}
	if !info.Mode().IsRegular() {
		return errors.New("cover.jpg 必须是普通文件")
	}
	return nil
}

func (a *audiobookLibraryAPI) handleAudiobookRescan(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	book, ok := audiobookBookForManagement(w, r, store, id)
	if !ok {
		return
	}
	if a.rescan == nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("扫描运行时不可用"))
		return
	}
	if !a.rescan(store, book) {
		writeAPIBadRequest(w, "有声书扫描正在运行")
		return
	}
	writeAPIOK(w, map[string]any{
		"scheduled": true, "scope": "root", "root_path": book.RootPath, "book_id": book.ID,
	}, "当前扫描器仅支持根扫描，已调度根目录扫描")
}

func audiobookBookForManagement(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) (audiobook.Book, bool) {
	book, found, err := store.GetBook(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return audiobook.Book{}, false
	}
	if !found {
		writeError(w, http.StatusNotFound, nil)
		return audiobook.Book{}, false
	}
	return book, true
}

func audiobookOffset(r *http.Request) int {
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		return 0
	}
	return offset
}

func readAudiobookJSONMap(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	var raw map[string]json.RawMessage
	if !decodeAudiobookJSON(w, r, &raw) {
		return nil, false
	}
	if len(raw) == 0 {
		writeAPIBadRequest(w, "请求体不能为空")
		return nil, false
	}
	return raw, true
}

func decodeAudiobookJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, audiobookManagementJSONMax)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(out); err != nil {
		writeAPIBadRequest(w, "请求体格式错误")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeAPIBadRequest(w, "请求体只能包含一个 JSON 对象")
		return false
	}
	return true
}

func audiobookMetadataPatch(raw map[string]json.RawMessage) (audiobook.BookMetadataPatch, error) {
	for key := range raw {
		lower := strings.ToLower(strings.TrimSpace(key))
		if strings.Contains(lower, "path") || lower == "root" || lower == "directory" || lower == "file" || lower == "files" {
			return audiobook.BookMetadataPatch{}, fmt.Errorf("不允许提交路径字段 %q", key)
		}
	}
	allowed := map[string]bool{
		"title": true, "subtitle": true, "author": true, "narrator": true,
		"series": true, "series_index": true, "publisher": true, "published_year": true,
		"language": true, "isbn": true, "asin": true, "genres": true,
		"tags": true, "explicit": true, "abridged": true, "description": true, "year": true,
	}
	if len(raw) == 0 {
		return audiobook.BookMetadataPatch{}, fmt.Errorf("没有可更新的候选字段")
	}
	for key, value := range raw {
		if !allowed[key] {
			return audiobook.BookMetadataPatch{}, fmt.Errorf("不支持字段 %q", key)
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return audiobook.BookMetadataPatch{}, fmt.Errorf("字段 %q 不能为 null", key)
		}
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return audiobook.BookMetadataPatch{}, err
	}
	var patch audiobook.BookMetadataPatch
	if err := json.Unmarshal(data, &patch); err != nil {
		return audiobook.BookMetadataPatch{}, fmt.Errorf("元数据格式错误: %w", err)
	}
	return patch, nil
}

func audiobookCoverMetadataPatch(path string) (audiobook.BookMetadataPatch, error) {
	data, err := json.Marshal(map[string]string{"cover_path": path})
	if err != nil {
		return audiobook.BookMetadataPatch{}, err
	}
	var patch audiobook.BookMetadataPatch
	if err := json.Unmarshal(data, &patch); err != nil {
		return audiobook.BookMetadataPatch{}, err
	}
	return patch, nil
}

func updateAudiobookBookMetadata(ctx context.Context, store *audiobook.Store, id string, patch audiobook.BookMetadataPatch) (audiobook.Book, bool, error) {
	return store.UpdateBookMetadata(ctx, id, patch)
}

func updateAudiobookBookChapters(ctx context.Context, store *audiobook.Store, id string, items []audiobook.ChapterUpdate) error {
	return store.UpdateBookChapters(ctx, id, items)
}

func (a *audiobookLibraryAPI) readAudiobookCover(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, audiobookCoverMaxBytes+audiobookMultipartOverhead)
		if err := r.ParseMultipartForm(audiobookCoverMaxBytes); err != nil {
			return nil, fmt.Errorf("multipart 封面无效: %w", err)
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, fmt.Errorf("缺少 file 文件")
		}
		defer func() { _ = file.Close() }()
		return readAudiobookCoverBytes(file)
	}

	var input struct {
		URL string `json:"url"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, audiobookManagementJSONMax)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&input); err != nil {
		return nil, errors.New("封面 URL 请求体无效")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("封面 URL 请求体只能包含一个 JSON 对象")
	}
	if strings.TrimSpace(input.URL) == "" {
		return nil, errors.New("url 不能为空")
	}
	client := a.httpClient
	if client == nil {
		client = newAudiobookManagementHTTPClient(nil)
	}
	return fetchAudiobookCover(r.Context(), client, input.URL)
}

func readAudiobookCoverBytes(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, audiobookCoverMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("图片不能为空")
	}
	if len(data) > audiobookCoverMaxBytes {
		return nil, errors.New("图片不能超过 10MB")
	}
	return data, nil
}

func fetchAudiobookCover(parent context.Context, client *http.Client, rawURL string) ([]byte, error) {
	if err := validateAudiobookRemoteURL(rawURL); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, audiobookManagementTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(rawURL), nil)
	if err != nil {
		return nil, fmt.Errorf("封面 URL 无效: %w", err)
	}
	req.Header.Set("User-Agent", "Flowpan-Audiobook/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载封面失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载封面失败: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > audiobookCoverMaxBytes {
		return nil, errors.New("图片不能超过 10MB")
	}
	return readAudiobookCoverBytes(resp.Body)
}

func normalizeAudiobookCover(data []byte) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return nil, errors.New("文件不是真实图片")
	}
	if int64(config.Width)*int64(config.Height) > audiobookCoverMaxPixels {
		return nil, errors.New("图片尺寸过大")
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("文件不是真实图片")
	}
	bounds := source.Bounds()
	canvas := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(canvas, canvas.Bounds(), source, bounds.Min, draw.Over)
	var output bytes.Buffer
	if err := jpeg.Encode(&output, canvas, &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	if output.Len() > audiobookCoverMaxBytes {
		return nil, errors.New("转换后的图片不能超过 10MB")
	}
	return output.Bytes(), nil
}

func newAudiobookManagementHTTPClient(roundTripper http.RoundTripper) *http.Client {
	if roundTripper == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		transport.DialContext = dialAudiobookPublicAddress
		roundTripper = transport
	}
	return &http.Client{
		Transport: roundTripper,
		Timeout:   audiobookManagementTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= audiobookMaximumRedirects {
				return errors.New("封面重定向次数过多")
			}
			return validateAudiobookRemoteURL(req.URL.String())
		},
	}
}

func validateAudiobookRemoteURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !u.IsAbs() || u.Hostname() == "" {
		return errors.New("封面 URL 无效")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("封面 URL 仅支持 http/https")
	}
	if u.User != nil {
		return errors.New("封面 URL 不允许包含用户信息")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errors.New("封面 URL 不允许访问 localhost")
	}
	if ip := net.ParseIP(host); ip != nil && !isAudiobookPublicIP(ip) {
		return errors.New("封面 URL 不允许访问本地或私有地址")
	}
	return nil
}

func dialAudiobookPublicAddress(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var addresses []net.IP
	if ip := net.ParseIP(host); ip != nil {
		addresses = []net.IP{ip}
	} else {
		addresses, err = net.DefaultResolver.LookupIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("封面 URL 域名没有可用地址")
	}
	for _, ip := range addresses {
		if !isAudiobookPublicIP(ip) {
			return nil, errors.New("封面 URL 解析到本地或私有地址")
		}
	}
	dialer := net.Dialer{Timeout: audiobookManagementTimeout}
	var dialErrors []error
	for _, ip := range addresses {
		connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return connection, nil
		}
		dialErrors = append(dialErrors, err)
	}
	return nil, errors.Join(dialErrors...)
}

func isAudiobookPublicIP(ip net.IP) bool {
	if ipv4 := ip.To4(); ipv4 != nil {
		ip = ipv4
		if ip[0] == 100 && ip[1]&0xc0 == 0x40 {
			return false
		}
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() &&
		!ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified()
}
