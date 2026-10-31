package p115

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// WebStoragePage is a normalized single-page Cookie/webapi file listing or
// search result. Raw keeps the original upstream payload for fields Flowpan has
// not mapped yet.
type WebStoragePage struct {
	Items  []Entry        `json:"items"`
	Total  int            `json:"total"`
	Offset int            `json:"offset"`
	Limit  int            `json:"limit"`
	Raw    map[string]any `json:"raw,omitempty"`
}

// WebListOptions maps to p115client fs_files(webapi) and keeps Extra for new
// upstream filters that do not need a Flowpan code change.
type WebListOptions struct {
	CID            int64             `json:"cid,omitempty"`
	Offset         int               `json:"offset,omitempty"`
	Limit          int               `json:"limit,omitempty"`
	Aid            int               `json:"aid,omitempty"`
	Order          string            `json:"order,omitempty"`
	Fields         string            `json:"fields,omitempty"`
	Suffix         string            `json:"suffix,omitempty"`
	Source         string            `json:"source,omitempty"`
	LastUTime      string            `json:"last_utime,omitempty"`
	MinSize        int64             `json:"min_size,omitempty"`
	MaxSize        int64             `json:"max_size,omitempty"`
	Type           int               `json:"type,omitempty"`
	SuffixType     int               `json:"suffix_type,omitempty"`
	Asc            *bool             `json:"asc,omitempty"`
	CountFolders   *bool             `json:"count_folders,omitempty"`
	Cur            *bool             `json:"cur,omitempty"`
	CustomOrder    *int              `json:"custom_order,omitempty"`
	FCMix          *bool             `json:"fc_mix,omitempty"`
	Hidden         *bool             `json:"hidden,omitempty"`
	IsQ            *bool             `json:"is_q,omitempty"`
	IsShare        *bool             `json:"is_share,omitempty"`
	NatSort        *bool             `json:"natsort,omitempty"`
	NF             *bool             `json:"nf,omitempty"`
	RecordOpenTime *bool             `json:"record_open_time,omitempty"`
	ShowDir        *bool             `json:"show_dir,omitempty"`
	Snap           *bool             `json:"snap,omitempty"`
	Star           *bool             `json:"star,omitempty"`
	StdIR          *bool             `json:"stdir,omitempty"`
	Extra          map[string]string `json:"extra,omitempty"`
}

// WebSearchOptions maps to p115client fs_search(webapi).
type WebSearchOptions struct {
	Keyword      string            `json:"keyword,omitempty"`
	CID          int64             `json:"cid,omitempty"`
	Offset       int               `json:"offset,omitempty"`
	Limit        int               `json:"limit,omitempty"`
	Aid          int               `json:"aid,omitempty"`
	Order        string            `json:"order,omitempty"`
	Date         string            `json:"date,omitempty"`
	Distance     string            `json:"distance,omitempty"`
	GteDay       string            `json:"gte_day,omitempty"`
	LteDay       string            `json:"lte_day,omitempty"`
	Location     string            `json:"location,omitempty"`
	QID          string            `json:"qid,omitempty"`
	RespVer      string            `json:"resp_ver,omitempty"`
	Source       string            `json:"source,omitempty"`
	Suffix       string            `json:"suffix,omitempty"`
	FC           int               `json:"fc,omitempty"`
	Type         int               `json:"type,omitempty"`
	Asc          *bool             `json:"asc,omitempty"`
	CountFolders *bool             `json:"count_folders,omitempty"`
	FCMix        *bool             `json:"fc_mix,omitempty"`
	NatSort      *bool             `json:"natsort,omitempty"`
	NF           *bool             `json:"nf,omitempty"`
	ShowDir      *bool             `json:"show_dir,omitempty"`
	Star         *bool             `json:"star,omitempty"`
	StdIR        *bool             `json:"stdir,omitempty"`
	Extra        map[string]string `json:"extra,omitempty"`
}

func (c *Client) WebListPageWithOptions(ctx context.Context, opts WebListOptions) (WebStoragePage, error) {
	if opts.CID < 0 {
		return WebStoragePage{}, errors.New("目录 ID 不能为负数")
	}
	query := webListQuery(opts)
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/files", query, nil, nil)
	if err != nil {
		return WebStoragePage{}, err
	}
	if err := checkResponse(resp); err != nil {
		return WebStoragePage{}, err
	}
	return normalizeWebStoragePage(resp, intQueryDefault(query, "offset", 0), intQueryDefault(query, "limit", defaultListLimit)), nil
}

func (c *Client) WebSearch(ctx context.Context, opts WebSearchOptions) (WebStoragePage, error) {
	if opts.CID < 0 {
		return WebStoragePage{}, errors.New("目录 ID 不能为负数")
	}
	query := webSearchQuery(opts)
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/files/search", query, nil, nil)
	if err != nil {
		return WebStoragePage{}, err
	}
	if err := checkResponse(resp); err != nil {
		return WebStoragePage{}, err
	}
	return normalizeWebStoragePage(resp, intQueryDefault(query, "offset", 0), intQueryDefault(query, "limit", 32)), nil
}

func (c *Client) WebCopy(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	form := idForm("fid", ids)
	form.Set("pid", strconv.FormatInt(max(parentID, int64(0)), 10))
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/files/copy", nil, form, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	c.clearCookieListCache()
	return resp, nil
}

func (c *Client) WebStarSet(ctx context.Context, ids []int64, starred bool) (map[string]any, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	star := "0"
	if starred {
		star = "1"
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/files/star", nil, url.Values{
		"file_id": {joinInt64(ids)},
		"star":    {star},
	}, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	c.clearCookieListCache()
	return resp, nil
}

func webListQuery(opts WebListOptions) url.Values {
	if opts.Limit <= 0 {
		opts.Limit = defaultListLimit
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	if opts.Aid <= 0 {
		opts.Aid = 1
	}
	query := url.Values{
		"aid":              {strconv.Itoa(opts.Aid)},
		"cid":              {strconv.FormatInt(opts.CID, 10)},
		"count_folders":    {"1"},
		"limit":            {strconv.Itoa(opts.Limit)},
		"offset":           {strconv.Itoa(opts.Offset)},
		"record_open_time": {"1"},
		"show_dir":         {"1"},
	}
	setStringValue(query, "o", opts.Order)
	setStringValue(query, "fields", opts.Fields)
	setStringValue(query, "suffix", opts.Suffix)
	setStringValue(query, "source", opts.Source)
	setStringValue(query, "last_utime", opts.LastUTime)
	setInt64Value(query, "min_size", opts.MinSize)
	setInt64Value(query, "max_size", opts.MaxSize)
	setIntValue(query, "type", opts.Type)
	setIntValue(query, "suffix_type", opts.SuffixType)
	setBoolValue(query, "asc", opts.Asc)
	setBoolValue(query, "count_folders", opts.CountFolders)
	setBoolValue(query, "cur", opts.Cur)
	if opts.CustomOrder != nil {
		query.Set("custom_order", strconv.Itoa(*opts.CustomOrder))
	}
	setBoolValue(query, "fc_mix", opts.FCMix)
	setBoolValue(query, "hidden", opts.Hidden)
	setBoolValue(query, "is_q", opts.IsQ)
	setBoolValue(query, "is_share", opts.IsShare)
	setBoolValue(query, "natsort", opts.NatSort)
	setBoolValue(query, "nf", opts.NF)
	setBoolValue(query, "record_open_time", opts.RecordOpenTime)
	setBoolValue(query, "show_dir", opts.ShowDir)
	setBoolValue(query, "snap", opts.Snap)
	setBoolValue(query, "star", opts.Star)
	setBoolValue(query, "stdir", opts.StdIR)
	for key, value := range opts.Extra {
		key = strings.TrimSpace(key)
		if key != "" {
			query.Set(key, value)
		}
	}
	if opts.CustomOrder == nil && (query.Has("asc") || query.Has("fc_mix") || query.Has("o")) {
		query.Set("custom_order", "2")
	}
	return query
}

func webSearchQuery(opts WebSearchOptions) url.Values {
	if opts.Limit <= 0 {
		opts.Limit = 32
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	if opts.Aid <= 0 {
		opts.Aid = 1
	}
	query := url.Values{
		"aid":          {strconv.Itoa(opts.Aid)},
		"cid":          {strconv.FormatInt(opts.CID, 10)},
		"limit":        {strconv.Itoa(opts.Limit)},
		"offset":       {strconv.Itoa(opts.Offset)},
		"search_value": {strings.TrimSpace(opts.Keyword)},
		"show_dir":     {"1"},
	}
	if strings.TrimSpace(opts.Keyword) == "" {
		query.Set("search_value", ".")
	}
	setStringValue(query, "o", opts.Order)
	setStringValue(query, "date", opts.Date)
	setStringValue(query, "distance", opts.Distance)
	setStringValue(query, "gte_day", opts.GteDay)
	setStringValue(query, "lte_day", opts.LteDay)
	setStringValue(query, "location", opts.Location)
	setStringValue(query, "qid", opts.QID)
	setStringValue(query, "resp_ver", opts.RespVer)
	setStringValue(query, "source", opts.Source)
	setStringValue(query, "suffix", opts.Suffix)
	setIntValue(query, "fc", opts.FC)
	setIntValue(query, "type", opts.Type)
	setBoolValue(query, "asc", opts.Asc)
	setBoolValue(query, "count_folders", opts.CountFolders)
	setBoolValue(query, "fc_mix", opts.FCMix)
	setBoolValue(query, "natsort", opts.NatSort)
	setBoolValue(query, "nf", opts.NF)
	setBoolValue(query, "show_dir", opts.ShowDir)
	setBoolValue(query, "star", opts.Star)
	setBoolValue(query, "stdir", opts.StdIR)
	for key, value := range opts.Extra {
		key = strings.TrimSpace(key)
		if key != "" {
			query.Set(key, value)
		}
	}
	return query
}

func normalizeWebStoragePage(resp map[string]any, offset int, limit int) WebStoragePage {
	page := WebStoragePage{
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

func (c *Client) webGetChecked(ctx context.Context, endpoint string, query url.Values) (map[string]any, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+endpoint, query, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) webPostChecked(ctx context.Context, endpoint string, form url.Values) (map[string]any, error) {
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+endpoint, nil, form, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func setStringValue(values url.Values, key string, value string) {
	value = strings.TrimSpace(value)
	if value != "" {
		values.Set(key, value)
	}
}

func setIntValue(values url.Values, key string, value int) {
	if value != 0 {
		values.Set(key, strconv.Itoa(value))
	}
}

func setInt64Value(values url.Values, key string, value int64) {
	if value != 0 {
		values.Set(key, strconv.FormatInt(value, 10))
	}
}

func setBoolValue(values url.Values, key string, value *bool) {
	if value == nil {
		return
	}
	if *value {
		values.Set(key, "1")
	} else {
		values.Set(key, "0")
	}
}

func intQueryDefault(values url.Values, key string, fallback int) int {
	raw := values.Get(key)
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return parsed
}
