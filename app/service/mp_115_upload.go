package service

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"flowpan/app/p115"
)

type MP115UploadInitRequest = p115.CookieUploadBridgeInitOptions
type MP115UploadSession = p115.CookieUploadBridgeSession
type MP115UploadPart = p115.CookieUploadPart
type MP115UploadPartURL = p115.CookieUploadPartURL

type MP115OpenUploadInitRequest = p115.OpenUploadBridgeInitOptions
type MP115OpenUploadSession = p115.OpenUploadBridgeSession
type MP115OpenUploadPart = p115.OpenUploadPart
type MP115OpenUploadPartURL = p115.OpenUploadPartURL

type MP115DirResult struct {
	Path   string `json:"path"`
	CID    int64  `json:"cid"`
	IDText string `json:"id_text,omitempty"`
}

type MP115ItemResult struct {
	Storage      string `json:"storage,omitempty"`
	FileID       int64  `json:"file_id"`
	FileIDText   string `json:"file_id_text,omitempty"`
	ParentID     int64  `json:"parent_id,omitempty"`
	ParentIDText string `json:"parent_id_text,omitempty"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	Type         string `json:"type"`
	Star         bool   `json:"star,omitempty"`
	Size         int64  `json:"size,omitempty"`
	ModifyTime   int64  `json:"modify_time,omitempty"`
	Pickcode     string `json:"pickcode,omitempty"`
	SHA1         string `json:"sha1,omitempty"`
}

type MP115UsageResult struct {
	Total     int64  `json:"total"`
	Available int64  `json:"available"`
	Used      int64  `json:"used"`
	UserID    int64  `json:"user_id,omitempty"`
	UserName  string `json:"user_name,omitempty"`
}

func (f *Flowpan) MP115Usage(ctx context.Context) (MP115UsageResult, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115UsageResult{}, err
	}
	usage, err := f.client.SpaceUsage(ctx)
	if err != nil {
		return MP115UsageResult{}, err
	}
	info, _ := f.GetLoginInfoCached(ctx, false)
	available := usage.Total - usage.Used
	if available < 0 {
		available = 0
	}
	return MP115UsageResult{
		Total:     usage.Total,
		Available: available,
		Used:      usage.Used,
		UserID:    info.UserID,
		UserName:  info.UserName,
	}, nil
}

func (f *Flowpan) MP115EnsureDir(ctx context.Context, targetPath string) (MP115DirResult, error) {
	return f.MP115EnsureDirUnder(ctx, 0, targetPath)
}

func (f *Flowpan) MP115EnsureDirUnder(ctx context.Context, parentCID int64, targetPath string) (MP115DirResult, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115DirResult{}, err
	}
	cleaned := p115.CleanPath(targetPath)
	if cleaned == "" {
		cleaned = "/"
	}
	if parentCID < 0 {
		return MP115DirResult{}, errors.New("parent cid must not be negative")
	}
	if parentCID > 0 && cleaned == "/" {
		return MP115DirResult{Path: cleaned, CID: parentCID, IDText: formatInt64Text(parentCID)}, nil
	}
	if parentCID == 0 {
		cid, err := f.client.EnsureWebDir(ctx, cleaned)
		if err != nil {
			return MP115DirResult{}, err
		}
		return MP115DirResult{Path: cleaned, CID: cid, IDText: formatInt64Text(cid)}, nil
	}
	cid, err := f.mp115EnsureDirUnder(ctx, parentCID, cleaned)
	if err != nil {
		return MP115DirResult{}, err
	}
	return MP115DirResult{Path: cleaned, CID: cid, IDText: formatInt64Text(cid)}, nil
}

func (f *Flowpan) MP115ItemByPath(ctx context.Context, targetPath string, storage string) (MP115ItemResult, error) {
	return f.MP115Item(ctx, targetPath, 0, "", storage)
}

func (f *Flowpan) MP115Item(ctx context.Context, targetPath string, targetID int64, itemType string, storage string) (MP115ItemResult, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115ItemResult{}, err
	}
	entry, err := f.mp115FindItem(ctx, targetPath, targetID, itemType)
	if err != nil {
		return MP115ItemResult{}, err
	}
	return mp115ItemResultFromEntry(entry, storage), nil
}

func (f *Flowpan) MP115ListDir(ctx context.Context, targetPath string, targetCID int64, storage string) ([]MP115ItemResult, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	cleaned := p115.CleanPath(targetPath)
	if cleaned == "" {
		cleaned = "/"
	}
	if targetCID < 0 {
		return nil, errors.New("目录 ID 不能为负数")
	}
	cid := targetCID
	if cid == 0 && cleaned != "/" {
		entry, err := f.mp115FindByPath(ctx, cleaned)
		if err != nil {
			return nil, err
		}
		if !entry.IsDir {
			return []MP115ItemResult{mp115ItemResultFromEntry(entry, storage)}, nil
		}
		cid = entry.ID
	}
	items, err := f.client.WebListAll(ctx, cid)
	if err != nil && targetCID > 0 && cleaned != "/" {
		f.log("[mp115] list by cid failed path=%s cid=%d storage=%s err=%v; retry path resolve", cleaned, targetCID, storage, err)
		entry, refreshErr := f.mp115FindByPath(ctx, cleaned)
		if refreshErr == nil && entry.IsDir {
			cid = entry.ID
			items, err = f.client.WebListAll(ctx, cid)
		} else if refreshErr != nil {
			f.log("[mp115] refresh cid failed path=%s old_cid=%d storage=%s err=%v", cleaned, targetCID, storage, refreshErr)
		}
	}
	if err != nil {
		return nil, err
	}
	out := make([]MP115ItemResult, 0, len(items))
	for _, item := range items {
		if item.Path == "" && item.Name != "" {
			item.Path = path.Join(cleaned, item.Name)
			if item.IsDir {
				item.Path += "/"
			}
		}
		out = append(out, mp115ItemResultFromEntry(item, storage))
	}
	return out, nil
}

func (f *Flowpan) MP115UploadInit(ctx context.Context, input MP115UploadInitRequest) (MP115UploadSession, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115UploadSession{}, err
	}
	return f.client.CookieUploadBridgeInit(ctx, input)
}

func (f *Flowpan) MP115UploadStart(ctx context.Context, session MP115UploadSession) (MP115UploadSession, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return session, err
	}
	return f.client.CookieUploadBridgeStartMultipart(ctx, session)
}

func (f *Flowpan) MP115UploadResume(ctx context.Context, session MP115UploadSession) (MP115UploadSession, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return session, err
	}
	return f.client.CookieUploadBridgeResumeMultipart(ctx, session)
}

func (f *Flowpan) MP115UploadListParts(ctx context.Context, session MP115UploadSession) (MP115UploadSession, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return session, err
	}
	parts, uploaded, err := f.client.CookieUploadBridgeListParts(ctx, session)
	if err != nil {
		return session, err
	}
	session.Parts = parts
	session.Uploaded = uploaded
	return session, nil
}

func (f *Flowpan) MP115UploadPartURL(ctx context.Context, session MP115UploadSession, partNumber int) (MP115UploadPartURL, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115UploadPartURL{}, err
	}
	return f.client.CookieUploadBridgeSignedPartURL(ctx, session, partNumber)
}

func (f *Flowpan) MP115UploadComplete(ctx context.Context, session MP115UploadSession, parts []MP115UploadPart) (MP115UploadSession, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return session, err
	}
	return f.client.CookieUploadBridgeComplete(ctx, session, parts)
}

func (f *Flowpan) MP115UploadFile(ctx context.Context, opts p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return p115.CookieUploadResult{}, err
	}
	return f.client.CookieUploadFile(ctx, opts)
}

func (f *Flowpan) MP115OpenUploadInit(ctx context.Context, input MP115OpenUploadInitRequest) (MP115OpenUploadSession, error) {
	return mp115OpenAction(ctx, f, func(token string) (MP115OpenUploadSession, error) {
		return f.client.OpenUploadBridgeInit(ctx, token, input)
	})
}

func (f *Flowpan) MP115OpenUploadStart(ctx context.Context, session MP115OpenUploadSession) (MP115OpenUploadSession, error) {
	return mp115OpenAction(ctx, f, func(token string) (MP115OpenUploadSession, error) {
		return f.client.OpenUploadBridgeStartMultipart(ctx, token, session)
	})
}

func (f *Flowpan) MP115OpenUploadResume(ctx context.Context, session MP115OpenUploadSession) (MP115OpenUploadSession, error) {
	return mp115OpenAction(ctx, f, func(token string) (MP115OpenUploadSession, error) {
		return f.client.OpenUploadBridgeResumeMultipart(ctx, token, session)
	})
}

func (f *Flowpan) MP115OpenUploadListParts(ctx context.Context, session MP115OpenUploadSession) (MP115OpenUploadSession, error) {
	result, err := mp115OpenAction(ctx, f, func(token string) (struct {
		parts    []MP115OpenUploadPart
		uploaded int64
	}, error) {
		parts, uploaded, err := f.client.OpenUploadBridgeListParts(ctx, token, session)
		return struct {
			parts    []MP115OpenUploadPart
			uploaded int64
		}{parts: parts, uploaded: uploaded}, err
	})
	if err != nil {
		return session, err
	}
	session.Parts = result.parts
	session.Uploaded = result.uploaded
	return session, nil
}

func (f *Flowpan) MP115OpenUploadPartURL(ctx context.Context, session MP115OpenUploadSession, partNumber int) (MP115OpenUploadPartURL, error) {
	return mp115OpenAction(ctx, f, func(token string) (MP115OpenUploadPartURL, error) {
		return f.client.OpenUploadBridgeSignedPartURL(ctx, token, session, partNumber)
	})
}

func (f *Flowpan) MP115OpenUploadComplete(ctx context.Context, session MP115OpenUploadSession, parts []MP115OpenUploadPart) (MP115OpenUploadSession, error) {
	return mp115OpenAction(ctx, f, func(token string) (MP115OpenUploadSession, error) {
		return f.client.OpenUploadBridgeComplete(ctx, token, session, parts)
	})
}

func (f *Flowpan) requireMain115CookieClient() error {
	if f == nil || f.client == nil {
		return errors.New("115 Cookie 客户端未初始化")
	}
	if p115.UserIDFromCookieString(f.client.SaveCookieString()) <= 0 {
		return errors.New("115 Cookie 未登录，无法执行 Cookie 原生上传")
	}
	return nil
}

func (f *Flowpan) mp115FindByPath(ctx context.Context, targetPath string) (p115.Entry, error) {
	cleaned := p115.CleanPath(targetPath)
	if cleaned == "" || cleaned == "/" {
		return p115.Entry{ID: 0, Name: "/", Path: "/", IsDir: true}, nil
	}
	parentPath := p115.CleanPath(path.Dir(cleaned))
	name := strings.TrimSpace(path.Base(cleaned))
	if parentPath == "." {
		parentPath = "/"
	}
	parentID := int64(0)
	if parentPath != "" && parentPath != "/" {
		id, err := f.client.WebDirID(ctx, parentPath)
		if err != nil {
			return p115.Entry{}, err
		}
		parentID = id
	}
	entry, err := f.client.FindByName(ctx, parentID, name, false, "")
	if err != nil {
		return p115.Entry{}, err
	}
	if entry.Path == "" {
		entry.Path = cleaned
	}
	return entry, nil
}

func (f *Flowpan) mp115FindItem(ctx context.Context, targetPath string, targetID int64, itemType string) (p115.Entry, error) {
	if targetID > 0 {
		entry, err := f.mp115FindItemByID(ctx, targetID, itemType)
		if err == nil {
			mp115ApplyItemHint(&entry, targetPath, itemType)
			return entry, nil
		}
	}
	return f.mp115FindByPath(ctx, targetPath)
}

func (f *Flowpan) mp115FindItemByID(ctx context.Context, targetID int64, itemType string) (p115.Entry, error) {
	itemType = strings.ToLower(strings.TrimSpace(itemType))
	if itemType != "dir" {
		items, err := f.client.WebFileSkim(ctx, []int64{targetID})
		if err == nil {
			if entry, ok := items[targetID]; ok {
				entry.ID = targetID
				if itemType == "file" {
					entry.IsDir = false
				}
				return entry, nil
			}
		}
	}
	entry, err := f.client.WebInfoByID(ctx, targetID)
	if err != nil {
		return p115.Entry{}, err
	}
	if itemType == "file" {
		entry.IsDir = false
	} else if itemType == "dir" {
		entry.IsDir = true
	}
	return entry, nil
}

func mp115ApplyItemHint(entry *p115.Entry, targetPath string, itemType string) {
	if entry == nil {
		return
	}
	cleaned := p115.CleanPath(targetPath)
	if cleaned != "" && cleaned != "/" {
		if entry.Path == "" {
			entry.Path = cleaned
		}
		if entry.Name == "" {
			entry.Name = path.Base(cleaned)
		}
	}
	switch strings.ToLower(strings.TrimSpace(itemType)) {
	case "file":
		entry.IsDir = false
	case "dir":
		entry.IsDir = true
	}
}

func (f *Flowpan) mp115EnsureDirUnder(ctx context.Context, parentCID int64, targetPath string) (int64, error) {
	targetPath = p115.CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return parentCID, nil
	}
	if parentCID < 0 {
		return 0, errors.New("parent cid must not be negative")
	}
	currentID := parentCID
	for _, segment := range strings.Split(strings.Trim(targetPath, "/"), "/") {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}
		entry, err := f.client.FindByName(ctx, currentID, segment, false, "")
		if err == nil && entry.ID > 0 {
			if !entry.IsDir {
				return 0, errors.New("target path has a file with the same name")
			}
			currentID = entry.ID
			continue
		}
		if err != nil && !isMP115CookieFolderNotFoundError(err) {
			return 0, err
		}
		created, err := f.client.WebMkdir(ctx, currentID, segment)
		if err != nil {
			if isMP115OpenFolderExistsError(err) {
				if existing, ok, findErr := f.mp115FindExistingCookieDirAfterCreateConflict(ctx, currentID, segment); findErr == nil && ok {
					currentID = existing.ID
					continue
				}
			}
			return 0, err
		}
		currentID = created.ID
		if currentID == 0 {
			currentID, _ = strconv.ParseInt(created.Pickcode, 10, 64)
		}
		if currentID == 0 {
			return 0, errors.New("folder creation returned no cid")
		}
	}
	return currentID, nil
}

func isMP115CookieFolderNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "未找到目标")
}

func (f *Flowpan) mp115FindExistingCookieDirAfterCreateConflict(ctx context.Context, parentID int64, name string) (p115.Entry, bool, error) {
	var lastErr error
	for _, delay := range []time.Duration{0, 300 * time.Millisecond, 1200 * time.Millisecond} {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return p115.Entry{}, false, ctx.Err()
			case <-timer.C:
			}
		}
		entry, err := f.client.FindByName(ctx, parentID, name, false, "")
		if err == nil {
			if entry.IsDir {
				return entry, true, nil
			}
			return p115.Entry{}, false, errors.New("target path has a file with the same name")
		}
		if !isMP115CookieFolderNotFoundError(err) {
			lastErr = err
		}
	}
	return p115.Entry{}, false, lastErr
}

func mp115ItemResultFromEntry(entry p115.Entry, storage string) MP115ItemResult {
	itemType := "file"
	if entry.IsDir {
		itemType = "dir"
	}
	if strings.TrimSpace(storage) == "" {
		storage = "Flowpan-115"
	}
	return MP115ItemResult{
		Storage:      storage,
		FileID:       entry.ID,
		FileIDText:   formatInt64Text(entry.ID),
		ParentID:     entry.ParentID,
		ParentIDText: formatInt64Text(entry.ParentID),
		Name:         entry.Name,
		Path:         entry.Path,
		Type:         itemType,
		Star:         entry.Star,
		Size:         entry.Size,
		ModifyTime:   entry.UpdateTime,
		Pickcode:     entry.Pickcode,
		SHA1:         entry.SHA1,
	}
}

func formatInt64Text(value int64) string {
	if value == 0 {
		return "0"
	}
	return strconv.FormatInt(value, 10)
}
