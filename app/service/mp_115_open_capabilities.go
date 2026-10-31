package service

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"flowpan/app/p115"
)

type MP115OpenListOptions struct {
	CID         int64  `json:"cid,omitempty"`
	Offset      int    `json:"offset,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Type        int    `json:"type,omitempty"`
	Suffix      string `json:"suffix,omitempty"`
	Asc         *bool  `json:"asc,omitempty"`
	Order       string `json:"order,omitempty"`
	O           string `json:"o,omitempty"`
	CustomOrder *int   `json:"custom_order,omitempty"`
	StdIR       *bool  `json:"stdir,omitempty"`
	Star        *bool  `json:"star,omitempty"`
	Cur         *bool  `json:"cur,omitempty"`
	ShowDir     *bool  `json:"show_dir,omitempty"`
	Storage     string `json:"storage,omitempty"`
}

type MP115OpenSearchOptions struct {
	Keyword     string `json:"keyword,omitempty"`
	SearchValue string `json:"search_value,omitempty"`
	FileLabel   string `json:"file_label,omitempty"`
	CID         int64  `json:"cid,omitempty"`
	Offset      int    `json:"offset,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	GteDay      string `json:"gte_day,omitempty"`
	LteDay      string `json:"lte_day,omitempty"`
	FC          int    `json:"fc,omitempty"`
	Type        int    `json:"type,omitempty"`
	Suffix      string `json:"suffix,omitempty"`
	Storage     string `json:"storage,omitempty"`
}

var mp115OpenEnsureExistsRetryDelays = []time.Duration{
	0,
	300 * time.Millisecond,
	1200 * time.Millisecond,
}

type MP115OpenDownloadURLResult struct {
	URL      string `json:"url"`
	Pickcode string `json:"pickcode"`
}

func (f *Flowpan) MP115OpenUsage(ctx context.Context) (MP115UsageResult, error) {
	usageResp, err := mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenUserSpaceInfo(ctx, token)
	})
	if err != nil {
		return MP115UsageResult{}, err
	}
	used, total := mp115OpenUsageBytes(usageResp)
	available := total - used
	if available < 0 {
		available = 0
	}
	data := mp115OpenUserInfoData(usageResp)
	return MP115UsageResult{
		Total:     total,
		Available: available,
		Used:      used,
		UserID:    mp115OpenFirstInt64(data, "user_id", "uid", "id"),
		UserName:  mp115OpenFirstString(data, "user_name", "username", "name", "nick_name", "nickname"),
	}, nil
}

func (f *Flowpan) MP115OpenListPageItems(ctx context.Context, opts MP115OpenListOptions) (MP115StoragePageResult, error) {
	page, err := mp115OpenAction(ctx, f, func(token string) (p115.OpenStoragePage, error) {
		return f.client.OpenListPageWithOptions(ctx, token, opts.openListOptions())
	})
	if err != nil {
		return MP115StoragePageResult{}, err
	}
	return mp115OpenStoragePageResult(page, opts.Storage), nil
}

func (f *Flowpan) MP115OpenSearchItems(ctx context.Context, opts MP115OpenSearchOptions) (MP115StoragePageResult, error) {
	page, err := mp115OpenAction(ctx, f, func(token string) (p115.OpenStoragePage, error) {
		return f.client.OpenSearchWithOptions(ctx, token, opts.openSearchOptions())
	})
	if err != nil {
		return MP115StoragePageResult{}, err
	}
	return mp115OpenStoragePageResult(page, opts.Storage), nil
}

func (opts MP115OpenListOptions) openListOptions() p115.OpenListOptions {
	order := strings.TrimSpace(opts.Order)
	if order == "" {
		order = strings.TrimSpace(opts.O)
	}
	return p115.OpenListOptions{
		CID:         opts.CID,
		Offset:      opts.Offset,
		Limit:       opts.Limit,
		Type:        opts.Type,
		Suffix:      opts.Suffix,
		Asc:         opts.Asc,
		Order:       order,
		CustomOrder: opts.CustomOrder,
		StdIR:       opts.StdIR,
		Star:        opts.Star,
		Cur:         opts.Cur,
		ShowDir:     opts.ShowDir,
	}
}

func (opts MP115OpenSearchOptions) openSearchOptions() p115.OpenSearchOptions {
	keyword := strings.TrimSpace(opts.Keyword)
	if keyword == "" {
		keyword = strings.TrimSpace(opts.SearchValue)
	}
	return p115.OpenSearchOptions{
		Keyword:   keyword,
		FileLabel: opts.FileLabel,
		CID:       opts.CID,
		Offset:    opts.Offset,
		Limit:     opts.Limit,
		GteDay:    opts.GteDay,
		LteDay:    opts.LteDay,
		FC:        opts.FC,
		Type:      opts.Type,
		Suffix:    opts.Suffix,
	}
}

func (f *Flowpan) MP115OpenEnsureDir(ctx context.Context, targetPath string) (MP115DirResult, error) {
	return f.MP115OpenEnsureDirUnder(ctx, 0, targetPath)
}

func (f *Flowpan) MP115OpenEnsureDirUnder(ctx context.Context, parentCID int64, targetPath string) (MP115DirResult, error) {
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
	if cleaned == "/" {
		return MP115DirResult{Path: "/", CID: 0, IDText: "0"}, nil
	}
	id, err := f.mp115OpenEnsureDirUnder(ctx, parentCID, cleaned)
	if err != nil {
		return MP115DirResult{}, err
	}
	return MP115DirResult{Path: cleaned, CID: id, IDText: formatInt64Text(id)}, nil
}

func (f *Flowpan) MP115OpenItemByPath(ctx context.Context, targetPath string, storage string) (MP115ItemResult, error) {
	return f.MP115OpenItem(ctx, targetPath, 0, "", storage)
}

func (f *Flowpan) MP115OpenItem(ctx context.Context, targetPath string, targetID int64, itemType string, storage string) (MP115ItemResult, error) {
	entry, err := f.mp115OpenFindItem(ctx, targetPath, targetID, itemType)
	if err != nil {
		return MP115ItemResult{}, err
	}
	return mp115ItemResultFromEntry(entry, storage), nil
}

func (f *Flowpan) MP115OpenListDir(ctx context.Context, targetPath string, targetCID int64, storage string) ([]MP115ItemResult, error) {
	cleaned := p115.CleanPath(targetPath)
	if cleaned == "" {
		cleaned = "/"
	}
	if targetCID < 0 {
		return nil, errors.New("目录 ID 不能为负数")
	}
	cid := targetCID
	if cid == 0 && cleaned != "/" {
		entry, err := f.mp115OpenFindByPath(ctx, cleaned)
		if err != nil {
			return nil, err
		}
		if !entry.IsDir {
			return []MP115ItemResult{mp115ItemResultFromEntry(entry, storage)}, nil
		}
		cid = entry.ID
	}
	items, err := mp115OpenAction(ctx, f, func(token string) ([]p115.Entry, error) {
		return f.client.OpenListAll(ctx, token, cid)
	})
	if err != nil && targetCID > 0 && cleaned != "/" {
		f.log("[mp115-open] list by cid failed path=%s cid=%d storage=%s err=%v; retry path resolve", cleaned, targetCID, storage, err)
		entry, refreshErr := f.mp115OpenFindByPath(ctx, cleaned)
		if refreshErr == nil && entry.IsDir {
			cid = entry.ID
			items, err = mp115OpenAction(ctx, f, func(token string) ([]p115.Entry, error) {
				return f.client.OpenListAll(ctx, token, cid)
			})
		} else if refreshErr != nil {
			f.log("[mp115-open] refresh cid failed path=%s old_cid=%d storage=%s err=%v", cleaned, targetCID, storage, refreshErr)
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

func (f *Flowpan) MP115OpenMove(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenMove(ctx, token, ids, parentID)
	})
}

func (f *Flowpan) MP115OpenCopy(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenCopy(ctx, token, ids, parentID)
	})
}

func (f *Flowpan) MP115OpenPaste(ctx context.Context, action string, ids []int64, parentID int64) (map[string]any, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "copy":
		return f.MP115OpenCopy(ctx, ids, parentID)
	case "move", "cut":
		return f.MP115OpenMove(ctx, ids, parentID)
	default:
		return nil, errors.New("paste action must be copy or move")
	}
}

func (f *Flowpan) MP115OpenRename(ctx context.Context, id int64, name string) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenRename(ctx, token, id, name)
	})
}

func (f *Flowpan) MP115OpenStarSet(ctx context.Context, ids []int64, starred bool) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenStarSet(ctx, token, ids, starred)
	})
}

func (f *Flowpan) MP115OpenDelete(ctx context.Context, ids []int64) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenDelete(ctx, token, ids)
	})
}

func (f *Flowpan) MP115OpenDownloadURL(ctx context.Context, pickcode string, userAgent string) (MP115OpenDownloadURLResult, error) {
	pickcode = strings.TrimSpace(pickcode)
	if pickcode == "" {
		return MP115OpenDownloadURLResult{}, errors.New("pickcode 不能为空")
	}
	rawURL, err := mp115OpenAction(ctx, f, func(token string) (string, error) {
		return f.client.OpenDownloadURL(ctx, token, pickcode, userAgent)
	})
	if err != nil {
		return MP115OpenDownloadURLResult{}, err
	}
	return MP115OpenDownloadURLResult{URL: rawURL, Pickcode: pickcode}, nil
}

func (f *Flowpan) MP115OpenVideoPlay(ctx context.Context, pickcode string) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenVideoPlay(ctx, token, pickcode)
	})
}

func (f *Flowpan) MP115OpenVideoSubtitle(ctx context.Context, pickcode string) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenVideoSubtitle(ctx, token, pickcode)
	})
}

func (f *Flowpan) MP115OpenVideoHistory(ctx context.Context, pickcode string) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenVideoHistory(ctx, token, pickcode)
	})
}

func (f *Flowpan) MP115OpenVideoSaveHistory(ctx context.Context, options p115.OpenVideoHistoryOptions) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenVideoSaveHistory(ctx, token, options)
	})
}

func (f *Flowpan) MP115OpenVideoPush(ctx context.Context, options p115.OpenVideoPushOptions) (map[string]any, error) {
	return mp115OpenAction(ctx, f, func(token string) (map[string]any, error) {
		return f.client.OpenVideoPush(ctx, token, options)
	})
}

func (f *Flowpan) MP115OpenUploadFile(ctx context.Context, opts p115.OpenUploadOptions) (p115.OpenUploadResult, error) {
	return mp115OpenAction(ctx, f, func(token string) (p115.OpenUploadResult, error) {
		return f.client.OpenUploadFile(ctx, token, opts)
	})
}

func (f *Flowpan) mp115OpenEnsureDir(ctx context.Context, targetPath string) (int64, error) {
	return f.mp115OpenEnsureDirUnder(ctx, 0, targetPath)
}

func (f *Flowpan) mp115OpenEnsureDirUnder(ctx context.Context, parentCID int64, targetPath string) (int64, error) {
	targetPath = p115.CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return parentCID, nil
	}
	if parentCID < 0 {
		return 0, errors.New("parent cid must not be negative")
	}
	if parentCID == 0 {
		if entry, err := f.openInfoWithRetry(ctx, targetPath, 0); err == nil {
			if !entry.IsDir {
				return 0, errors.New("目标路径存在同名文件")
			}
			return entry.ID, nil
		}
	}
	currentID := parentCID
	currentPath := ""
	for _, segment := range strings.Split(strings.Trim(targetPath, "/"), "/") {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}
		nextPath := path.Join(currentPath, segment)
		entry, ok, err := f.mp115OpenFindByName(ctx, currentID, segment)
		if err != nil {
			return 0, err
		}
		if ok {
			if !entry.IsDir {
				return 0, errors.New("目标路径存在同名文件")
			}
			currentID = entry.ID
			currentPath = nextPath
			continue
		}
		createdID, err := mp115OpenAction(ctx, f, func(token string) (int64, error) {
			return f.client.OpenCreateFolder(ctx, token, currentID, segment)
		})
		if err != nil {
			if isMP115OpenFolderExistsError(err) {
				entry, ok, findErr := f.mp115OpenFindExistingDirAfterCreateConflict(ctx, currentID, segment)
				if findErr != nil {
					return 0, findErr
				}
				if ok {
					currentID = entry.ID
					currentPath = nextPath
					continue
				}
			}
			return 0, err
		}
		currentID = createdID
		currentPath = nextPath
	}
	return currentID, nil
}

func (f *Flowpan) mp115OpenFindExistingDirAfterCreateConflict(ctx context.Context, parentID int64, name string) (p115.Entry, bool, error) {
	var lastErr error
	for _, delay := range mp115OpenEnsureExistsRetryDelays {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return p115.Entry{}, false, ctx.Err()
			case <-timer.C:
			}
		}
		entry, ok, err := f.mp115OpenFindByName(ctx, parentID, name)
		if err != nil {
			lastErr = err
			continue
		}
		if !ok {
			continue
		}
		if !entry.IsDir {
			return p115.Entry{}, false, errors.New("目标路径存在同名文件")
		}
		return entry, true, nil
	}
	if lastErr != nil {
		return p115.Entry{}, false, lastErr
	}
	return p115.Entry{}, false, nil
}

func isMP115OpenFolderExistsError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *p115.APIError
	if errors.As(err, &apiErr) && apiErr != nil && apiErr.Code == 20004 {
		return true
	}
	text := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(text, "20004") || strings.Contains(text, "already exists") || strings.Contains(text, "已存在")
}

func (f *Flowpan) mp115OpenFindByPath(ctx context.Context, targetPath string) (p115.Entry, error) {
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
		parentEntry, err := f.mp115OpenFindByPath(ctx, parentPath)
		if err != nil {
			return p115.Entry{}, err
		}
		if !parentEntry.IsDir {
			return p115.Entry{}, errors.New("父路径不是目录")
		}
		parentID = parentEntry.ID
	}
	entry, ok, err := f.mp115OpenFindByName(ctx, parentID, name)
	if err != nil {
		return p115.Entry{}, err
	}
	if !ok {
		return p115.Entry{}, errors.New("OpenAPI 未找到目标")
	}
	entry.Path = cleaned
	return entry, nil
}

func (f *Flowpan) mp115OpenFindItem(ctx context.Context, targetPath string, targetID int64, itemType string) (p115.Entry, error) {
	if targetID > 0 {
		entry, err := mp115OpenAction(ctx, f, func(token string) (p115.Entry, error) {
			return f.client.OpenInfo(ctx, token, "", targetID)
		})
		if err == nil {
			mp115ApplyItemHint(&entry, targetPath, itemType)
			return entry, nil
		}
	}
	return f.mp115OpenFindByPath(ctx, targetPath)
}

func (f *Flowpan) mp115OpenFindByName(ctx context.Context, parentID int64, name string) (p115.Entry, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return p115.Entry{}, false, nil
	}
	items, err := mp115OpenAction(ctx, f, func(token string) ([]p115.Entry, error) {
		return f.client.OpenListAll(ctx, token, parentID)
	})
	if err != nil {
		return p115.Entry{}, false, err
	}
	for _, item := range items {
		if item.Name == name {
			return item, true, nil
		}
	}
	return p115.Entry{}, false, nil
}

func mp115OpenAction[T any](ctx context.Context, f *Flowpan, action func(token string) (T, error)) (T, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) {
			return f.ensureOpenToken(ctx, forceRefresh)
		},
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		action,
	)
}

func mp115OpenStoragePageResult(page p115.OpenStoragePage, storage string) MP115StoragePageResult {
	items := make([]MP115ItemResult, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, mp115ItemResultFromEntry(item, storage))
	}
	return MP115StoragePageResult{
		Items:  items,
		Total:  page.Total,
		Offset: page.Offset,
		Limit:  page.Limit,
	}
}

func mp115OpenUsageBytes(resp map[string]any) (int64, int64) {
	for _, candidate := range mp115OpenUsageCandidates(resp) {
		used, total := mp115OpenUsageByteValues(candidate)
		if used != 0 || total != 0 {
			return used, total
		}
	}
	return 0, 0
}

func mp115OpenUsageCandidates(resp map[string]any) []map[string]any {
	candidates := make([]map[string]any, 0, 8)
	var appendMap func(any)
	appendMap = func(value any) {
		mapped, ok := value.(map[string]any)
		if !ok || len(mapped) == 0 {
			return
		}
		candidates = append(candidates, mapped)
		for _, key := range []string{"data", "rt_space_info", "space_info", "user_info", "userinfo", "user"} {
			appendMap(mapped[key])
		}
	}
	appendMap(resp)
	return candidates
}

func mp115OpenUsageByteValues(source map[string]any) (int64, int64) {
	if allUse, ok := source["all_use"].(map[string]any); ok {
		used := mp115OpenFirstInt64(allUse, "size", "bytes", "byte", "value", "size_format", "format")
		total := int64(0)
		if allTotal, ok := source["all_total"].(map[string]any); ok {
			total = mp115OpenFirstInt64(allTotal, "size", "bytes", "byte", "value", "size_format", "format")
		}
		if used != 0 || total != 0 {
			return used, total
		}
	}
	used := mp115OpenFirstInt64(
		source,
		"size_used",
		"used_size",
		"used",
		"used_bytes",
		"space_used",
		"space_use",
		"use_space",
		"used_size_format",
	)
	total := mp115OpenFirstInt64(
		source,
		"size_total",
		"total_size",
		"total",
		"total_bytes",
		"space_total",
		"all_space",
		"total_size_format",
	)
	return used, total
}

func mp115OpenUserInfoData(resp map[string]any) map[string]any {
	for _, key := range []string{"data", "user_info", "userinfo", "user"} {
		if value, ok := resp[key].(map[string]any); ok && len(value) > 0 {
			return value
		}
	}
	return resp
}

func mp115OpenFirstInt64(source map[string]any, keys ...string) int64 {
	for _, key := range keys {
		if value, ok := source[key]; ok {
			if parsed, ok := mp115OpenBytesValue(value); ok {
				return parsed
			}
		}
	}
	return 0
}

func mp115OpenBytesValue(value any) (int64, bool) {
	switch typed := value.(type) {
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case float64:
		return int64(typed), true
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			return parsed, true
		}
		if parsed, err := strconv.ParseFloat(typed.String(), 64); err == nil {
			return int64(parsed), true
		}
	case string:
		text := strings.TrimSpace(strings.ReplaceAll(typed, ",", ""))
		if text == "" {
			return 0, false
		}
		if parsed, err := strconv.ParseInt(text, 10, 64); err == nil {
			return parsed, true
		}
		return mp115OpenFormattedBytes(text)
	}
	return 0, false
}

func mp115OpenFormattedBytes(text string) (int64, bool) {
	upper := strings.ToUpper(strings.TrimSpace(text))
	units := []struct {
		suffix     string
		multiplier float64
	}{
		{"KIB", 1 << 10},
		{"MIB", 1 << 20},
		{"GIB", 1 << 30},
		{"TIB", 1 << 40},
		{"PIB", 1 << 50},
		{"KB", 1 << 10},
		{"MB", 1 << 20},
		{"GB", 1 << 30},
		{"TB", 1 << 40},
		{"PB", 1 << 50},
		{"B", 1},
	}
	for _, unit := range units {
		if !strings.HasSuffix(upper, unit.suffix) {
			continue
		}
		number := strings.TrimSpace(strings.TrimSuffix(upper, unit.suffix))
		parsed, err := strconv.ParseFloat(number, 64)
		if err != nil || parsed < 0 {
			return 0, false
		}
		return int64(parsed * unit.multiplier), true
	}
	return 0, false
}

func mp115OpenFirstString(source map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := source[key]; ok {
			switch typed := value.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					return typed
				}
			case int:
				return strconv.Itoa(typed)
			case int64:
				return strconv.FormatInt(typed, 10)
			case float64:
				return strconv.FormatInt(int64(typed), 10)
			case json.Number:
				return typed.String()
			}
		}
	}
	return ""
}
