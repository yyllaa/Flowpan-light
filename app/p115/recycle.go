package p115

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	recyclePageLimit     = 1150
	openRecyclePageLimit = 200
)

type RecycleItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	DeleteTime int64  `json:"delete_time"`
	IsDir      bool   `json:"is_dir"`
}

type RecycleListResult struct {
	Items  []RecycleItem `json:"items"`
	Count  int           `json:"count"`
	Offset int           `json:"offset"`
	Limit  int           `json:"limit"`
	RbPass string        `json:"rb_pass,omitempty"`
}

func (c *Client) OpenRecycleList(ctx context.Context, token string, offset int, limit int) (RecycleListResult, error) {
	if limit <= 0 {
		limit = openRecyclePageLimit
	}
	if limit > openRecyclePageLimit {
		limit = openRecyclePageLimit
	}
	headers := map[string]string{"Authorization": "Bearer " + strings.TrimSpace(token)}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/rb/list", url.Values{
		"offset": {strconv.Itoa(max(offset, 0))},
		"limit":  {strconv.Itoa(limit)},
	}, nil, headers)
	if err != nil {
		return RecycleListResult{}, err
	}
	if err := checkResponse(resp); err != nil {
		return RecycleListResult{}, err
	}
	return normalizeRecycleList(resp, offset, limit), nil
}

func (c *Client) OpenRecycleClean(ctx context.Context, token string, ids []string) error {
	form := url.Values{}
	if joined := joinRecycleIDs(ids); joined != "" {
		form.Set("tid", joined)
	}
	headers := map[string]string{"Authorization": "Bearer " + strings.TrimSpace(token)}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/rb/del", nil, form, headers)
	if err != nil {
		return err
	}
	return checkResponse(resp)
}

func (c *Client) OpenRecycleRevert(ctx context.Context, token string, ids []string) error {
	joined := joinRecycleIDs(ids)
	if joined == "" {
		return errors.New("回收站项目 ID 不能为空")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/rb/revert", nil, url.Values{
		"tid": {joined},
	}, bearerHeader(token))
	if err != nil {
		return err
	}
	return checkResponse(resp)
}

func (c *Client) WebRecycleList(ctx context.Context, offset int, limit int) (RecycleListResult, error) {
	if limit <= 0 {
		limit = recyclePageLimit
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/rb", url.Values{
		"aid":    {"7"},
		"cid":    {"0"},
		"offset": {strconv.Itoa(max(offset, 0))},
		"limit":  {strconv.Itoa(limit)},
		"o":      {"dtime"},
		"asc":    {"0"},
	}, nil, nil)
	if err != nil {
		return RecycleListResult{}, err
	}
	if err := checkResponse(resp); err != nil {
		return RecycleListResult{}, err
	}
	return normalizeRecycleList(resp, offset, limit), nil
}

func (c *Client) WebRecycleClean(ctx context.Context, ids []string, password string) error {
	form := url.Values{"password": {normalizeRecyclePassword(password)}}
	if joined := joinRecycleIDs(ids); joined != "" {
		form.Set("tid", joined)
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/rb/secret_del", nil, form, nil)
	if err != nil {
		return err
	}
	return checkResponse(resp)
}

func (c *Client) WebRecycleClean2(ctx context.Context, ids []string, password string) error {
	form := url.Values{"password": {normalizeRecyclePassword(password)}}
	for index, id := range recycleIDList(ids) {
		form.Set("rid["+strconv.Itoa(index)+"]", id)
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/rb/clean", nil, form, nil)
	if err != nil {
		return err
	}
	return checkResponse(resp)
}

func (c *Client) WebRecycleRevert(ctx context.Context, ids []string) error {
	form := url.Values{}
	for index, id := range recycleIDList(ids) {
		form.Set("rid["+strconv.Itoa(index)+"]", id)
	}
	if len(form) == 0 {
		return errors.New("回收站项目 ID 不能为空")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/rb/revert", nil, form, nil)
	if err != nil {
		return err
	}
	return checkResponse(resp)
}

func (c *Client) AppRecycleClean(ctx context.Context, device string, ids []string, password string) error {
	app, userAgent, err := recycleCleanAppForDevice(device)
	if err != nil {
		return err
	}
	form := url.Values{
		"password": {normalizeRecyclePassword(password)},
		"user_id":  {strconv.FormatInt(UserIDFromCookieString(c.SaveCookieString()), 10)},
	}
	if joined := joinRecycleIDs(ids); joined != "" {
		form.Set("tid", joined)
	}
	resp, err := c.requestJSON(
		ctx,
		http.MethodPost,
		openAPIBaseURL+"/"+app+"/rb/secret_del",
		nil,
		form,
		map[string]string{"User-Agent": userAgent},
	)
	if err != nil {
		return err
	}
	return checkResponse(resp)
}

func recycleCleanAppForDevice(device string) (string, string, error) {
	device = NormalizeLoginDevice(device)
	switch device {
	case "ios":
		return "ios", loginDeviceUserAgent(device), nil
	case "ipad":
		// p115client 的 app 路径会把 ipad 落到 115ipad，而不是 ios。
		return "115ipad", loginDeviceUserAgent(device), nil
	default:
		return "", "", errors.New("不支持的设备：" + device)
	}
}

func joinRecycleIDs(ids []string) string {
	return strings.Join(recycleIDList(ids), ",")
}

func recycleIDList(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}

func normalizeRecyclePassword(password string) string {
	password = strings.TrimSpace(password)
	if password == "" {
		return "000000"
	}
	if len(password) >= 6 {
		return password
	}
	return strings.Repeat("0", 6-len(password)) + password
}

func normalizeRecycleList(resp map[string]any, fallbackOffset int, fallbackLimit int) RecycleListResult {
	result := RecycleListResult{
		Count:  int(firstInt64(resp, "count", "total")),
		Offset: int(firstInt64(resp, "offset")),
		Limit:  int(firstInt64(resp, "limit", "page_size")),
		RbPass: FirstString(resp, "rb_pass"),
	}
	if result.Offset == 0 {
		result.Offset = fallbackOffset
	}
	if result.Limit == 0 {
		result.Limit = fallbackLimit
	}

	var rawItems []map[string]any
	if data, err := getMap(resp, "data"); err == nil {
		if result.Count == 0 {
			result.Count = int(firstInt64(data, "count", "total"))
		}
		if result.Offset == fallbackOffset {
			result.Offset = int(firstInt64(data, "offset"))
		}
		if result.Limit == fallbackLimit {
			result.Limit = int(firstInt64(data, "limit", "page_size"))
		}
		if result.RbPass == "" {
			result.RbPass = FirstString(data, "rb_pass")
		}
		rawItems = firstList(data, "list", "data", "items")
		if len(rawItems) == 0 {
			rawItems = recycleMapItems(data)
		}
	}
	if len(rawItems) == 0 {
		rawItems = firstList(resp, "list", "data", "items")
	}
	result.Items = make([]RecycleItem, 0, len(rawItems))
	for _, raw := range rawItems {
		item := normalizeRecycleItem(raw)
		if item.ID == "" && item.Name == "" {
			continue
		}
		result.Items = append(result.Items, item)
	}
	return result
}

func recycleMapItems(source map[string]any) []map[string]any {
	if len(source) == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(source))
	for key, value := range source {
		if isRecycleMetadataKey(key) {
			continue
		}
		raw, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if _, ok := raw["id"]; !ok && strings.TrimSpace(key) != "" {
			cloned := make(map[string]any, len(raw)+1)
			for rawKey, rawValue := range raw {
				cloned[rawKey] = rawValue
			}
			cloned["id"] = key
			raw = cloned
		}
		items = append(items, raw)
	}
	return items
}

func isRecycleMetadataKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "", "offset", "limit", "count", "total", "rb_pass":
		return true
	default:
		return false
	}
}

func firstList(source map[string]any, keys ...string) []map[string]any {
	for _, key := range keys {
		list, err := getList(source, key)
		if err == nil {
			return list
		}
	}
	return nil
}

func normalizeRecycleItem(raw map[string]any) RecycleItem {
	return RecycleItem{
		ID:         FirstString(raw, "id", "tid", "rid", "file_id", "fid"),
		Name:       decode115CharRefs(FirstString(raw, "file_name", "name", "n", "fn")),
		Size:       firstInt64(raw, "size", "file_size", "fs", "s"),
		DeleteTime: firstInt64(raw, "dtime", "delete_time", "ptime", "utime", "time"),
		IsDir:      recycleItemIsDir(raw),
	}
}

func recycleItemIsDir(raw map[string]any) bool {
	if itemType := strings.TrimSpace(FirstString(raw, "type")); itemType != "" {
		return itemType == "2"
	}
	if hasKey(raw, "is_dir") {
		return boolValue(raw, "is_dir")
	}
	if hasKey(raw, "is_folder") {
		return boolValue(raw, "is_folder")
	}
	if firstInt64(raw, "fc", "file_category") == 0 && FirstString(raw, "pickcode", "pick_code", "pc") == "" {
		return true
	}
	return false
}

func ValidateRecycleIDs(ids []string) error {
	if joinRecycleIDs(ids) == "" {
		return errors.New("回收站项目 ID 不能为空")
	}
	return nil
}
