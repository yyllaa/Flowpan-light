package p115

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type ShareSnapPage struct {
	Items     []Entry `json:"items"`
	Total     int     `json:"total"`
	Offset    int     `json:"offset"`
	Limit     int     `json:"limit"`
	ShareName string  `json:"share_name,omitempty"`
}

type ShareSearchPage struct {
	Items  []Entry `json:"items"`
	Total  int     `json:"total"`
	Offset int     `json:"offset"`
	Limit  int     `json:"limit"`
}

func (c *Client) ShareSnapPage(ctx context.Context, share ShareInfo, cid int64, offset int, limit int) (ShareSnapPage, error) {
	if strings.TrimSpace(share.Code) == "" {
		return ShareSnapPage{}, errors.New("share_code 不能为空")
	}
	if limit <= 0 {
		limit = defaultListLimit
	}
	if offset < 0 {
		offset = 0
	}
	query := url.Values{
		"share_code":   {strings.TrimSpace(share.Code)},
		"receive_code": {strings.TrimSpace(share.ReceiveCode)},
		"cid":          {strconv.FormatInt(max(cid, int64(0)), 10)},
		"limit":        {strconv.Itoa(limit)},
		"offset":       {strconv.Itoa(offset)},
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/share/snap", query, nil, nil)
	if err != nil {
		return ShareSnapPage{}, err
	}
	if err := checkResponse(resp); err != nil {
		return ShareSnapPage{}, err
	}
	rawItems := firstList(resp, "data", "list")
	total := int(firstInt64(resp, "count", "total"))
	if data, ok := resp["data"].(map[string]any); ok {
		if total == 0 {
			total = int(firstInt64(data, "count", "total"))
		}
		if items := firstList(data, "list", "data", "items"); len(items) > 0 {
			rawItems = items
		}
	}
	items := make([]Entry, 0, len(rawItems))
	for _, raw := range rawItems {
		entry := normalizeRawEntry(raw)
		if entry.ID <= 0 {
			continue
		}
		items = append(items, entry)
	}
	return ShareSnapPage{
		Items:     items,
		Total:     total,
		Offset:    offset,
		Limit:     limit,
		ShareName: firstDeepString(resp, "share_title", "share_name", "receive_title", "file_name", "fn", "n"),
	}, nil
}

func (c *Client) ShareSearchPage(ctx context.Context, share ShareInfo, cid int64, offset int, limit int, searchValue string, fileType int, suffix string) (ShareSearchPage, error) {
	if strings.TrimSpace(share.Code) == "" {
		return ShareSearchPage{}, errors.New("share_code 不能为空")
	}
	if limit <= 0 {
		limit = defaultListLimit
	}
	if offset < 0 {
		offset = 0
	}
	searchValue = strings.TrimSpace(searchValue)
	if searchValue == "" {
		searchValue = "."
	}
	query := url.Values{
		"share_code":   {strings.TrimSpace(share.Code)},
		"receive_code": {strings.TrimSpace(share.ReceiveCode)},
		"cid":          {strconv.FormatInt(max(cid, int64(0)), 10)},
		"limit":        {strconv.Itoa(limit)},
		"offset":       {strconv.Itoa(offset)},
		"search_value": {searchValue},
	}
	if fileType > 0 {
		query.Set("type", strconv.Itoa(fileType))
	}
	if suffix = strings.Trim(strings.ToLower(strings.TrimSpace(suffix)), "."); suffix != "" {
		query.Set("suffix", suffix)
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/share/search", query, nil, nil)
	if err != nil {
		return ShareSearchPage{}, err
	}
	if err := checkResponse(resp); err != nil {
		return ShareSearchPage{}, err
	}
	rawItems := firstList(resp, "data", "list")
	total := int(firstInt64(resp, "count", "total"))
	if data, ok := resp["data"].(map[string]any); ok {
		if total == 0 {
			total = int(firstInt64(data, "count", "total"))
		}
		if items := firstList(data, "list", "data", "items"); len(items) > 0 {
			rawItems = items
		}
	}
	items := make([]Entry, 0, len(rawItems))
	for _, raw := range rawItems {
		entry := normalizeRawEntry(raw)
		if entry.ID <= 0 {
			continue
		}
		items = append(items, entry)
	}
	return ShareSearchPage{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func (c *Client) ShareSnapAll(ctx context.Context, share ShareInfo, cid int64) ([]Entry, string, error) {
	offset := 0
	limit := defaultListLimit
	var all []Entry
	var shareName string
	for {
		page, err := c.ShareSnapPage(ctx, share, cid, offset, limit)
		if err != nil {
			return nil, "", err
		}
		if shareName == "" {
			shareName = page.ShareName
		}
		all = append(all, page.Items...)
		if len(page.Items) < limit {
			break
		}
		if page.Total > 0 && offset+len(page.Items) >= page.Total {
			break
		}
		offset += len(page.Items)
	}
	return all, shareName, nil
}

func (c *Client) ShareReceiveMany(ctx context.Context, share ShareInfo, shareFileIDs []int64, targetCID int64) error {
	if strings.TrimSpace(share.Code) == "" {
		return errors.New("share_code 不能为空")
	}
	ids := uniquePositiveIDs(shareFileIDs)
	if len(ids) == 0 {
		return errors.New("分享文件 ID 不能为空")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/share/receive", nil, url.Values{
		"share_code":   {strings.TrimSpace(share.Code)},
		"receive_code": {strings.TrimSpace(share.ReceiveCode)},
		"file_id":      {joinInt64(ids)},
		"cid":          {strconv.FormatInt(max(targetCID, int64(0)), 10)},
		"is_check":     {"0"},
	}, nil)
	if err != nil {
		return err
	}
	return checkResponse(resp)
}
