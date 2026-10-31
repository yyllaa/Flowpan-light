package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"flowpan/app/p115"
)

type Offline115TasksResult struct {
	Quota        map[string]any             `json:"quota,omitempty"`
	QuotaSummary Offline115QuotaSummary     `json:"quota_summary,omitempty"`
	List         p115.OfflineTaskListResult `json:"list"`
}

type Offline115QuotaResult struct {
	Quota   map[string]any         `json:"quota,omitempty"`
	Summary Offline115QuotaSummary `json:"summary,omitempty"`
}

type Offline115QuotaSummary struct {
	Total     int64  `json:"total,omitempty"`
	Used      int64  `json:"used,omitempty"`
	Remaining int64  `json:"remaining,omitempty"`
	Text      string `json:"text,omitempty"`
	Source    string `json:"source,omitempty"`
}

type Offline115TorrentOptions struct {
	TorrentSHA1 string `json:"torrent_sha1,omitempty"`
	SHA1        string `json:"sha1,omitempty"`
	Pickcode    string `json:"pick_code,omitempty"`
}

type Offline115AddBTOptions struct {
	InfoHash    string `json:"info_hash"`
	Wanted      string `json:"wanted,omitempty"`
	SavePath    string `json:"save_path,omitempty"`
	TorrentSHA1 string `json:"torrent_sha1,omitempty"`
	Pickcode    string `json:"pick_code,omitempty"`
	ParentID    int64  `json:"wp_path_id,omitempty"`
}

type Plugin115PointsResult struct {
	Account     string         `json:"account"`
	Balance     map[string]any `json:"balance,omitempty"`
	Transaction map[string]any `json:"transaction,omitempty"`
}

type Plugin115FolderCleanTarget struct {
	Account string `json:"account"`
	Path    string `json:"path"`
	CID     string `json:"cid,omitempty"`
	ID      int64  `json:"id,omitempty"`
}

type Plugin115FolderCleanItem struct {
	Account      string `json:"account"`
	Path         string `json:"path"`
	CID          string `json:"cid,omitempty"`
	ID           int64  `json:"id,omitempty"`
	Deleted      bool   `json:"deleted"`
	Skipped      bool   `json:"skipped"`
	DeletedCount int    `json:"deleted_count,omitempty"`
	Error        string `json:"error,omitempty"`
}

type Plugin115FolderCleanResult struct {
	Total   int                        `json:"total"`
	Deleted int                        `json:"deleted"`
	Skipped int                        `json:"skipped"`
	Failed  int                        `json:"failed"`
	Items   []Plugin115FolderCleanItem `json:"items"`
}

type plugin115FolderCleanPreparedItem struct {
	index    int
	folderID int64
	childIDs []int64
}

func (f *Flowpan) List115OfflineTasks(ctx context.Context, page int) (Offline115TasksResult, error) {
	quota, quotaErr := f.offlineQuota(ctx)
	list, err := f.offlineTaskList(ctx, page)
	if err != nil {
		return Offline115TasksResult{}, err
	}
	if quotaErr != nil && !isContextCanceledError(quotaErr) {
		f.log("[plugin][115-offline] quota failed err=%v", quotaErr)
	}
	f.log("[plugin][115-offline] list page=%d total=%d tasks=%d", list.Page, list.Total, len(list.Tasks))
	return Offline115TasksResult{Quota: quota, QuotaSummary: summarizeOffline115Quota(quota), List: list}, nil
}

func (f *Flowpan) Get115OfflineQuota(ctx context.Context) (Offline115QuotaResult, error) {
	quota, err := f.offlineQuota(ctx)
	if err != nil {
		if !isContextCanceledError(err) {
			f.log("[plugin][115-offline] quota failed err=%v", err)
		}
		return Offline115QuotaResult{}, err
	}
	summary := summarizeOffline115Quota(quota)
	f.log("[plugin][115-offline] quota source=%s total=%d used=%d remaining=%d", summary.Source, summary.Total, summary.Used, summary.Remaining)
	return Offline115QuotaResult{Quota: quota, Summary: summary}, nil
}

func isContextCanceledError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "context canceled")
}

func (f *Flowpan) Delete115OfflineTask(ctx context.Context, infoHash string, deleteSource bool) (map[string]any, error) {
	raw, err := f.offlineDeleteTask(ctx, infoHash, deleteSource)
	if err != nil {
		f.log("[plugin][115-offline] delete failed info_hash=%s err=%v", strings.TrimSpace(infoHash), err)
		return nil, err
	}
	f.log("[plugin][115-offline] delete ok info_hash=%s delete_source=%t", strings.TrimSpace(infoHash), deleteSource)
	return raw, nil
}

func (f *Flowpan) Clear115OfflineTasks(ctx context.Context, flag int) (map[string]any, error) {
	raw, err := f.offlineClearTasks(ctx, flag)
	if err != nil {
		f.log("[plugin][115-offline] clear failed flag=%d err=%v", flag, err)
		return nil, err
	}
	deleted, deleteErr := f.deleteCompletedOfflineTasksFallback(ctx)
	if deleteErr != nil {
		f.log("[plugin][115-offline] clear fallback failed flag=%d deleted=%d err=%v", flag, deleted, deleteErr)
	} else if deleted > 0 {
		raw["fallback_deleted"] = deleted
	}
	f.log("[plugin][115-offline] clear ok flag=%d fallback_deleted=%d", flag, deleted)
	return raw, nil
}

func (f *Flowpan) Parse115OfflineTorrent(ctx context.Context, options Offline115TorrentOptions) (map[string]any, error) {
	raw, err := f.offlineTorrent(ctx, options)
	if err != nil {
		f.log("[plugin][115-offline] torrent failed pickcode=%s sha1=%s err=%v", strings.TrimSpace(options.Pickcode), offlineTorrentSHA1(options), err)
		return nil, err
	}
	f.log("[plugin][115-offline] torrent ok pickcode=%s sha1=%s", strings.TrimSpace(options.Pickcode), offlineTorrentSHA1(options))
	return raw, nil
}

func (f *Flowpan) Add115OfflineBT(ctx context.Context, options Offline115AddBTOptions) (map[string]any, error) {
	raw, err := f.offlineAddBT(ctx, options)
	if err != nil {
		f.log("[plugin][115-offline] add-bt failed info_hash=%s err=%v", strings.TrimSpace(options.InfoHash), err)
		return nil, err
	}
	f.log("[plugin][115-offline] add-bt ok info_hash=%s wanted=%s save_path=%s parent_id=%d", strings.TrimSpace(options.InfoHash), strings.TrimSpace(options.Wanted), strings.TrimSpace(options.SavePath), options.ParentID)
	return raw, nil
}

func (f *Flowpan) deleteCompletedOfflineTasksFallback(ctx context.Context) (int, error) {
	deleted := 0
	var firstErr error
	seen := map[string]bool{}
	for page := 1; page <= linkTransferOfflinePagesToCheck; page++ {
		list, err := f.offlineTaskList(ctx, page)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		if len(list.Tasks) == 0 {
			break
		}
		for _, task := range list.Tasks {
			infoHash := strings.TrimSpace(task.InfoHash)
			if infoHash == "" || seen[infoHash] || !isCompletedOfflineTask(task) {
				continue
			}
			seen[infoHash] = true
			if _, err := f.offlineDeleteTask(ctx, infoHash, false); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			deleted++
		}
		if list.Total > 0 && page*30 >= list.Total {
			break
		}
	}
	return deleted, firstErr
}

func isCompletedOfflineTask(task p115.OfflineTask) bool {
	text := strings.ToLower(strings.TrimSpace(strings.Join([]string{
		task.Status,
		task.DisplayStatus,
		task.StatusText,
	}, " ")))
	if strings.Contains(text, "失败") || strings.Contains(text, "fail") || strings.Contains(text, "error") {
		return false
	}
	if strings.Contains(text, "完成") ||
		strings.Contains(text, "success") ||
		strings.Contains(text, "done") ||
		strings.Contains(text, "finish") ||
		strings.Contains(text, "completed") {
		return true
	}
	percent := strings.TrimSpace(strings.TrimSuffix(task.Percent, "%"))
	return percent == "100" || percent == "100.0" || percent == "100.00"
}

func (f *Flowpan) plugin115PointsWithClient(ctx context.Context, account string, client *p115.Client, limit int) (Plugin115PointsResult, error) {
	normalized := normalizeRecycleAccount(account)
	balance, balanceErr := client.PointsBalance(ctx)
	transaction, txErr := client.PointsTransaction(ctx, 0, limit)
	if balanceErr != nil && txErr != nil {
		return Plugin115PointsResult{}, balanceErr
	}
	if balanceErr != nil {
		f.log("[plugin][115-points] balance failed account=%s err=%v", normalized, balanceErr)
	}
	if txErr != nil {
		f.log("[plugin][115-points] transaction failed account=%s err=%v", normalized, txErr)
	}
	return Plugin115PointsResult{Account: normalized, Balance: balance, Transaction: transaction}, nil
}

func (f *Flowpan) Clean115Folders(ctx context.Context, targets []Plugin115FolderCleanTarget) (Plugin115FolderCleanResult, error) {
	if len(targets) == 0 {
		return Plugin115FolderCleanResult{}, errors.New("请先添加需要清理的目录")
	}
	result := Plugin115FolderCleanResult{Items: make([]Plugin115FolderCleanItem, 0, len(targets))}
	groups := map[string][]plugin115FolderCleanPreparedItem{}
	seen := map[string]struct{}{}

	for _, target := range targets {
		account := normalizeRecycleAccount(target.Account)
		path := p115.CleanPath(target.Path)
		item := Plugin115FolderCleanItem{
			Account: account,
			Path:    path,
			CID:     strings.TrimSpace(target.CID),
		}
		result.Total++
		if path == "" || path == "/" {
			item.Skipped = true
			item.Error = "根目录不能清理"
			result.Skipped++
			result.Items = append(result.Items, item)
			continue
		}
		if clean115FolderDepth(path) < 2 && !f.allowSub115TopFolderClean(account, path) {
			item.Skipped = true
			item.Error = "一级目录不能清理"
			result.Skipped++
			result.Items = append(result.Items, item)
			continue
		}
		key := account + "\x00" + path
		if _, ok := seen[key]; ok {
			item.Skipped = true
			item.Error = "重复目录，已跳过"
			result.Skipped++
			result.Items = append(result.Items, item)
			continue
		}
		seen[key] = struct{}{}

		client, normalized, device, err := f.plugin115ClientWithDevice(account)
		item.Account = normalized
		if err != nil {
			item.Error = err.Error()
			result.Failed++
			result.Items = append(result.Items, item)
			continue
		}
		configuredID := plugin115FolderCleanTargetID(target)
		id := configuredID
		if id <= 0 {
			var err error
			id, err = f.clean115FolderDirID(ctx, client, device, normalized, path)
			if err != nil {
				f.log("[plugin][115-folder-clean] getid failed account=%s path=%s device=%s err=%v", normalized, path, device, err)
				item.Error = err.Error()
				result.Failed++
				result.Items = append(result.Items, item)
				continue
			}
		}
		item.ID = id
		item.CID = strconv.FormatInt(id, 10)
		children, err := f.clean115FolderListAll(ctx, client, device, normalized, id)
		if err != nil && configuredID > 0 {
			f.log("[plugin][115-folder-clean] list by cid failed account=%s path=%s cid=%d device=%s err=%v; retry path getid", normalized, path, configuredID, device, err)
			refreshedID, refreshErr := f.clean115FolderDirID(ctx, client, device, normalized, path)
			if refreshErr != nil {
				f.log("[plugin][115-folder-clean] refresh cid failed account=%s path=%s old_cid=%d device=%s err=%v", normalized, path, configuredID, device, refreshErr)
			} else if refreshedID > 0 {
				id = refreshedID
				item.ID = id
				item.CID = strconv.FormatInt(id, 10)
				children, err = f.clean115FolderListAll(ctx, client, device, normalized, id)
			}
		}
		if err != nil {
			f.log("[plugin][115-folder-clean] list failed account=%s path=%s cid=%d device=%s err=%v", normalized, path, id, device, err)
			item.Error = err.Error()
			result.Failed++
			result.Items = append(result.Items, item)
			continue
		}
		childIDs := make([]int64, 0, len(children))
		for _, child := range children {
			if child.ID > 0 && child.ID != id {
				childIDs = append(childIDs, child.ID)
			}
		}
		if len(childIDs) == 0 {
			item.Skipped = true
			item.Error = "目录为空"
			result.Skipped++
			result.Items = append(result.Items, item)
			continue
		}
		item.DeletedCount = len(childIDs)
		index := len(result.Items)
		result.Items = append(result.Items, item)
		groups[normalized] = append(groups[normalized], plugin115FolderCleanPreparedItem{index: index, folderID: id, childIDs: childIDs})
	}

	for account, group := range groups {
		if len(group) == 0 {
			continue
		}
		ids := make([]int64, 0, len(group)*4)
		for _, item := range group {
			ids = append(ids, item.childIDs...)
		}
		client, _, device, err := f.plugin115ClientWithDevice(account)
		if err == nil {
			err = f.clean115FolderDelete(ctx, client, device, account, ids)
		}
		if err != nil {
			f.log("[plugin][115-folder-clean] batch retry account=%s folders=%d children=%d reason=%v", account, len(group), len(ids), err)
			f.retryClean115FolderGroup(ctx, client, device, account, group, &result, err)
			continue
		}
		for _, item := range group {
			result.Items[item.index].Deleted = true
			result.Deleted += result.Items[item.index].DeletedCount
		}
		f.log("[plugin][115-folder-clean] cleaned account=%s folders=%d children=%d ids=%v", account, len(group), len(ids), ids)
	}
	return result, nil
}

func (f *Flowpan) retryClean115FolderGroup(ctx context.Context, client *p115.Client, device string, account string, group []plugin115FolderCleanPreparedItem, result *Plugin115FolderCleanResult, batchErr error) {
	if client == nil {
		for _, item := range group {
			row := &result.Items[item.index]
			row.Error = batchErr.Error()
			result.Failed++
		}
		return
	}
	for _, item := range group {
		row := &result.Items[item.index]
		childIDs := item.childIDs
		if children, err := f.clean115FolderListAll(ctx, client, device, account, item.folderID); err == nil {
			childIDs = make([]int64, 0, len(children))
			for _, child := range children {
				if child.ID > 0 && child.ID != item.folderID {
					childIDs = append(childIDs, child.ID)
				}
			}
		} else {
			f.log("[plugin][115-folder-clean] relist failed account=%s folder=%s cid=%s err=%v", account, row.Path, row.CID, err)
		}
		childIDs = uniquePluginInt64s(childIDs)
		if len(childIDs) == 0 {
			row.Skipped = true
			row.DeletedCount = 0
			row.Error = "目录为空或已清理"
			result.Skipped++
			continue
		}
		deleted, err := f.delete115FolderChildrenBestEffort(ctx, client, device, account, childIDs)
		if err != nil {
			row.Error = err.Error()
			result.Failed++
			f.log("[plugin][115-folder-clean] failed account=%s folder=%s children=%d err=%v", account, row.Path, len(childIDs), err)
			continue
		}
		if deleted == 0 {
			row.Skipped = true
			row.DeletedCount = 0
			row.Error = "目录为空或已清理"
			result.Skipped++
			f.log("[plugin][115-folder-clean] skipped fallback account=%s folder=%s reason=empty-or-already-cleaned", account, row.Path)
			continue
		}
		row.Deleted = true
		row.DeletedCount = deleted
		row.Error = ""
		result.Deleted += deleted
		f.log("[plugin][115-folder-clean] cleaned fallback account=%s folder=%s children=%d", account, row.Path, deleted)
	}
}

func (f *Flowpan) clean115FolderDirID(ctx context.Context, client *p115.Client, device string, account string, targetPath string) (int64, error) {
	id, err := client.WebDirID(ctx, targetPath)
	if err == nil || !is115LoginExpired(err) {
		return id, err
	}
	f.log("[plugin][115-folder-clean] web getid login expired account=%s path=%s device=%s; fallback app api", account, targetPath, device)
	return client.AppDirID(ctx, device, targetPath)
}

func (f *Flowpan) clean115FolderListAll(ctx context.Context, client *p115.Client, device string, account string, folderID int64) ([]p115.Entry, error) {
	children, err := client.WebListAll(ctx, folderID)
	if err == nil || !is115LoginExpired(err) {
		return children, err
	}
	f.log("[plugin][115-folder-clean] web list login expired account=%s cid=%d device=%s; fallback app api", account, folderID, device)
	return client.AppListAll(ctx, device, folderID)
}

func (f *Flowpan) clean115FolderDelete(ctx context.Context, client *p115.Client, device string, account string, ids []int64) error {
	if _, err := client.WebDelete(ctx, ids); err != nil {
		if !is115LoginExpired(err) {
			return err
		}
		f.log("[plugin][115-folder-clean] web delete login expired account=%s children=%d device=%s; fallback app api", account, len(ids), device)
		_, appErr := client.AppDelete(ctx, device, ids)
		return appErr
	}
	return nil
}

func (f *Flowpan) delete115FolderChildrenBestEffort(ctx context.Context, client *p115.Client, device string, account string, ids []int64) (int, error) {
	ids = uniquePluginInt64s(ids)
	if len(ids) == 0 {
		return 0, nil
	}
	if err := f.clean115FolderDelete(ctx, client, device, account, ids); err == nil {
		return len(ids), nil
	}
	deleted := 0
	var firstErr error
	for _, id := range ids {
		if err := f.clean115FolderDelete(ctx, client, device, account, []int64{id}); err != nil {
			if is115AlreadyDeleted(err) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		deleted++
	}
	if deleted > 0 || firstErr == nil {
		return deleted, nil
	}
	return 0, firstErr
}

func is115LoginExpired(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *p115.APIError
	if errors.As(err, &apiErr) {
		if apiErr.Code == 99 || apiErr.Code == 990001 {
			return true
		}
	}
	text := err.Error()
	return strings.Contains(text, "990001") ||
		strings.Contains(text, "登录超时") ||
		strings.Contains(text, "请重新登录")
}

func is115AlreadyDeleted(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *p115.APIError
	if errors.As(err, &apiErr) && apiErr.Code == 231011 {
		return true
	}
	text := err.Error()
	return strings.Contains(text, "231011") ||
		strings.Contains(text, "文件已删除") ||
		strings.Contains(text, "重复操作")
}

func FolderCleanMessage(result Plugin115FolderCleanResult) string {
	if result.Failed > 0 {
		return fmt.Sprintf("文件夹清理完成，删除 %d 项，失败 %d 个目录", result.Deleted, result.Failed)
	}
	if result.Deleted == 0 {
		return "没有需要清理的文件"
	}
	return fmt.Sprintf("文件夹清理完成，删除 %d 项", result.Deleted)
}

func plugin115FolderCleanTargetID(target Plugin115FolderCleanTarget) int64 {
	if target.ID > 0 {
		return target.ID
	}
	value := strings.TrimSpace(target.CID)
	if value == "" {
		return 0
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func clean115FolderDepth(targetPath string) int {
	trimmed := strings.Trim(p115.CleanPath(targetPath), "/")
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "/"))
}

func (f *Flowpan) allowSub115TopFolderClean(account string, targetPath string) bool {
	cfg := f.Config()
	account = normalizeRecycleAccount(account)
	if account != recycleAccountSub115 && !isRecyclePoolAccount(account) {
		return false
	}
	targetPath = p115.CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return false
	}
	if isRecyclePoolAccount(account) {
		poolAccount, ok := f.sub115PoolAccountByID(recyclePoolAccountID(account))
		if !ok {
			return false
		}
		receivePath := p115.CleanPath(poolAccount.ReceivePath)
		return receivePath != "" && receivePath != "/" && targetPath == receivePath
	}
	receivePath := p115.CleanPath(cfg.Sub115ReceivePath)
	return receivePath != "" && receivePath != "/" && targetPath == receivePath
}

func (f *Flowpan) plugin115Client(account string) (*p115.Client, string, error) {
	client, normalized, _, err := f.plugin115ClientWithDevice(account)
	return client, normalized, err
}

func (f *Flowpan) plugin115ClientWithDevice(account string) (*p115.Client, string, string, error) {
	account = normalizeRecycleAccount(account)
	if isRecyclePoolAccount(account) {
		poolAccount, ok := f.sub115PoolAccountByID(recyclePoolAccountID(account))
		if !ok {
			return nil, "", "", errors.New("号池小号不存在")
		}
		client, err := f.sub115ClientForAccount(poolAccount)
		if err != nil {
			return nil, "", "", err
		}
		return client, account, p115.NormalizeLoginDevice(poolAccount.Device), nil
	}
	if account == recycleAccountSub115 {
		if poolAccount, ok := f.sub115PoolAccountByID(legacySub115PoolAccountID); ok && poolAccount.Enabled && strings.TrimSpace(poolAccount.CookieString) != "" {
			client, err := f.sub115ClientForAccount(poolAccount)
			if err != nil {
				return nil, "", "", err
			}
			return client, recycleAccountSub115, p115.NormalizeLoginDevice(poolAccount.Device), nil
		}
		client, err := f.sub115Client()
		if err != nil {
			return nil, "", "", err
		}
		return client, recycleAccountSub115, p115.NormalizeLoginDevice(f.Config().Sub115Device), nil
	}
	return f.client, recycleAccountMain, p115.NormalizeLoginDevice(f.Config().Device), nil
}

func (f *Flowpan) openOfflineQuotaWithRetry(ctx context.Context) (map[string]any, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) { return f.ensureOpenToken(ctx, forceRefresh) },
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (map[string]any, error) {
			return f.client.OpenOfflineQuota(ctx, token)
		},
	)
}

func (f *Flowpan) openOfflineTaskListWithRetry(ctx context.Context, page int) (p115.OfflineTaskListResult, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) { return f.ensureOpenToken(ctx, forceRefresh) },
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (p115.OfflineTaskListResult, error) {
			return f.client.OpenOfflineTaskList(ctx, token, page)
		},
	)
}

func (f *Flowpan) openOfflineAddURLsWithRetry(ctx context.Context, links []string, parentID int64) (map[string]any, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) { return f.ensureOpenToken(ctx, forceRefresh) },
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (map[string]any, error) {
			return f.client.OpenOfflineAddURLs(ctx, token, links, parentID)
		},
	)
}

func (f *Flowpan) openOfflineTorrentWithRetry(ctx context.Context, options Offline115TorrentOptions) (map[string]any, error) {
	openOptions := p115.OpenOfflineTorrentOptions{
		TorrentSHA1: offlineTorrentSHA1(options),
		Pickcode:    options.Pickcode,
	}
	return retryOpenAction(
		func(forceRefresh bool) (string, error) { return f.ensureOpenToken(ctx, forceRefresh) },
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (map[string]any, error) {
			return f.client.OpenOfflineTorrent(ctx, token, openOptions)
		},
	)
}

func (f *Flowpan) openOfflineAddBTWithRetry(ctx context.Context, options Offline115AddBTOptions) (map[string]any, error) {
	openOptions := p115.OpenOfflineAddBTOptions{
		InfoHash:    options.InfoHash,
		Wanted:      options.Wanted,
		SavePath:    options.SavePath,
		TorrentSHA1: options.TorrentSHA1,
		Pickcode:    options.Pickcode,
		ParentID:    options.ParentID,
	}
	return retryOpenAction(
		func(forceRefresh bool) (string, error) { return f.ensureOpenToken(ctx, forceRefresh) },
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (map[string]any, error) {
			return f.client.OpenOfflineAddBT(ctx, token, openOptions)
		},
	)
}

func (f *Flowpan) offlineTorrent(ctx context.Context, options Offline115TorrentOptions) (map[string]any, error) {
	if openAPIEnabled(f.Config()) {
		return f.openOfflineTorrentWithRetry(ctx, options)
	}
	return f.client.WebOfflineTorrent(ctx, offlineTorrentSHA1(options))
}

func (f *Flowpan) offlineAddBT(ctx context.Context, options Offline115AddBTOptions) (map[string]any, error) {
	if openAPIEnabled(f.Config()) {
		return f.openOfflineAddBTWithRetry(ctx, options)
	}
	return f.client.WebOfflineAddBT(ctx, p115.WebOfflineAddBTOptions{
		InfoHash: options.InfoHash,
		Wanted:   options.Wanted,
		SavePath: options.SavePath,
		ParentID: options.ParentID,
	})
}

func offlineTorrentSHA1(options Offline115TorrentOptions) string {
	sha1 := strings.TrimSpace(options.SHA1)
	if sha1 != "" {
		return sha1
	}
	return strings.TrimSpace(options.TorrentSHA1)
}

func (f *Flowpan) offlineAddURLs(ctx context.Context, links []string, parentID int64) (map[string]any, error) {
	cfg := f.Config()
	if openAPIEnabled(cfg) {
		return f.openOfflineAddURLsWithRetry(ctx, links, parentID)
	}
	return f.client.WebOfflineAddURLs(ctx, links, parentID)
}

func (f *Flowpan) offlineQuota(ctx context.Context) (map[string]any, error) {
	cfg := f.Config()
	if openAPIEnabled(cfg) {
		return f.openOfflineQuotaWithRetry(ctx)
	}
	return f.cookieOfflineQuota(ctx)
}

func (f *Flowpan) cookieOfflineQuota(ctx context.Context) (map[string]any, error) {
	if detailed, err := f.client.WebOfflineQuotaPackageInfo(ctx); err == nil {
		return detailed, nil
	}
	return f.client.WebOfflineQuota(ctx)
}

func summarizeOffline115Quota(raw map[string]any) Offline115QuotaSummary {
	summary := Offline115QuotaSummary{Source: "115"}
	if len(raw) == 0 {
		return summary
	}
	candidates := offlineQuotaCandidateMaps(raw)
	for _, candidate := range candidates {
		if total, used, remaining, ok := offlineQuotaCounts(candidate); ok {
			summary.Total = total
			summary.Used = used
			summary.Remaining = remaining
			summary.Text = offlineQuotaSummaryText(total, used, remaining)
			return summary
		}
	}
	return summary
}

func offlineQuotaCandidateMaps(raw map[string]any) []map[string]any {
	candidates := make([]map[string]any, 0, 8)
	var addMap func(map[string]any)
	addMap = func(item map[string]any) {
		if len(item) == 0 {
			return
		}
		candidates = append(candidates, item)
		for _, key := range []string{"data", "quota", "quota_info", "quota_package", "package_info", "info", "user_quota"} {
			if nested, ok := item[key].(map[string]any); ok {
				addMap(nested)
			}
		}
		for _, key := range []string{"data", "list", "quota_package_array", "packages"} {
			switch typed := item[key].(type) {
			case []any:
				for _, value := range typed {
					if nested, ok := value.(map[string]any); ok {
						addMap(nested)
					}
				}
			case []map[string]any:
				for _, nested := range typed {
					addMap(nested)
				}
			}
		}
	}
	addMap(raw)
	return candidates
}

func offlineQuotaCounts(source map[string]any) (int64, int64, int64, bool) {
	total, totalKey, hasTotal := firstQuotaInt64(source, "total", "count", "quota", "all", "month_total", "monthly_total", "total_count", "quota_total", "package_total")
	used, _, hasUsed := firstQuotaInt64(source, "used", "use", "used_count", "use_count", "quota_used", "package_used")
	remaining, _, hasRemaining := firstQuotaInt64(source, "remaining", "remain", "left", "surplus", "rest", "available", "unused", "quota_left", "remain_count", "left_count", "surplus_count", "usable")

	if totalKey == "count" && !hasUsed && !hasRemaining {
		total = 0
		hasTotal = false
	}
	if !hasRemaining && hasTotal && hasUsed {
		remaining = total - used
		hasRemaining = true
	}
	if !hasUsed && hasTotal && hasRemaining {
		used = total - remaining
		hasUsed = true
	}
	if !hasTotal && hasUsed && hasRemaining {
		total = used + remaining
		hasTotal = true
	}
	if remaining < 0 {
		remaining = 0
	}
	if used < 0 {
		used = 0
	}
	return total, used, remaining, hasTotal || hasUsed || hasRemaining
}

func firstQuotaInt64(source map[string]any, keys ...string) (int64, string, bool) {
	for _, key := range keys {
		if value, ok := quotaInt64Value(source[key]); ok {
			return value, key, true
		}
	}
	return 0, "", false
}

func quotaInt64Value(value any) (int64, bool) {
	switch typed := value.(type) {
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case float64:
		return int64(typed), true
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	case string:
		typed = strings.TrimSpace(typed)
		if typed == "" {
			return 0, false
		}
		parsed, err := strconv.ParseInt(typed, 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func offlineQuotaSummaryText(total int64, used int64, remaining int64) string {
	if total > 0 {
		return fmt.Sprintf("剩余 %d / %d，已用 %d", remaining, total, used)
	}
	if remaining > 0 || used > 0 {
		return fmt.Sprintf("剩余 %d，已用 %d", remaining, used)
	}
	return ""
}

func (f *Flowpan) offlineTaskList(ctx context.Context, page int) (p115.OfflineTaskListResult, error) {
	cfg := f.Config()
	if openAPIEnabled(cfg) {
		return f.openOfflineTaskListWithRetry(ctx, page)
	}
	return f.client.WebOfflineTaskList(ctx, page)
}

func (f *Flowpan) offlineDeleteTask(ctx context.Context, infoHash string, deleteSource bool) (map[string]any, error) {
	cfg := f.Config()
	if openAPIEnabled(cfg) {
		return f.openOfflineDeleteTaskWithRetry(ctx, infoHash, deleteSource)
	}
	return f.client.WebOfflineDeleteTask(ctx, infoHash, deleteSource)
}

func (f *Flowpan) offlineClearTasks(ctx context.Context, flag int) (map[string]any, error) {
	cfg := f.Config()
	if openAPIEnabled(cfg) {
		return f.openOfflineClearTasksWithRetry(ctx, flag)
	}
	return f.client.WebOfflineClearTasks(ctx, flag)
}

func (f *Flowpan) openOfflineDeleteTaskWithRetry(ctx context.Context, infoHash string, deleteSource bool) (map[string]any, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) { return f.ensureOpenToken(ctx, forceRefresh) },
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (map[string]any, error) {
			return f.client.OpenOfflineDeleteTask(ctx, token, infoHash, deleteSource)
		},
	)
}

func (f *Flowpan) openOfflineClearTasksWithRetry(ctx context.Context, flag int) (map[string]any, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) { return f.ensureOpenToken(ctx, forceRefresh) },
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (map[string]any, error) {
			return f.client.OpenOfflineClearTasks(ctx, token, flag)
		},
	)
}

func uniquePluginInt64s(values []int64) []int64 {
	seen := make(map[int64]struct{}, len(values))
	result := make([]int64, 0, len(values))
	for _, value := range values {
		if value <= 0 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
