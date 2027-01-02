package wopan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// QueryUser binds the account to the server UID, not a token hash or a label.
// Protocol reference: OpenListTeam/wopan-sdk-go api-user.go AppQueryUser.
func (c *Client) QueryUser(ctx context.Context) (id, name string, err error) {
	token, _ := c.Tokens()
	data, err := c.dispatcher(ctx, "api-user", "AppQueryUser", map[string]any{"accessToken": token, "clientSecret": c.cfg.SecretKey}, true)
	if err != nil {
		return "", "", err
	}
	var v struct {
		ID   string `json:"userId"`
		Name string `json:"userName"`
	}
	if err = json.Unmarshal(data, &v); err != nil {
		return "", "", err
	}
	if v.ID == "" {
		return "", "", errors.New("联通云盘未返回账号标识")
	}
	return v.ID, v.Name, nil
}

var ErrIncompletePage = errors.New("联通云盘目录返回不完整")

type directoryPage struct {
	items    []Entry
	more     bool
	explicit bool
	null     bool
}

// ListPage makes exactly one provider listing call. No recursive traversal and
// no automatic all-page aggregation at the ABI boundary.
func (c *Client) ListPage(ctx context.Context, parent string, page, size, sort int) ([]Entry, bool, error) {
	p, err := c.listPage(ctx, parent, page, size, sort)
	return p.items, p.more, err
}

// Before a new write, require an explicit array even when the folder is
// empty. Ordinary browsing also supports the provider's null empty folder.
func (c *Client) ListPageForUpload(ctx context.Context, parent string, page, size, sort int) ([]Entry, bool, error) {
	p, err := c.listPage(ctx, parent, page, size, sort)
	if p.null {
		return nil, false, ErrIncompletePage
	}
	return p.items, p.more, err
}

// A null first page is a valid empty folder for browsing. Before reporting
// a missing directory, query it again and require explicit pagination.
func (c *Client) ListPageForDirectoryStat(ctx context.Context, parent string, page, size, sort int) (items []Entry, more, explicit bool, err error) {
	p, err := c.listPage(ctx, parent, page, size, sort)
	if p.null {
		p, err = c.listPage(ctx, parent, page, size, sort)
	}
	return p.items, p.more, p.explicit, err
}

func (c *Client) listPage(ctx context.Context, parent string, page, size, sort int) (directoryPage, error) {
	if page < 0 || size < 1 || size > 500 {
		return directoryPage{}, errors.New("联通云盘分页参数无效")
	}
	raw, err := c.dispatcher(ctx, "wohome", "QueryAllFiles", map[string]any{"spaceType": SpacePersonal, "parentDirectoryId": parent, "pageNum": page, "pageSize": size, "sortRule": sort, "deviceNo": c.DeviceNo()}, true)
	if err != nil {
		return directoryPage{}, err
	}
	entries, more, err := c.parseFiles(raw, parent)
	if err != nil {
		return directoryPage{}, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields["files"]) == 0 || string(fields["hasNext"]) == "null" ||
		(string(fields["files"]) == "null" && (page != 0 || string(fields["hasNext"]) != "false")) {
		return directoryPage{}, ErrIncompletePage
	}
	_, explicit := fields["hasNext"]
	if !explicit {
		more = len(entries) == size
	}
	return directoryPage{items: entries, more: more, explicit: explicit, null: string(fields["files"]) == "null"}, nil
}

// ErrQuickDeclined is a *candidate* for ordinary upload after checking the
// destination. A 1009 with conflicting or unfamiliar result data stays an error.
var ErrQuickDeclined = &APIError{Code: "1009", Desc: "秒传请求未成功"}

func quickDeclinedWithoutReceipt(envelope, raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(envelope, &fields) != nil {
		return false
	}
	for key := range fields {
		if key != "meta" && key != "result" {
			return false
		}
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(fields["meta"], &meta) != nil {
		return false
	}
	for key := range meta {
		switch strings.ToLower(key) {
		case "fid", "fileid", "wcfileid", "hasfile", "success":
			return false
		}
	}
	switch string(raw) {
	case "", "null", "false", "0":
		return true
	}
	fields = nil
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	for key, value := range fields {
		switch key {
		case "hasFile":
			if hit, err := parseQuickTransferHasFile(value); err != nil || hit {
				return false
			}
		case "fid", "fileId", "wcFileId":
			if string(value) != `""` && string(value) != "null" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// QuickTransfer preserves an unknown receipt as an error; a timed-out quick
// transfer is not permission to create another file via a full upload.
func (c *Client) QuickTransfer(ctx context.Context, sha, name, parent string, size int64, batch string) (string, bool, error) {
	b, _ := json.Marshal(map[string]any{"sha256": sha, "fileSize": size, "fileName": name, "fileType": fileTypeOf(name), "batchNo": batch, "spaceType": SpacePersonal, "directoryId": parent, "fileModificationTime": time.Now().UnixMilli()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, quickTransferAPI, bytes.NewReader(b))
	if err != nil {
		return "", false, err
	}
	token, _ := c.Tokens()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.cfg.UserAgent)
	req.Header.Set("access-token", token)
	req.Header.Set("X-YP-Access-Token", token)
	res, err := c.http.Do(req)
	if err != nil {
		return "", false, errors.New("联通云盘秒传回执未确认，请检查远端后重试")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", false, &HTTPStatusError{StatusCode: res.StatusCode, Message: fmt.Sprintf("联通云盘秒传返回 HTTP %d", res.StatusCode)}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(raw) > 65536 {
		return "", false, errors.New("联通云盘秒传回执无效")
	}
	fid, hit, err := parseQuickTransferReceipt(raw)
	if err != nil {
		return "", false, err
	}
	return fid, hit, nil
}

func parseQuickTransferReceipt(raw []byte) (string, bool, error) {
	var v struct {
		Meta struct {
			Code string `json:"code"`
		} `json:"meta"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Meta.Code == "" {
		return "", false, errors.New("联通云盘秒传回执无效")
	}
	if v.Meta.Code == "2001" {
		return "", false, &APIError{Code: v.Meta.Code, Desc: "云盘容量不足"}
	}
	if v.Meta.Code == "1009" && quickDeclinedWithoutReceipt(raw, v.Result) {
		return "", false, ErrQuickDeclined
	}
	if v.Meta.Code != "0000" {
		return "", false, &APIError{Code: v.Meta.Code, Desc: "秒传请求未成功"}
	}
	var result struct {
		HasFile  json.RawMessage `json:"hasFile"`
		FID      string          `json:"fid"`
		FileID   string          `json:"fileId"`
		WCFileID string          `json:"wcFileId"`
	}
	if json.Unmarshal(v.Result, &result) != nil {
		return "", false, errors.New("联通云盘秒传回执无效")
	}
	hit, err := parseQuickTransferHasFile(result.HasFile)
	if err != nil {
		return "", false, errors.New("联通云盘秒传回执无效")
	}
	if !hit {
		return "", false, nil
	}
	fid := result.FID
	if fid == "" {
		fid = result.FileID
	}
	if fid == "" {
		fid = result.WCFileID
	}
	if fid == "" {
		return "", false, errors.New("联通云盘秒传已命中，未返回文件标识，请检查远端")
	}
	return fid, true, nil
}

func parseQuickTransferHasFile(raw json.RawMessage) (bool, error) {
	value := strings.TrimSpace(string(raw))
	switch strings.ToLower(value) {
	case "true", `"true"`, "1", `"1"`:
		return true, nil
	case "false", `"false"`, "0", `"0"`:
		return false, nil
	}
	return false, errors.New("unexpected hasFile value")
}

// UploadInfo prepares the encrypted metadata. File bytes are streamed by the
// host, not opened, buffered, base64-encoded or uploaded inside WASM.
func (c *Client) UploadInfo(name, parent, batch string, size int64) (string, error) {
	token, _ := c.Tokens()
	// Match the desktop client's upload2C contract exactly. Extra fields such
	// as deviceNo/clientType are accepted by fixtures but cause some upload
	// gateways to reject the encrypted metadata with HTTP 500.
	b, _ := json.Marshal(map[string]any{"spaceType": SpacePersonal, "directoryId": parent, "batchNo": batch, "fileName": name, "fileSize": size, "fileType": fileTypeOf(name)})
	return aesEncrypt(string(b), token)
}
