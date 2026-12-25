package pluginstorage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/pluginapi"
	"flowpan/app/storage"
)

type files struct {
	driver    *driver
	account   account
	source    storage.Source
	authorize func(context.Context) error
	task      storage.TaskOptions
}

type undeclaredTransferAddress struct {
	stage string
	host  string
}

func (e undeclaredTransferAddress) Error() string {
	return "网盘传输地址未声明"
}

func (e undeclaredTransferAddress) TransferAddressDiagnostic() string {
	if e.host == "" || len(e.host) > 255 || strings.ContainsAny(e.host, "/\\?#@%=&\t\r\n") {
		return ""
	}
	return strings.TrimSpace(e.stage + " " + e.host)
}

var directTransferTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return t
}()

func (f *files) current(ctx context.Context) error {
	if f.authorize != nil {
		return f.authorize(ctx)
	}
	return f.driver.current(ctx, f.account)
}
func (f *files) call(ctx context.Context, op string, p pluginapi.StorageParams, out any) error {
	if !f.driver.definition.Has(op) && !(strings.HasPrefix(op, "share.") && f.driver.definition.Has("share")) && !(strings.HasPrefix(op, "offline.") && f.driver.definition.Has("offline")) {
		return storage.ErrUnsupported
	}
	if err := f.current(ctx); err != nil {
		return err
	}
	if f.task.Scope != "" {
		ctx = storage.WithTaskOptions(ctx, f.source.ID, f.task.Scope, f.task.Values)
	}
	if err := f.driver.invoke(ctx, f.account, op, p, nil, out); err != nil {
		return err
	}
	return f.current(ctx)
}
func (f *files) entry(v pluginapi.StorageEntry) storage.Entry {
	e := storage.Entry{Ref: storage.Ref{SourceID: f.source.ID, ObjectID: v.ID}, ParentID: v.ParentID, Name: v.Name, Path: v.Path, IsDir: v.IsDir, Size: v.Size, Modified: v.Modified, Version: v.Version}
	for _, h := range v.Hashes {
		e.Hashes = append(e.Hashes, storage.Hash{Algorithm: h.Algorithm, Value: h.Value})
	}
	return e
}
func (f *files) List(ctx context.Context, r storage.Ref, o storage.ListOptions) (storage.Page, error) {
	return f.list(ctx, r, o, false)
}

func (f *files) IndexListConcurrency() int {
	return min(max(1, f.driver.definition.IndexListConcurrency), pluginapi.MaxStorageIndexListConcurrency)
}

func (f *files) ListForIndex(ctx context.Context, r storage.Ref, o storage.ListOptions) (storage.Page, error) {
	if f.IndexListConcurrency() <= 1 {
		return f.List(ctx, r, o)
	}
	page, err := f.list(ctx, r, o, true)
	var failure *pluginapi.StorageError
	if errors.As(err, &failure) && failure.Code == pluginapi.StorageErrorCodeTokenExpired {
		return f.List(ctx, r, o)
	}
	return page, err
}

func (f *files) list(ctx context.Context, r storage.Ref, o storage.ListOptions, indexReadOnly bool) (storage.Page, error) {
	var p pluginapi.StoragePage
	err := f.call(ctx, "list", pluginapi.StorageParams{ParentID: r.ObjectID, Cursor: o.Cursor, Offset: o.Offset, Limit: o.Limit,
		Order: o.Order, Asc: o.Asc, Keyword: o.Keyword, IndexListReadOnly: indexReadOnly}, &p)
	out := storage.Page{Items: []storage.Entry{}, NextCursor: p.NextCursor, HasMore: p.HasMore, Total: p.Total, Offset: p.Offset, Limit: p.Limit}
	for _, e := range p.Items {
		out.Items = append(out.Items, f.entry(e))
	}
	return out, err
}
func (f *files) Stat(ctx context.Context, r storage.Ref) (storage.Entry, error) {
	var e pluginapi.StorageEntry
	if err := f.call(ctx, "stat", pluginapi.StorageParams{ID: r.ObjectID}, &e); err != nil {
		return storage.Entry{}, err
	}
	entry := f.entry(e)
	if stats := e.DirectoryStats; entry.IsDir && stats != nil {
		entry.DirectoryStats = &storage.DirectoryStats{FileCount: stats.FileCount, DirectoryCount: stats.DirectoryCount}
	}
	return entry, nil
}
func (f *files) link(ctx context.Context, op string, r storage.Ref, o storage.ReadOptions) (storage.Link, error) {
	var v pluginapi.StorageLink
	if err := f.call(ctx, op, pluginapi.StorageParams{ID: r.ObjectID, ReadOffset: o.Offset, ReadLength: o.Length, UserAgent: o.UserAgent}, &v); err != nil {
		return storage.Link{}, err
	}
	if err := f.allowedURLAt(v.URL, "取链"); err != nil {
		return storage.Link{}, err
	}
	if !v.ExpiresAt.IsZero() && !v.ExpiresAt.After(time.Now()) {
		return storage.Link{}, fmt.Errorf("网盘播放地址已过期")
	}
	h := http.Header{}
	for k, value := range v.Headers {
		h.Set(k, value)
	}
	return storage.Link{URL: v.URL, Headers: h, ExpiresAt: v.ExpiresAt}, nil
}
func (f *files) Link(ctx context.Context, r storage.Ref, o storage.ReadOptions) (storage.Link, error) {
	return f.link(ctx, "link", r, o)
}
func (f *files) Open(ctx context.Context, r storage.Ref, o storage.ReadOptions) (storage.ReadResult, error) {
	link, err := f.link(ctx, "read", r, o)
	if err != nil {
		return storage.ReadResult{}, err
	}
	client, err := f.client(false)
	if err != nil {
		return storage.ReadResult{}, err
	}
	return storage.OpenHTTPLink(ctx, client, link, o)
}
func (f *files) allowedURL(raw string) error {
	return f.allowedURLAt(raw, "传输")
}

func (f *files) allowedURLAt(raw, stage string) error {
	u, err := url.Parse(raw)
	if err == nil && f.driver.definition.AllowsEndpointURL(f.account.Settings, u) {
		return nil
	}
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("网盘传输地址无效")
	}
	for _, host := range f.driver.fullDefinition().HTTPHosts {
		if strings.EqualFold(host, u.Host) {
			return nil
		}
		// Wildcards apply only to transfer URLs, never metadata http.fetch.
		// Match a full DNS suffix, not an arbitrary substring or custom port.
		if strings.HasPrefix(host, "*.") && u.Port() == "" {
			suffix := strings.ToLower(strings.TrimPrefix(host, "*"))
			if len(suffix) > 3 && !strings.ContainsAny(suffix, "/\\:?#@* \t\r\n") && strings.HasSuffix(strings.ToLower(u.Hostname()), suffix) {
				return nil
			}
		}
	}
	return undeclaredTransferAddress{stage: stage, host: u.Host}
}
func (d *driver) networkClient() (*http.Client, error) {
	if d.host.Client != nil {
		c := *d.host.Client
		return &c, nil
	}
	if d.host.ClientFor != nil {
		client, err := d.host.ClientFor(*d.fullDefinition())
		if err != nil {
			return nil, err
		}
		c := *client
		return &c, nil
	}
	if _, err := d.fullDefinition().ProxyURL(""); err != nil {
		return nil, err
	}
	return &http.Client{Transport: directTransferTransport, Timeout: 20 * time.Second}, nil
}

func (f *files) client(write bool) (*http.Client, error) {
	c, err := f.driver.networkClient()
	if err != nil {
		return nil, err
	}
	// Metadata timeouts must not terminate long-running file transfers.
	c.Timeout = 0
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if write {
			return http.ErrUseLastResponse
		}
		if len(via) >= 4 {
			return fmt.Errorf("网盘重定向次数过多")
		}
		if err := f.allowedURLAt(req.URL.String(), "重定向"); err != nil {
			return err
		}
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
		}
		return f.current(req.Context())
	}
	return c, nil
}
func (f *files) changed(ctx context.Context, ids, parents []string) {
	if f.driver.host.Notify != nil {
		_ = f.driver.host.Notify(ctx, f.source, ids, parents)
	}
}
func (f *files) Mkdir(ctx context.Context, r storage.Ref, name string) (storage.Entry, error) {
	var e pluginapi.StorageEntry
	err := f.call(ctx, "mkdir", pluginapi.StorageParams{ParentID: r.ObjectID, Name: name}, &e)
	if err == nil {
		f.changed(ctx, []string{e.ID}, []string{r.ObjectID})
	}
	return f.entry(e), err
}
func (f *files) Rename(ctx context.Context, r storage.Ref, name string) error {
	err := f.call(ctx, "rename", pluginapi.StorageParams{ID: r.ObjectID, Name: name}, nil)
	if err == nil {
		f.changed(ctx, []string{r.ObjectID}, nil)
	}
	return err
}
func (f *files) mutate(ctx context.Context, op string, refs []storage.Ref, parent string) error {
	ids := make([]string, 0, len(refs))
	for _, r := range refs {
		ids = append(ids, r.ObjectID)
	}
	err := f.call(ctx, op, pluginapi.StorageParams{IDs: ids, ParentID: parent}, nil)
	if err == nil {
		var parents []string
		if parent != "" {
			parents = []string{parent}
		}
		f.changed(ctx, ids, parents)
	}
	return err
}
func (f *files) Delete(ctx context.Context, r []storage.Ref) error {
	return f.mutate(ctx, "delete", r, "")
}
func (f *files) Copy(ctx context.Context, r []storage.Ref, p storage.Ref) error {
	return f.mutate(ctx, "copy", r, p.ObjectID)
}
func (f *files) Move(ctx context.Context, r []storage.Ref, p storage.Ref) error {
	return f.mutate(ctx, "move", r, p.ObjectID)
}

type progressReader struct {
	io.Reader
	done, total int64
	report      func(int64, int64)
}

// The provider's checkpoint is opaque, but may only be reused for this local
// file and remote name. Do not send the host binding to the plugin itself.
type uploadCheckpoint struct {
	Version  int             `json:"version"`
	Path     string          `json:"path"`
	Name     string          `json:"name"`
	Size     int64           `json:"size"`
	Modified int64           `json:"modified"`
	Provider json.RawMessage `json:"provider"`
	Options  string          `json:"options,omitempty"`
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.Reader.Read(b)
	p.done += int64(n)
	if p.report != nil {
		p.report(p.done, p.total)
	}
	return n, err
}
func (f *files) Upload(ctx context.Context, parent storage.Ref, o storage.UploadOptions) (storage.UploadResult, error) {
	if !f.driver.definition.Has("upload") {
		return storage.UploadResult{}, storage.ErrUnsupported
	}
	file, err := os.Open(o.LocalPath)
	if err != nil {
		return storage.UploadResult{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return storage.UploadResult{}, err
	}
	if !info.Mode().IsRegular() || info.Size() != o.Size {
		return storage.UploadResult{}, fmt.Errorf("本地上传文件已变化")
	}
	path, err := filepath.Abs(o.LocalPath)
	if err != nil {
		return storage.UploadResult{}, err
	}
	binding := uploadCheckpoint{Version: 1, Path: path, Name: o.Name, Size: o.Size, Modified: info.ModTime().UnixNano()}
	if len(f.task.Values) > 0 {
		raw, _ := json.Marshal(f.task)
		binding.Options = string(raw)
	}
	input := pluginapi.StorageUpload{Size: o.Size, PartSize: o.PartSize}
	for _, h := range o.Hashes {
		input.Hashes = append(input.Hashes, pluginapi.StorageHash{Algorithm: h.Algorithm, Value: h.Value})
	}
	if o.Resume != nil {
		var saved uploadCheckpoint
		if err := json.Unmarshal(o.Resume.Data, &saved); err != nil || saved.Options != binding.Options || saved.Version != binding.Version || saved.Path != binding.Path || saved.Name != binding.Name || saved.Size != binding.Size || saved.Modified != binding.Modified || len(saved.Provider) == 0 || strings.TrimSpace(string(saved.Provider)) == "null" {
			return storage.UploadResult{}, fmt.Errorf("本地上传文件已变化")
		}
		input.Checkpoint = saved.Provider
		input.Resuming = true
	}
	// Every step is one bounded WASM call. Resumption and finalization belong to
	// the provider; the host never guesses that a failed write did not happen.
	for step := 0; step < 100000; step++ {
		current, statErr := os.Stat(o.LocalPath)
		if statErr != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
			return storage.UploadResult{}, fmt.Errorf("本地上传文件已变化")
		}
		var v pluginapi.StorageUploadStep
		if err = f.call(ctx, "upload", pluginapi.StorageParams{ParentID: parent.ObjectID, Name: o.Name, Upload: &input}, &v); err != nil {
			return storage.UploadResult{}, err
		}
		if v.HashAlgorithm != "" {
			if v.Entry != nil || v.Request != nil || v.SaveCheckpoint || len(input.Checkpoint) > 0 {
				return storage.UploadResult{}, fmt.Errorf("网盘上传哈希请求无效")
			}
			if err = uploadHash(ctx, file, &input, v.HashAlgorithm); err != nil {
				return storage.UploadResult{}, err
			}
			continue
		}
		if v.Entry != nil {
			if v.Request != nil || v.Entry.ID == "" || v.Entry.IsDir || v.Entry.Size != o.Size {
				return storage.UploadResult{}, fmt.Errorf("网盘上传完成结果无效")
			}
			e := f.entry(*v.Entry)
			f.changed(ctx, []string{e.Ref.ObjectID}, []string{parent.ObjectID})
			if notify := f.driver.host.NotifyIndexWrite; notify != nil {
				notify(f.source, []string{parent.ObjectID})
			}
			if o.Progress != nil {
				o.Progress(o.Size, o.Size)
			}
			return storage.UploadResult{Entry: e, Reused: v.Reused}, nil
		}
		if v.SaveCheckpoint {
			if v.Request != nil || len(v.Checkpoint) == 0 || strings.TrimSpace(string(v.Checkpoint)) == "null" {
				return storage.UploadResult{}, fmt.Errorf("网盘上传检查点无效")
			}
			binding.Provider = v.Checkpoint
			data, err := json.Marshal(binding)
			if err != nil {
				return storage.UploadResult{}, err
			}
			if err = o.SaveCheckpoint(storage.Checkpoint{Data: data}); err != nil {
				return storage.UploadResult{}, err
			}
			input.Checkpoint = v.Checkpoint
			input.Response = nil
			input.Resuming = false
			continue
		}
		p := v.Request
		if p == nil || (p.Method != "PUT" && p.Method != "POST") || p.Offset < 0 || p.Length < 0 || p.Length > 128<<20 || p.Offset > o.Size || p.Length > o.Size-p.Offset || (p.ControlBody == nil && p.Length == 0 && o.Size > 0) || len(v.Checkpoint) == 0 || strings.TrimSpace(string(v.Checkpoint)) == "null" {
			return storage.UploadResult{}, fmt.Errorf("网盘上传分片计划无效")
		}
		if err = f.allowedURLAt(p.URL, "分片上传"); err != nil {
			return storage.UploadResult{}, err
		}
		client, err := f.client(true)
		if err != nil {
			return storage.UploadResult{}, err
		}
		body, length, contentType, err := uploadBody(file, p, o.Size, o.Progress)
		if err != nil {
			return storage.UploadResult{}, err
		}
		binding.Provider = v.Checkpoint
		checkpoint, err := json.Marshal(binding)
		if err != nil {
			return storage.UploadResult{}, err
		}
		if err = o.SaveCheckpoint(storage.Checkpoint{Data: checkpoint}); err != nil {
			return storage.UploadResult{}, err
		}
		if err = f.current(ctx); err != nil {
			return storage.UploadResult{}, err
		}
		req, err := http.NewRequestWithContext(ctx, p.Method, p.URL, body)
		if err != nil {
			return storage.UploadResult{}, err
		}
		req.ContentLength = length
		for key, value := range p.Headers {
			req.Header.Set(key, value)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		core.CountAPIRequest(req.Context())
		res, err := client.Do(req)
		if err != nil {
			return storage.UploadResult{}, fmt.Errorf("网盘上传分片失败：%w", ctxOrError(ctx, err))
		}
		raw, readErr := io.ReadAll(io.LimitReader(res.Body, 65537))
		_ = res.Body.Close()
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			// A truncated response is not safe to display, but its HTTP status
			// and the byte range of the failed request are still meaningful.
			if readErr != nil || len(raw) > 65536 {
				raw = nil
			}
			failure := uploadHTTPError(res.StatusCode, raw, p)
			if p.ControlBody != nil || p.Length == 0 {
				return storage.UploadResult{}, failure
			}
			return storage.UploadResult{}, &UploadPartError{StorageError: failure, Offset: p.Offset, Length: p.Length, Total: o.Size}
		}
		if readErr != nil || len(raw) > 65536 {
			return storage.UploadResult{}, fmt.Errorf("网盘上传回执无效")
		}
		headers := map[string]string{}
		for k := range res.Header {
			headers[k] = res.Header.Get(k)
		}
		input.Checkpoint = v.Checkpoint
		input.Resuming = false
		input.Response = &pluginapi.StorageHTTPResponse{Status: res.StatusCode, Headers: headers, Body: string(raw)}
	}
	return storage.UploadResult{}, fmt.Errorf("网盘上传步骤超过上限")
}

// UploadPartError keeps the rejected range without retaining the request,
// multipart fields, account, URL or file name. Offset is zero-based.
type UploadPartError struct {
	*pluginapi.StorageError
	Offset, Length, Total int64
}

func (e *UploadPartError) Unwrap() error { return e.StorageError }

func uploadHTTPError(status int, body []byte, request *pluginapi.StorageHTTPRequest) *pluginapi.StorageError {
	detail := strings.TrimSpace(strings.ToValidUTF8(string(body), "�"))
	if request != nil {
		for name, value := range request.Headers {
			switch strings.ToLower(name) {
			case "authorization", "proxy-authorization", "cookie", "access-token", "x-yp-access-token":
				if value != "" {
					detail = strings.ReplaceAll(detail, value, "[已隐藏]")
				}
			}
		}
		if request.Multipart != nil {
			for _, field := range request.Multipart.Fields {
				name := strings.ToLower(field.Name)
				if field.Value != "" && (strings.Contains(name, "token") || strings.Contains(name, "secret") || strings.Contains(name, "auth") || name == "fileinfo") {
					detail = strings.ReplaceAll(detail, field.Value, "[已隐藏]")
				}
			}
		}
	}
	detail = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return ' '
		}
		return r
	}, detail)
	if runes := []rune(detail); len(runes) > 512 {
		detail = string(runes[:512]) + "…"
	}
	message := fmt.Sprintf("网盘上传分片返回 HTTP %d", status)
	if detail != "" {
		message += "：" + detail
	}
	return &pluginapi.StorageError{Status: status, Message: message}
}

func ctxOrError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("传输连接中断")
}

func (f *files) LinkVariant() string {
	if len(f.task.Values) == 0 {
		return ""
	}
	raw, _ := json.Marshal(f.task)
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}
