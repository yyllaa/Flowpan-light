package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"

	"flowpan/app/p115"
)

// Account selection is request-local. It never changes the global main account.
type FileAccount struct {
	f               *Flowpan
	client          *p115.Client
	cookie          string
	useOpen         bool
	ID, Scope, Name string
}
type FileAccountView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
	Copy  bool   `json:"copy"`
}

func (f *Flowpan) FileAccount(id string) (*FileAccount, error) {
	if id == "" || id == "main" {
		cfg := f.Config()
		return &FileAccount{f: f, ID: "main", Name: "主号网盘", Scope: f.FileBrowserScope(), cookie: cfg.CookieString, useOpen: openAPIEnabled(cfg)}, nil
	}
	account, ok := f.sub115PoolAccountByID(id)
	if !ok || !account.Enabled {
		return nil, errors.New("小号不存在或已停用")
	}
	client, err := f.sub115ClientForAccount(account)
	if err != nil {
		return nil, err
	}
	uid := p115.UserIDFromCookieString(account.CookieString)
	sum := sha256.Sum256([]byte(id + "|" + strconv.FormatInt(uid, 10)))
	return &FileAccount{f: f, client: client, ID: id, Name: account.Name, Scope: "sub:" + hex.EncodeToString(sum[:])}, nil
}
func (f *Flowpan) FileAccounts() []FileAccountView {
	out := []FileAccountView{{ID: "main", Name: "主号网盘", Scope: f.FileBrowserScope(), Copy: p115.UserIDFromCookieString(f.Config().CookieString) > 0}}
	for _, a := range f.sub115PoolAccounts() {
		if a.Enabled && p115.UserIDFromCookieString(a.CookieString) > 0 {
			if b, e := f.FileAccount(a.ID); e == nil {
				out = append(out, FileAccountView{ID: b.ID, Name: b.Name, Scope: b.Scope, Copy: true})
			}
		}
	}
	return out
}

// Reuse one pinned Cookie client for a whole background batch, including its
// upload identity cache. OpenAPI keeps its existing token refresh path.
func (a *FileAccount) BackgroundCopy() (*FileAccount, error) {
	copy := *a
	if !a.useOpen {
		c, err := a.copyClient()
		if err != nil {
			return nil, err
		}
		copy.client = c
	}
	return &copy, nil
}
func (a *FileAccount) Current() bool {
	b, e := a.f.FileAccount(a.ID)
	return e == nil && b.Scope == a.Scope
}
func (a *FileAccount) List(ctx context.Context, cid int64, offset, limit int, order string, asc bool, q string) (MP115StoragePageResult, error) {
	if a.client == nil {
		return a.f.FileBrowserList(ctx, cid, offset, limit, order, asc, q)
	}
	var p p115.WebStoragePage
	var e error
	if q != "" {
		p, e = a.client.WebSearch(ctx, p115.WebSearchOptions{CID: cid, Offset: offset, Limit: limit, Keyword: q})
	} else {
		p, e = a.client.WebListPageWithOptions(ctx, p115.WebListOptions{CID: cid, Offset: offset, Limit: limit, Order: order, Asc: &asc})
	}
	return mp115StoragePageResult(p, a.ID), e
}
func (a *FileAccount) Action(ctx context.Context, action string, ids []int64, parent int64, name string) error {
	if a.client == nil {
		return a.f.FileBrowserAction(ctx, action, ids, parent, name)
	}
	var e error
	switch action {
	case "mkdir":
		_, e = a.client.WebMkdir(ctx, parent, name)
	case "rename":
		_, e = a.client.WebRename(ctx, ids[0], name)
	case "copy":
		_, e = a.client.WebCopy(ctx, ids, parent)
	case "move":
		_, e = a.client.WebMove(ctx, ids, parent)
	case "delete":
		_, e = a.client.WebDelete(ctx, ids)
	default:
		e = errors.New("未知文件操作")
	}
	return e
}
func (a *FileAccount) Mkdir(ctx context.Context, parent int64, name string) (int64, error) {
	if !ValidFileBrowserName(name) {
		return 0, errors.New("文件夹名称错误")
	}
	if a.client != nil {
		e, err := a.client.WebMkdir(ctx, parent, name)
		return e.ID, err
	}
	if a.useOpen {
		return mp115OpenAction(ctx, a.f, func(token string) (int64, error) {
			if !a.Current() {
				return 0, errors.New("账号已变化")
			}
			return a.f.client.OpenCreateFolder(ctx, token, parent, name)
		})
	}
	c, err := a.copyClient()
	if err != nil {
		return 0, err
	}
	e, err := c.WebMkdir(ctx, parent, name)
	return e.ID, err
}
func (a *FileAccount) Download(ctx context.Context, pick, ua string) (MP115OpenDownloadURLResult, error) {
	if !a.Current() {
		return MP115OpenDownloadURLResult{}, errors.New("账号已变化")
	}
	if ua == "Flowpan-LocalCopy/1.0" && !a.useOpen {
		c, e := a.copyClient()
		if e != nil {
			return MP115OpenDownloadURLResult{}, e
		}
		u, e := c.CookieDownloadURL(ctx, pick, ua)
		return MP115OpenDownloadURLResult{URL: u}, e
	}

	if a.client == nil {
		return a.f.FileBrowserDownload(ctx, pick, ua)
	}
	u, e := a.client.CookieDownloadURL(ctx, pick, ua)
	return MP115OpenDownloadURLResult{URL: u}, e
}
func (a *FileAccount) Upload(ctx context.Context, opts p115.CookieUploadOptions) error {
	if a.client == nil {
		if a.useOpen {
			_, e := mp115OpenAction(ctx, a.f, func(token string) (p115.OpenUploadResult, error) {
				if !a.Current() {
					return p115.OpenUploadResult{}, errors.New("账号已变化")
				}
				return a.f.client.OpenUploadFile(ctx, token, p115.OpenUploadOptions{LocalPath: opts.LocalPath, Name: opts.Name, TargetCID: opts.TargetCID, Progress: opts.Progress})
			})
			return e
		}
		c, e := a.copyClient()
		if e != nil {
			return e
		}
		_, e = c.CookieUploadFile(ctx, opts)
		return e
	}
	_, e := a.client.CookieUploadFile(ctx, opts)
	return e
}
func (a *FileAccount) copyClient() (*p115.Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	if p115.UserIDFromCookieString(a.cookie) == 0 {
		return nil, errors.New("主号 Cookie 未登录")
	}
	c, e := p115.NewClient()
	if e != nil {
		return nil, e
	}
	c.SetAPIWaitTime(a.f.Config().APIWaitTime)
	c.SetLogger(a.f.logf)
	if e = c.LoadCookieString(a.cookie); e != nil {
		return nil, e
	}
	return c, nil
}

// Cloud-side share/receive handles both files and directories without reading
// file content or creating a second recursive index. The task owns its share.
func (a *FileAccount) CreateCopyShare(ctx context.Context, ids []int64) (p115.ShareInfo, error) {
	c, e := a.copyClient()
	if e != nil {
		return p115.ShareInfo{}, e
	}
	raw, e := c.WebShareSend(ctx, p115.WebShareSendOptions{FileIDs: ids})
	if e != nil {
		return p115.ShareInfo{}, e
	}
	data, _ := raw["data"].(map[string]any)
	code := p115.FirstString(data, "share_code")
	recv := p115.FirstString(data, "receive_code")
	if code == "" {
		return p115.ShareInfo{}, errors.New("创建复制分享未返回分享码，请核验分享记录")
	}
	return p115.ShareInfo{Code: code, ReceiveCode: recv}, nil
}
func (a *FileAccount) ReceiveCopyShare(ctx context.Context, share p115.ShareInfo, parent int64) error {
	c, e := a.copyClient()
	if e != nil {
		return e
	}
	items, _, e := c.ShareSnapAll(ctx, share, 0)
	if e != nil {
		return e
	}
	ids := make([]int64, 0, len(items))
	for _, i := range items {
		ids = append(ids, i.ID)
	}
	if len(ids) == 0 {
		return errors.New("复制分享内没有项目")
	}
	return c.ShareReceiveMany(ctx, share, ids, parent)
}
func (a *FileAccount) CloseCopyShare(ctx context.Context, share p115.ShareInfo) error {
	c, e := a.copyClient()
	if e != nil {
		return e
	}
	_, e = c.WebShareCancel(ctx, []string{share.Code})
	return e
}
