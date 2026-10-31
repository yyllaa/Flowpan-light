package p115

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	pointsBaseURL        = "https://points.115.com"
	cloudDownloadBaseURL = "https://clouddownload.115.com"
	lixianBaseURL        = "https://lixian.115.com"
	cookieOfflineAppVer  = "36.2.28"
)

type OfflineTask struct {
	InfoHash      string         `json:"info_hash"`
	Name          string         `json:"name"`
	Status        string         `json:"status"`
	DisplayStatus string         `json:"display_status,omitempty"`
	StatusText    string         `json:"status_text,omitempty"`
	Percent       string         `json:"percent,omitempty"`
	ParentID      int64          `json:"parent_id,omitempty"`
	FileID        string         `json:"file_id,omitempty"`
	Pickcode      string         `json:"pick_code,omitempty"`
	Size          int64          `json:"size,omitempty"`
	AddTime       int64          `json:"add_time,omitempty"`
	Raw           map[string]any `json:"raw,omitempty"`
}

type OfflineTaskListResult struct {
	Tasks []OfflineTask  `json:"tasks"`
	Total int            `json:"total"`
	Page  int            `json:"page"`
	Raw   map[string]any `json:"raw,omitempty"`
}

type OpenOfflineTorrentOptions struct {
	TorrentSHA1 string `json:"torrent_sha1"`
	Pickcode    string `json:"pick_code"`
}

type OpenOfflineAddBTOptions struct {
	InfoHash    string `json:"info_hash"`
	Wanted      string `json:"wanted"`
	SavePath    string `json:"save_path"`
	TorrentSHA1 string `json:"torrent_sha1"`
	Pickcode    string `json:"pick_code"`
	ParentID    int64  `json:"wp_path_id,omitempty"`
}

type WebOfflineAddBTOptions struct {
	InfoHash string `json:"info_hash"`
	Wanted   string `json:"wanted,omitempty"`
	SavePath string `json:"savepath,omitempty"`
	ParentID int64  `json:"wp_path_id,omitempty"`
}

func (c *Client) OpenOfflineQuota(ctx context.Context, token string) (map[string]any, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/offline/get_quota_info", nil, nil, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenOfflineTaskList(ctx context.Context, token string, page int) (OfflineTaskListResult, error) {
	if page <= 0 {
		page = 1
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/offline/get_task_list", url.Values{
		"page": {strconv.Itoa(page)},
	}, nil, bearerHeader(token))
	if err != nil {
		return OfflineTaskListResult{}, err
	}
	if err := checkResponse(resp); err != nil {
		return OfflineTaskListResult{}, err
	}
	return normalizeOfflineTaskList(resp, page), nil
}

func (c *Client) OpenOfflineTorrent(ctx context.Context, token string, options OpenOfflineTorrentOptions) (map[string]any, error) {
	torrentSHA1 := strings.TrimSpace(options.TorrentSHA1)
	pickcode := strings.TrimSpace(options.Pickcode)
	if torrentSHA1 == "" || pickcode == "" {
		return nil, errors.New("torrent_sha1 和 pick_code 不能为空")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/offline/torrent", nil, url.Values{
		"torrent_sha1": {torrentSHA1},
		"pick_code":    {pickcode},
	}, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenOfflineAddBT(ctx context.Context, token string, options OpenOfflineAddBTOptions) (map[string]any, error) {
	infoHash := strings.TrimSpace(options.InfoHash)
	wanted := strings.TrimSpace(options.Wanted)
	savePath := strings.TrimSpace(options.SavePath)
	torrentSHA1 := strings.TrimSpace(options.TorrentSHA1)
	pickcode := strings.TrimSpace(options.Pickcode)
	if infoHash == "" || wanted == "" || savePath == "" || torrentSHA1 == "" || pickcode == "" {
		return nil, errors.New("info_hash、wanted、save_path、torrent_sha1 和 pick_code 不能为空")
	}
	form := url.Values{
		"info_hash":    {infoHash},
		"wanted":       {wanted},
		"save_path":    {savePath},
		"torrent_sha1": {torrentSHA1},
		"pick_code":    {pickcode},
	}
	if options.ParentID > 0 {
		form.Set("wp_path_id", strconv.FormatInt(options.ParentID, 10))
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/offline/add_task_bt", nil, form, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenOfflineAddURLs(ctx context.Context, token string, links []string, parentID int64) (map[string]any, error) {
	if len(cleanLinks(links)) == 0 {
		return nil, errors.New("离线链接不能为空")
	}
	form := url.Values{"urls": {strings.Join(cleanLinks(links), "\n")}}
	if parentID > 0 {
		form.Set("wp_path_id", strconv.FormatInt(parentID, 10))
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/offline/add_task_urls", nil, form, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineAddURLs(ctx context.Context, links []string, parentID int64) (map[string]any, error) {
	links = cleanLinks(links)
	if len(links) == 0 {
		return nil, errors.New("离线链接不能为空")
	}
	form := url.Values{"ac": {"add_task_urls"}}
	for index, link := range links {
		form.Set("url["+strconv.Itoa(index)+"]", link)
	}
	if parentID > 0 {
		form.Set("wp_path_id", strconv.FormatInt(parentID, 10))
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, lixianBaseURL+"/web/lixian/", nil, form, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineTorrent(ctx context.Context, sha1 string) (map[string]any, error) {
	sha1 = strings.TrimSpace(sha1)
	if sha1 == "" {
		return nil, errors.New("种子 SHA1 不能为空")
	}
	resp, err := c.requestJSONMaybeEncrypted(ctx, http.MethodGet, cloudDownloadBaseURL+"/web/", url.Values{
		"ac":      {"torrent"},
		"sha1":    {sha1},
		"app_ver": {cookieOfflineAppVer},
	}, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineAddBT(ctx context.Context, options WebOfflineAddBTOptions) (map[string]any, error) {
	infoHash := strings.TrimSpace(options.InfoHash)
	if infoHash == "" {
		return nil, errors.New("种子 info_hash 不能为空")
	}
	payload := map[string]string{
		"ac":        "add_task_bt",
		"app_ver":   cookieOfflineAppVer,
		"info_hash": infoHash,
	}
	if wanted := strings.TrimSpace(options.Wanted); wanted != "" {
		payload["wanted"] = wanted
	}
	if savePath := strings.TrimSpace(options.SavePath); savePath != "" {
		payload["savepath"] = savePath
	}
	if options.ParentID > 0 {
		payload["wp_path_id"] = strconv.FormatInt(options.ParentID, 10)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	resp, err := c.requestJSONMaybeEncrypted(ctx, http.MethodPost, cloudDownloadBaseURL+"/lixianssp/", nil, url.Values{
		"data": {rsaEncrypt115(body)},
	}, map[string]string{
		"User-Agent": cookieOfflineUserAgent(),
	})
	if err != nil {
		return nil, err
	}
	decodeCookieOfflineData(resp)
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineQuota(ctx context.Context) (map[string]any, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, cloudDownloadBaseURL+"/", url.Values{
		"ac": {"get_quota_info"},
	}, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineQuotaPackageInfo(ctx context.Context) (map[string]any, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, cloudDownloadBaseURL+"/", url.Values{
		"ac": {"get_quota_package_info"},
	}, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineTaskList(ctx context.Context, page int) (OfflineTaskListResult, error) {
	if page <= 0 {
		page = 1
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, lixianBaseURL+"/web/lixian/", url.Values{
		"ac":        {"task_lists"},
		"page":      {strconv.Itoa(page)},
		"page_size": {"30"},
	}, nil, nil)
	if err != nil {
		return OfflineTaskListResult{}, err
	}
	if err := checkResponse(resp); err != nil {
		return OfflineTaskListResult{}, err
	}
	return normalizeOfflineTaskList(resp, page), nil
}

func (c *Client) OpenOfflineDeleteTask(ctx context.Context, token string, infoHash string, deleteSource bool) (map[string]any, error) {
	infoHash = strings.TrimSpace(infoHash)
	if infoHash == "" {
		return nil, errors.New("任务 info_hash 不能为空")
	}
	form := url.Values{"info_hash": {infoHash}}
	if deleteSource {
		form.Set("del_source_file", "1")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/offline/del_task", nil, form, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineDeleteTask(ctx context.Context, infoHash string, deleteSource bool) (map[string]any, error) {
	infoHash = strings.TrimSpace(infoHash)
	if infoHash == "" {
		return nil, errors.New("任务 info_hash 不能为空")
	}
	form := url.Values{
		"ac":      {"task_del"},
		"hash[0]": {infoHash},
	}
	if deleteSource {
		form.Set("flag", "1")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, lixianBaseURL+"/web/lixian/", nil, form, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenOfflineClearTasks(ctx context.Context, token string, flag int) (map[string]any, error) {
	if flag < 0 || flag > 5 {
		flag = 0
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/offline/clear_task", nil, url.Values{
		"flag": {strconv.Itoa(flag)},
	}, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebOfflineClearTasks(ctx context.Context, flag int) (map[string]any, error) {
	if flag < 0 || flag > 5 {
		flag = 0
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, lixianBaseURL+"/web/lixian/", nil, url.Values{
		"ac":   {"task_clear"},
		"flag": {strconv.Itoa(flag)},
	}, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) PointsBalance(ctx context.Context) (map[string]any, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, pointsBaseURL+"/api/1.0/web/1.0/user/balance", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

const (
	webMoveBatchSize        = 100
	webBatchRenameBatchSize = 100
)

func (c *Client) PointsTransaction(ctx context.Context, start int, limit int) (map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 32
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, pointsBaseURL+"/api/1.0/web/1.0/user/transaction", url.Values{
		"start": {strconv.Itoa(max(start, 0))},
		"limit": {strconv.Itoa(limit)},
	}, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebMove(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	var lastResp map[string]any
	for start := 0; start < len(ids); start += webMoveBatchSize {
		end := start + webMoveBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		form := idForm("fid", ids[start:end])
		form.Set("pid", strconv.FormatInt(max(parentID, int64(0)), 10))
		resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/files/move", nil, form, nil)
		if err != nil {
			return nil, err
		}
		if err := checkResponse(resp); err != nil {
			return nil, err
		}
		lastResp = resp
	}
	c.clearCookieListCache()
	c.clearCookieDirIDCache()
	return lastResp, nil
}

func (c *Client) WebDelete(ctx context.Context, ids []int64) (map[string]any, error) {
	cleaned := uniquePositiveIDs(ids)
	if len(cleaned) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/rb/delete", nil, idForm("fid", cleaned), nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	c.clearCookieListCache()
	c.clearCookieDirIDCache()
	return resp, nil
}

func (c *Client) AppDelete(ctx context.Context, device string, ids []int64) (map[string]any, error) {
	cleaned := uniquePositiveIDs(ids)
	if len(cleaned) == 0 {
		return nil, errors.New("文件 ID 不能为空")
	}
	userID := UserIDFromCookieString(c.SaveCookieString())
	if userID == 0 {
		return nil, errors.New("115 Cookie 缺少 UID")
	}
	endpoints, err := appAPIEndpointCandidatesForDevice(device)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"file_ids": {joinInt64s(cleaned, ",")},
		"user_id":  {strconv.FormatInt(userID, 10)},
	}
	var lastErr error
	for index, endpoint := range endpoints {
		resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/"+endpoint.App+"/rb/delete", nil, form, endpoint.Headers)
		if err == nil {
			if err = checkResponse(resp); err == nil {
				c.clearCookieListCache()
				c.clearCookieDirIDCache()
				return resp, nil
			}
		}
		lastErr = err
		if !shouldRetryAppAPIEndpoint(err, index, len(endpoints)) {
			return nil, err
		}
		c.log("[115][app-api] delete failed device=%s app=%s ids=%d err=%v; retry app=%s", NormalizeLoginDevice(device), endpoint.App, len(cleaned), err, endpoints[index+1].App)
	}
	return nil, lastErr
}

func (c *Client) AppMkdir(ctx context.Context, device string, parentID int64, name string) (Entry, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Entry{}, errors.New("目录名不能为空")
	}
	userID := UserIDFromCookieString(c.SaveCookieString())
	if userID == 0 {
		return Entry{}, errors.New("115 Cookie 缺少 UID")
	}
	endpoints, err := appAPIEndpointCandidatesForDevice(device)
	if err != nil {
		return Entry{}, err
	}
	form := url.Values{
		"aid":     {"1"},
		"pid":     {strconv.FormatInt(max(parentID, int64(0)), 10)},
		"user_id": {strconv.FormatInt(userID, 10)},
		"name":    {name},
	}
	var lastErr error
	for index, endpoint := range endpoints {
		resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/"+endpoint.App+"/folder/update", nil, form, endpoint.Headers)
		if err == nil {
			if err = checkResponse(resp); err == nil {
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
		}
		lastErr = err
		if !shouldRetryAppAPIEndpoint(err, index, len(endpoints)) {
			return Entry{}, err
		}
		c.log("[115][app-api] mkdir failed device=%s app=%s parent=%d err=%v; retry app=%s", NormalizeLoginDevice(device), endpoint.App, parentID, err, endpoints[index+1].App)
	}
	return Entry{}, lastErr
}

func joinInt64s(values []int64, sep string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, strconv.FormatInt(value, 10))
	}
	return strings.Join(parts, sep)
}

func (c *Client) WebRename(ctx context.Context, id int64, name string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if id <= 0 || name == "" {
		return nil, errors.New("文件 ID 和新名称不能为空")
	}
	return c.WebBatchRename(ctx, map[int64]string{id: name})
}

func (c *Client) AppRename(ctx context.Context, device string, id int64, name string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if id <= 0 || name == "" {
		return nil, errors.New("文件 ID 和新名称不能为空")
	}
	endpoints, err := appAPIEndpointCandidatesForDevice(device)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"files_new_name[" + strconv.FormatInt(id, 10) + "]": {name},
	}
	var lastErr error
	for index, endpoint := range endpoints {
		resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/"+endpoint.App+"/files/batch_rename", nil, form, endpoint.Headers)
		if err == nil {
			if err = checkResponse(resp); err == nil {
				c.clearCookieListCache()
				c.clearCookieDirIDCache()
				return resp, nil
			}
		}
		lastErr = err
		if !shouldRetryAppAPIEndpoint(err, index, len(endpoints)) {
			return nil, err
		}
		c.log("[115][app-api] rename failed device=%s app=%s id=%d err=%v; retry app=%s", NormalizeLoginDevice(device), endpoint.App, id, err, endpoints[index+1].App)
	}
	return nil, lastErr
}

func (c *Client) WebBatchRename(ctx context.Context, names map[int64]string) (map[string]any, error) {
	cleaned := map[int64]string{}
	for id, name := range names {
		name = strings.TrimSpace(name)
		if id <= 0 || name == "" {
			continue
		}
		cleaned[id] = name
	}
	if len(cleaned) == 0 {
		return nil, errors.New("文件 ID 和新名称不能为空")
	}
	var lastResp map[string]any
	batch := map[int64]string{}
	flush := func() error {
		form := url.Values{}
		for id, name := range batch {
			form.Set("files_new_name["+strconv.FormatInt(id, 10)+"]", name)
		}
		resp, err := c.requestJSON(ctx, http.MethodPost, webAPIBaseURL+"/files/batch_rename", nil, form, nil)
		if err != nil {
			return err
		}
		if err := checkResponse(resp); err != nil {
			return err
		}
		lastResp = resp
		batch = map[int64]string{}
		return nil
	}
	for id, name := range cleaned {
		batch[id] = name
		if len(batch) >= webBatchRenameBatchSize {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	if len(batch) > 0 {
		if err := flush(); err != nil {
			return nil, err
		}
	}
	c.clearCookieListCache()
	c.clearCookieDirIDCache()
	return lastResp, nil
}

func bearerHeader(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + strings.TrimSpace(token)}
}

func normalizeOfflineTaskList(resp map[string]any, page int) OfflineTaskListResult {
	result := OfflineTaskListResult{
		Total: int(firstInt64(resp, "count", "total")),
		Page:  page,
		Raw:   resp,
	}
	if data, err := getMap(resp, "data"); err == nil {
		if result.Total == 0 {
			result.Total = int(firstInt64(data, "count", "total"))
		}
		result.Tasks = normalizeOfflineTasks(firstList(data, "tasks", "list", "data", "items"))
	}
	if len(result.Tasks) == 0 {
		result.Tasks = normalizeOfflineTasks(firstList(resp, "tasks", "list", "data", "items"))
	}
	if result.Total == 0 {
		result.Total = len(result.Tasks)
	}
	return result
}

func normalizeOfflineTasks(items []map[string]any) []OfflineTask {
	tasks := make([]OfflineTask, 0, len(items))
	for _, raw := range items {
		task := OfflineTask{
			InfoHash:      FirstString(raw, "info_hash", "hash", "sha1"),
			Name:          FirstString(raw, "name", "file_name", "title"),
			Status:        FirstString(raw, "status", "state", "status_text"),
			DisplayStatus: FirstString(raw, "display_status"),
			StatusText:    FirstString(raw, "status_text"),
			Percent:       FirstString(raw, "percent", "progress", "percentDone", "display_percent"),
			ParentID:      firstInt64(raw, "wp_path_id", "parent_id", "cid"),
			FileID:        FirstString(raw, "file_id", "fid"),
			Pickcode:      FirstString(raw, "pick_code", "pickcode"),
			Size:          firstInt64(raw, "size", "file_size"),
			AddTime:       firstInt64(raw, "add_time", "ctime", "create_time"),
			Raw:           raw,
		}
		if task.InfoHash == "" && task.Name == "" {
			continue
		}
		tasks = append(tasks, task)
	}
	return tasks
}

func cleanLinks(links []string) []string {
	result := make([]string, 0, len(links))
	for _, link := range links {
		link = strings.TrimSpace(link)
		if link != "" {
			result = append(result, link)
		}
	}
	return result
}

func cookieOfflineUserAgent() string {
	return "Mozilla/5.0 115disk/" + cookieOfflineAppVer +
		" 115Browser/" + cookieOfflineAppVer +
		" 115wangpan_android/" + cookieOfflineAppVer
}

func decodeCookieOfflineData(resp map[string]any) {
	encrypted, ok := resp["data"].(string)
	if !ok || strings.TrimSpace(encrypted) == "" {
		return
	}
	plain, err := rsaDecrypt115(encrypted)
	if err != nil {
		return
	}
	var decoded any
	if err := json.Unmarshal(plain, &decoded); err == nil {
		resp["data"] = decoded
	}
}

func idForm(name string, ids []int64) url.Values {
	ids = uniquePositiveIDs(ids)
	form := url.Values{}
	if len(ids) == 1 {
		form.Set(name, strconv.FormatInt(ids[0], 10))
		return form
	}
	for index, id := range ids {
		form.Set(name+"["+strconv.Itoa(index)+"]", strconv.FormatInt(id, 10))
	}
	return form
}
