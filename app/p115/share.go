package p115

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type ShareInfo struct {
	Code        string
	ReceiveCode string
}

func (c *Client) WebInfoByPickcode(ctx context.Context, pickcode string) (Entry, error) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if !IsLikelyPickcode(pickcode) {
		return Entry{}, fmt.Errorf("Bad pickcode: %s", pickcode)
	}
	id := pickcodeToID(pickcode)
	if id <= 0 {
		return Entry{}, fmt.Errorf("pickcode 解码失败：%s", pickcode)
	}
	entries, err := c.WebFileSkim(ctx, []int64{id})
	if err == nil {
		if entry, ok := entries[id]; ok {
			// File skim can omit parent identity entirely. Reuse the targeted
			// info endpoint for location; keep skim's exact byte size/content.
			if !entry.IsDir && entry.ParentID == 0 {
				info, infoErr := c.WebInfoByID(ctx, id)
				if infoErr != nil {
					return Entry{}, infoErr
				}
				if info.ID != entry.ID || info.IsDir {
					return Entry{}, errors.New("file metadata identity changed")
				}
				entry.ParentID = info.ParentID
				if info.Name != "" {
					entry.Name = info.Name
				}
			}
			if entry.Pickcode == "" {
				entry.Pickcode = pickcode
			}
			return entry, nil
		}
	}
	entry, infoErr := c.WebInfoByID(ctx, id)
	if infoErr != nil {
		if err != nil {
			return Entry{}, err
		}
		return Entry{}, infoErr
	}
	if entry.Pickcode == "" {
		entry.Pickcode = pickcode
	}
	return entry, nil
}

func (c *Client) EnsureWebDir(ctx context.Context, targetPath string) (int64, error) {
	targetPath = CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return 0, nil
	}
	if id, err := c.WebDirID(ctx, targetPath); err == nil {
		return id, nil
	} else if !isWebDirNotFoundError(err) {
		return 0, err
	}
	parentID := int64(0)
	var current string
	for _, segment := range strings.Split(strings.Trim(targetPath, "/"), "/") {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}
		if current == "" {
			current = "/" + segment
		} else {
			current += "/" + segment
		}
		if id, err := c.WebDirID(ctx, current); err == nil {
			parentID = id
			continue
		} else if !isWebDirNotFoundError(err) {
			return 0, err
		}
		if entry, err := c.FindByName(ctx, parentID, segment, false, ""); err == nil {
			if !entry.IsDir {
				return 0, fmt.Errorf("目标路径存在同名文件：%s", current)
			}
			parentID = entry.ID
			continue
		} else if !isWebDirNotFoundError(err) {
			return 0, err
		}
		created, err := c.WebMkdir(ctx, parentID, segment)
		if err != nil {
			if isFolderExistsError(err) {
				if existing, ok, findErr := c.findExistingWebDirAfterCreateConflict(ctx, parentID, segment); findErr == nil && ok {
					parentID = existing.ID
					continue
				}
			}
			return 0, err
		}
		if created.ID <= 0 {
			return 0, errors.New("新建目录未返回目录 ID")
		}
		parentID = created.ID
	}
	return parentID, nil
}

func isWebDirNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "未找到目录") || strings.Contains(text, "未找到目标")
}

func isFolderExistsError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil && apiErr.Code == 20004 {
		return true
	}
	text := err.Error()
	return strings.Contains(text, "20004") || strings.Contains(text, "已存在") || strings.Contains(text, "already exists")
}

func (c *Client) findExistingWebDirAfterCreateConflict(ctx context.Context, parentID int64, name string) (Entry, bool, error) {
	var lastErr error
	for _, delay := range []time.Duration{0, 300 * time.Millisecond, 1200 * time.Millisecond} {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return Entry{}, false, ctx.Err()
			case <-timer.C:
			}
		}
		entry, err := c.FindByName(ctx, parentID, name, false, "")
		if err == nil {
			if entry.IsDir {
				return entry, true, nil
			}
			return Entry{}, false, fmt.Errorf("目标路径存在同名文件：%s", name)
		}
		if !isWebDirNotFoundError(err) {
			lastErr = err
		}
	}
	return Entry{}, false, lastErr
}

func (c *Client) WebMkdir(ctx context.Context, parentID int64, name string) (Entry, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Entry{}, errors.New("目录名不能为空")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/files/add", nil, url.Values{
		"pid":   {strconv.FormatInt(parentID, 10)},
		"cname": {name},
	}, nil)
	if err != nil {
		return Entry{}, err
	}
	if err := checkResponse(resp); err != nil {
		return Entry{}, err
	}
	entry := firstEntryFromEnvelope(resp)
	if entry.ID == 0 {
		entry.ID = firstInt64(resp, "cid", "file_id", "id")
	}
	if entry.Name == "" {
		entry.Name = name
	}
	entry.ParentID = parentID
	entry.IsDir = true
	c.clearCookieListCacheCID(parentID)
	return entry, nil
}

func firstEntryFromEnvelope(resp map[string]any) Entry {
	if data, err := getMap(resp, "data"); err == nil {
		return normalizeRawEntry(data)
	}
	if data, ok := resp["data"].([]any); ok && len(data) > 0 {
		if raw, ok := data[0].(map[string]any); ok {
			return normalizeRawEntry(raw)
		}
	}
	return normalizeRawEntry(resp)
}

func firstDeepString(source any, keys ...string) string {
	keySet := map[string]bool{}
	for _, key := range keys {
		keySet[strings.ToLower(key)] = true
	}
	var walk func(any) string
	walk = func(value any) string {
		switch typed := value.(type) {
		case map[string]any:
			for key, child := range typed {
				if keySet[strings.ToLower(key)] {
					if text := strings.TrimSpace(fmt.Sprint(child)); text != "" && text != "<nil>" {
						return text
					}
				}
			}
			for _, child := range typed {
				if text := walk(child); text != "" {
					return text
				}
			}
		case []any:
			for _, child := range typed {
				if text := walk(child); text != "" {
					return text
				}
			}
		}
		return ""
	}
	return walk(source)
}
