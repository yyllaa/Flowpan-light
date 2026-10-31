package p115

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// OpenStoragePage is a normalized single-page OpenAPI file listing/search
// result. OpenListAll remains the compatibility method for existing callers;
// this type is the explicit OpenAPI storage surface for new integrations.
type OpenStoragePage struct {
	Items  []Entry        `json:"items"`
	Total  int            `json:"total"`
	Offset int            `json:"offset"`
	Limit  int            `json:"limit"`
	Raw    map[string]any `json:"raw,omitempty"`
}

// OpenListOptions maps to the official /open/ufile/files parameters.
type OpenListOptions struct {
	CID         int64
	Offset      int
	Limit       int
	Type        int
	Suffix      string
	Asc         *bool
	Order       string
	CustomOrder *int
	StdIR       *bool
	Star        *bool
	Cur         *bool
	ShowDir     *bool
}

// OpenSearchOptions maps to the official /open/ufile/search parameters.
type OpenSearchOptions struct {
	Keyword   string
	FileLabel string
	CID       int64
	Offset    int
	Limit     int
	GteDay    string
	LteDay    string
	FC        int
	Type      int
	Suffix    string
}

// OpenUserInfo returns raw OpenAPI account payload so new 115 fields are not
// lost when Flowpan has not mapped them yet.
func (c *Client) OpenUserInfo(ctx context.Context, token string) (map[string]any, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("OpenAPI access token is required")
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/user/info", nil, nil, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// OpenUserSpaceInfo returns the storage quota fields from the official
// OpenAPI user info endpoint.
func (c *Client) OpenUserSpaceInfo(ctx context.Context, token string) (map[string]any, error) {
	return c.OpenUserInfo(ctx, token)
}

// OpenListPage lists one OpenAPI directory page without falling back to Cookie.
func (c *Client) OpenListPage(ctx context.Context, token string, cid int64, offset int, limit int) (OpenStoragePage, error) {
	showDir := true
	return c.OpenListPageWithOptions(ctx, token, OpenListOptions{
		CID:     cid,
		Offset:  offset,
		Limit:   limit,
		ShowDir: &showDir,
	})
}

// OpenListPageWithOptions lists one OpenAPI directory page without falling
// back to Cookie and only exposes parameters present in the local 115 OpenAPI
// snapshot.
func (c *Client) OpenListPageWithOptions(ctx context.Context, token string, opts OpenListOptions) (OpenStoragePage, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return OpenStoragePage{}, errors.New("OpenAPI access token is required")
	}
	if opts.CID < 0 {
		return OpenStoragePage{}, errors.New("目录 ID 不能为负数")
	}
	query, offset, limit := openListQuery(opts)
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/ufile/files", query, nil, bearerHeader(token))
	if err != nil {
		return OpenStoragePage{}, err
	}
	if err := checkResponse(resp); err != nil {
		return OpenStoragePage{}, err
	}
	return normalizeOpenStoragePage(resp, offset, limit), nil
}

func (c *Client) OpenSearch(ctx context.Context, token string, cid int64, keyword string, offset int, limit int) (OpenStoragePage, error) {
	return c.OpenSearchWithOptions(ctx, token, OpenSearchOptions{
		CID:     cid,
		Keyword: keyword,
		Offset:  offset,
		Limit:   limit,
	})
}

func (c *Client) OpenSearchWithOptions(ctx context.Context, token string, opts OpenSearchOptions) (OpenStoragePage, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return OpenStoragePage{}, errors.New("OpenAPI access token is required")
	}
	if strings.TrimSpace(opts.Keyword) == "" && strings.TrimSpace(opts.FileLabel) == "" {
		return OpenStoragePage{}, errors.New("搜索关键字或文件标签不能为空")
	}
	if opts.CID < 0 {
		return OpenStoragePage{}, errors.New("目录 ID 不能为负数")
	}
	query, offset, limit := openSearchQuery(opts)
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/ufile/search", query, nil, bearerHeader(token))
	if err != nil {
		return OpenStoragePage{}, err
	}
	if err := checkResponse(resp); err != nil {
		return OpenStoragePage{}, err
	}
	return normalizeOpenStoragePage(resp, offset, limit), nil
}

func openListQuery(opts OpenListOptions) (url.Values, int, int) {
	offset, limit := normalizeOpenListPageRange(opts.Offset, opts.Limit)
	query := url.Values{
		"cid":    {strconv.FormatInt(opts.CID, 10)},
		"limit":  {strconv.Itoa(limit)},
		"offset": {strconv.Itoa(offset)},
	}
	setIntValue(query, "type", opts.Type)
	setStringValue(query, "suffix", opts.Suffix)
	setBoolValue(query, "asc", opts.Asc)
	setStringValue(query, "o", opts.Order)
	if opts.CustomOrder != nil {
		query.Set("custom_order", strconv.Itoa(*opts.CustomOrder))
	} else if opts.Asc != nil || strings.TrimSpace(opts.Order) != "" {
		query.Set("custom_order", "2")
	}
	setBoolValue(query, "stdir", opts.StdIR)
	setBoolValue(query, "star", opts.Star)
	setBoolValue(query, "cur", opts.Cur)
	if opts.ShowDir == nil {
		query.Set("show_dir", "1")
	} else {
		setBoolValue(query, "show_dir", opts.ShowDir)
	}
	return query, offset, limit
}

func openSearchQuery(opts OpenSearchOptions) (url.Values, int, int) {
	offset, limit := normalizeOpenSearchPageRange(opts.Offset, opts.Limit)
	query := url.Values{
		"cid":    {strconv.FormatInt(opts.CID, 10)},
		"limit":  {strconv.Itoa(limit)},
		"offset": {strconv.Itoa(offset)},
	}
	setStringValue(query, "search_value", opts.Keyword)
	setStringValue(query, "file_label", opts.FileLabel)
	setStringValue(query, "gte_day", opts.GteDay)
	setStringValue(query, "lte_day", opts.LteDay)
	setIntValue(query, "fc", opts.FC)
	setIntValue(query, "type", opts.Type)
	setStringValue(query, "suffix", opts.Suffix)
	return query, offset, limit
}

func (c *Client) OpenCopy(ctx context.Context, token string, ids []int64, parentID int64) (map[string]any, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	resp, err := c.openStorageMutation(ctx, token, "/open/ufile/copy", url.Values{
		"file_id": {joinInt64(ids)},
		"pid":     {strconv.FormatInt(max(parentID, int64(0)), 10)},
	})
	if err == nil {
		c.clearOpenListCache()
	}
	return resp, err
}

func (c *Client) OpenMove(ctx context.Context, token string, ids []int64, parentID int64) (map[string]any, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	resp, err := c.openStorageMutation(ctx, token, "/open/ufile/move", url.Values{
		"file_ids": {joinInt64(ids)},
		"to_cid":   {strconv.FormatInt(max(parentID, int64(0)), 10)},
	})
	if err == nil {
		c.clearOpenListCache()
	}
	return resp, err
}

func (c *Client) OpenRename(ctx context.Context, token string, id int64, name string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if id <= 0 || name == "" {
		return nil, errors.New("文件 ID 和新名称不能为空")
	}
	resp, err := c.openStorageMutation(ctx, token, "/open/ufile/update", url.Values{
		"file_id":   {strconv.FormatInt(id, 10)},
		"file_name": {name},
	})
	if err == nil {
		c.clearOpenListCache()
	}
	return resp, err
}

func (c *Client) OpenStarSet(ctx context.Context, token string, ids []int64, starred bool) (map[string]any, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	star := "0"
	if starred {
		star = "1"
	}
	var lastResp map[string]any
	for _, id := range ids {
		resp, err := c.openStorageMutation(ctx, token, "/open/ufile/update", url.Values{
			"file_id": {strconv.FormatInt(id, 10)},
			"star":    {star},
		})
		if err != nil {
			return nil, err
		}
		lastResp = resp
	}
	c.clearOpenListCache()
	return lastResp, nil
}

func (c *Client) OpenDelete(ctx context.Context, token string, ids []int64) (map[string]any, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	resp, err := c.openStorageMutation(ctx, token, "/open/ufile/delete", url.Values{
		"file_ids": {joinInt64(ids)},
	})
	if err == nil {
		c.clearOpenListCache()
	}
	return resp, err
}

func (c *Client) openStorageMutation(ctx context.Context, token string, endpoint string, form url.Values) (map[string]any, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("OpenAPI access token is required")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+endpoint, nil, form, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func normalizeOpenListPageRange(offset int, limit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = openFileListLimit
	}
	if limit > openFileListLimit {
		limit = openFileListLimit
	}
	return offset, limit
}

func normalizeOpenSearchPageRange(offset int, limit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset >= openSearchWindowLimit {
		offset = openSearchWindowLimit - 1
	}
	if limit <= 0 {
		limit = 20
	}
	maxLimit := openSearchWindowLimit - offset
	if limit > maxLimit {
		limit = maxLimit
	}
	if limit <= 0 {
		limit = 1
	}
	return offset, limit
}

func normalizeOpenStoragePage(resp map[string]any, offset int, limit int) OpenStoragePage {
	page := OpenStoragePage{
		Offset: offset,
		Limit:  limit,
		Raw:    resp,
		Total:  int(firstInt64(resp, "count", "total")),
	}
	rawItems := firstList(resp, "data", "list", "items")
	if data, ok := resp["data"].(map[string]any); ok {
		if page.Total == 0 {
			page.Total = int(firstInt64(data, "count", "total"))
		}
		if items := firstList(data, "list", "data", "items"); len(items) > 0 {
			rawItems = items
		}
	}
	page.Items = make([]Entry, 0, len(rawItems))
	for _, raw := range rawItems {
		entry := normalizeRawEntry(raw)
		if entry.ID == 0 && entry.Pickcode == "" && entry.Name == "" {
			continue
		}
		page.Items = append(page.Items, entry)
	}
	return page
}
