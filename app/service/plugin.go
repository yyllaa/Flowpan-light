package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const (
	recycleScanLimit         = 1150
	recyclePreviewLimit      = 50
	recycleCleanBatchMax     = 1000
	recycleAccountMain       = "main"
	recycleAccountSub115     = "sub115"
	recycleAccountPoolPrefix = "pool:"
)

type RecyclePreview struct {
	Total    int                `json:"total"`
	Matched  int                `json:"matched"`
	Days     int                `json:"days"`
	Account  string             `json:"account"`
	Items    []p115.RecycleItem `json:"items"`
	HasMore  bool               `json:"has_more"`
	UseOpen  bool               `json:"use_open"`
	NeedPass bool               `json:"need_pass"`
}

type RecycleCleanResult struct {
	Total    int      `json:"total"`
	Matched  int      `json:"matched"`
	Deleted  int      `json:"deleted"`
	Days     int      `json:"days"`
	Account  string   `json:"account"`
	Accounts []string `json:"accounts,omitempty"`
	UseOpen  bool     `json:"use_open"`
}

type RecycleRevertResult struct {
	Reverted int      `json:"reverted"`
	Account  string   `json:"account"`
	IDs      []string `json:"ids"`
	UseOpen  bool     `json:"use_open"`
}

type RecycleCleanPasswords struct {
	Main string `json:"main,omitempty"`
	Sub  string `json:"sub115,omitempty"`
}

type Sign115Result struct {
	Account     string                 `json:"account"`
	Result      p115.PointsSignResult  `json:"result"`
	Points      *Plugin115PointsResult `json:"points,omitempty"`
	PointsError string                 `json:"points_error,omitempty"`
}

func (f *Flowpan) Preview115Recycle(ctx context.Context, days int, account string) (RecyclePreview, error) {
	target, err := f.recycle115Target(account)
	if err != nil {
		return RecyclePreview{}, err
	}
	return f.preview115RecycleWithTarget(ctx, days, target)
}

func (f *Flowpan) MP115RecyclePreview(ctx context.Context, days int, account string) (RecyclePreview, error) {
	target, err := f.cookieRecycle115Target(account)
	if err != nil {
		return RecyclePreview{}, err
	}
	return f.preview115RecycleWithTarget(ctx, days, target)
}

func (f *Flowpan) MP115OpenRecyclePreview(ctx context.Context, days int, account string) (RecyclePreview, error) {
	target, err := f.openRecycle115Target(account)
	if err != nil {
		return RecyclePreview{}, err
	}
	return f.preview115RecycleWithTarget(ctx, days, target)
}

func (f *Flowpan) preview115RecycleWithTarget(ctx context.Context, days int, target recycle115Target) (RecyclePreview, error) {
	scan, err := f.scan115RecycleWithTarget(ctx, normalizeRecycleDays(days), target)
	if err != nil {
		return RecyclePreview{}, err
	}
	items := scan.MatchedItems
	if items == nil {
		items = []p115.RecycleItem{}
	}
	hasMore := false
	if len(items) > recyclePreviewLimit {
		items = items[:recyclePreviewLimit]
		hasMore = true
	}
	f.log("[plugin][115-recycle] preview account=%s days=%d total=%d matched=%d use_open=%t", scan.Account, scan.Days, scan.Total, len(scan.MatchedIDs), scan.UseOpen)
	return RecyclePreview{
		Total:    scan.Total,
		Matched:  len(scan.MatchedIDs),
		Days:     scan.Days,
		Account:  scan.Account,
		Items:    items,
		HasMore:  hasMore,
		UseOpen:  scan.UseOpen,
		NeedPass: !scan.UseOpen,
	}, nil
}

func (f *Flowpan) Clean115Recycle(ctx context.Context, days int, password string, account string) (RecycleCleanResult, error) {
	target, err := f.recycle115Target(account)
	if err != nil {
		return RecycleCleanResult{}, err
	}
	return f.clean115RecycleWithTarget(ctx, days, password, target)
}

func (f *Flowpan) MP115RecycleClean(ctx context.Context, days int, password string, account string) (RecycleCleanResult, error) {
	target, err := f.cookieRecycle115Target(account)
	if err != nil {
		return RecycleCleanResult{}, err
	}
	return f.clean115RecycleWithTarget(ctx, days, password, target)
}

func (f *Flowpan) MP115OpenRecycleClean(ctx context.Context, days int, account string) (RecycleCleanResult, error) {
	target, err := f.openRecycle115Target(account)
	if err != nil {
		return RecycleCleanResult{}, err
	}
	return f.clean115RecycleWithTarget(ctx, days, "", target)
}

func (f *Flowpan) clean115RecycleWithTarget(ctx context.Context, days int, password string, target recycle115Target) (RecycleCleanResult, error) {
	scan, err := f.scan115RecycleWithTarget(ctx, normalizeRecycleDays(days), target)
	if err != nil {
		return RecycleCleanResult{}, err
	}
	if len(scan.MatchedIDs) == 0 {
		f.log("[plugin][115-recycle] clean skipped account=%s days=%d reason=empty", scan.Account, scan.Days)
		return RecycleCleanResult{Total: scan.Total, Matched: 0, Deleted: 0, Days: scan.Days, Account: scan.Account, UseOpen: scan.UseOpen}, nil
	}
	f.log("[plugin][115-recycle] clean start account=%s days=%d total=%d matched=%d use_open=%t", scan.Account, scan.Days, scan.Total, len(scan.MatchedIDs), scan.UseOpen)
	deleted := 0
	for start := 0; start < len(scan.MatchedIDs); start += recycleCleanBatchMax {
		end := start + recycleCleanBatchMax
		if end > len(scan.MatchedIDs) {
			end = len(scan.MatchedIDs)
		}
		chunk := scan.MatchedIDs[start:end]
		if err := f.clean115RecycleIDs(ctx, chunk, f.recyclePasswordForAccount(scan.Account, password), scan); err != nil {
			f.log("[plugin][115-recycle] clean failed account=%s days=%d chunk=%d-%d err=%v", scan.Account, scan.Days, start+1, end, err)
			return RecycleCleanResult{}, err
		}
		deleted += len(chunk)
		f.log("[plugin][115-recycle] clean chunk=%d-%d deleted=%d", start+1, end, deleted)
		if end < len(scan.MatchedIDs) {
			time.Sleep(3 * time.Second)
		}
	}
	f.log("[plugin][115-recycle] clean done account=%s days=%d deleted=%d", scan.Account, scan.Days, deleted)
	return RecycleCleanResult{
		Total:   scan.Total,
		Matched: len(scan.MatchedIDs),
		Deleted: deleted,
		Days:    scan.Days,
		Account: scan.Account,
		UseOpen: scan.UseOpen,
	}, nil
}

func (f *Flowpan) Clean115RecycleAccounts(ctx context.Context, days int, password string, accounts []string) (RecycleCleanResult, error) {
	return f.Clean115RecycleAccountsWithPasswords(ctx, days, RecycleCleanPasswords{Main: password, Sub: password}, accounts)
}

func (f *Flowpan) MP115RecycleRevert(ctx context.Context, ids []string, account string) (RecycleRevertResult, error) {
	target, err := f.cookieRecycle115Target(account)
	if err != nil {
		return RecycleRevertResult{}, err
	}
	return f.revert115RecycleWithTarget(ctx, ids, target)
}

func (f *Flowpan) MP115OpenRecycleRevert(ctx context.Context, ids []string, account string) (RecycleRevertResult, error) {
	target, err := f.openRecycle115Target(account)
	if err != nil {
		return RecycleRevertResult{}, err
	}
	return f.revert115RecycleWithTarget(ctx, ids, target)
}

func (f *Flowpan) revert115RecycleWithTarget(ctx context.Context, ids []string, target recycle115Target) (RecycleRevertResult, error) {
	if err := f.revert115RecycleIDs(ctx, ids, target); err != nil {
		return RecycleRevertResult{}, err
	}
	cleanIDs := recycleIDListForResult(ids)
	f.log("[plugin][115-recycle] revert done account=%s ids=%d use_open=%t", target.Account, len(cleanIDs), target.UseOpen)
	return RecycleRevertResult{
		Reverted: len(cleanIDs),
		Account:  target.Account,
		IDs:      cleanIDs,
		UseOpen:  target.UseOpen,
	}, nil
}

func (f *Flowpan) Clean115RecycleAccountsWithPasswords(ctx context.Context, days int, passwords RecycleCleanPasswords, accounts []string) (RecycleCleanResult, error) {
	accounts = normalizeRecycleAccounts(accounts)
	if len(accounts) == 1 {
		return f.Clean115Recycle(ctx, days, passwords.ForAccount(accounts[0]), accounts[0])
	}
	result := RecycleCleanResult{
		Days:     normalizeRecycleDays(days),
		Account:  "multi",
		Accounts: accounts,
	}
	for _, account := range accounts {
		part, err := f.Clean115Recycle(ctx, days, passwords.ForAccount(account), account)
		if err != nil {
			return RecycleCleanResult{}, err
		}
		result.Total += part.Total
		result.Matched += part.Matched
		result.Deleted += part.Deleted
		result.UseOpen = result.UseOpen || part.UseOpen
	}
	return result, nil
}

func (p RecycleCleanPasswords) ForAccount(account string) string {
	normalized := normalizeRecycleAccount(account)
	if normalized == recycleAccountSub115 || isRecyclePoolAccount(normalized) {
		return strings.TrimSpace(p.Sub)
	}
	return strings.TrimSpace(p.Main)
}

func (f *Flowpan) recyclePasswordForAccount(account string, override string) string {
	if password := strings.TrimSpace(override); password != "" {
		return password
	}
	cfg := f.Config()
	mainPassword := strings.TrimSpace(cfg.Plugin115RecycleMainPassword)
	subPassword := strings.TrimSpace(cfg.Plugin115RecycleSubPassword)
	normalized := normalizeRecycleAccount(account)
	if normalized == recycleAccountSub115 || isRecyclePoolAccount(normalized) {
		if subPassword != "" {
			return subPassword
		}
	} else if mainPassword != "" {
		return mainPassword
	}
	if mainPassword == "" && subPassword == "" {
		return strings.TrimSpace(cfg.Plugin115RecycleSchedulePassword)
	}
	return ""
}

func (f *Flowpan) Sign115(ctx context.Context, account string) (Sign115Result, error) {
	target, err := f.sign115Target(account)
	if err != nil {
		return Sign115Result{}, err
	}
	account = target.Account
	client := target.Client
	device := target.Device
	result, err := client.PointsSignWithDevice(ctx, device)
	if err != nil {
		f.log("[plugin][115-sign] failed account=%s device=%s err=%v", account, device, err)
		return Sign115Result{}, err
	}
	f.log("[plugin][115-sign] ok account=%s user_id=%d device=%s app=%s verified=%t already=%t msg=%s", account, result.UserID, result.Device, result.App, result.Verified, result.AlreadySigned, result.Message)
	signResult := Sign115Result{Account: account, Result: result}
	points, pointsErr := f.plugin115PointsWithClient(ctx, account, client, 10)
	if pointsErr != nil {
		signResult.PointsError = pointsErr.Error()
		f.log("[plugin][115-sign] points failed account=%s err=%v", account, pointsErr)
	} else {
		signResult.Points = &points
	}
	return signResult, nil
}

type sign115Target struct {
	Account string
	Client  *p115.Client
	Device  string
}

func (f *Flowpan) sign115Target(account string) (sign115Target, error) {
	account = normalizeRecycleAccount(account)
	cfg := f.Config()
	client := f.client
	device := strings.TrimSpace(cfg.Device)
	if isRecyclePoolAccount(account) {
		poolAccount, ok := f.sub115PoolAccountByID(recyclePoolAccountID(account))
		if !ok {
			return sign115Target{}, errors.New("号池小号不存在")
		}
		subClient, err := f.sub115ClientForAccount(poolAccount)
		if err != nil {
			return sign115Target{}, err
		}
		client = subClient
		device = strings.TrimSpace(poolAccount.Device)
	} else if account == recycleAccountSub115 {
		if poolAccount, ok := f.sub115PoolAccountByID(legacySub115PoolAccountID); ok && poolAccount.Enabled && strings.TrimSpace(poolAccount.CookieString) != "" {
			subClient, err := f.sub115ClientForAccount(poolAccount)
			if err != nil {
				return sign115Target{}, err
			}
			client = subClient
			device = strings.TrimSpace(poolAccount.Device)
		} else {
			subClient, err := f.sub115Client()
			if err != nil {
				return sign115Target{}, err
			}
			client = subClient
			device = strings.TrimSpace(cfg.Sub115Device)
		}
	}
	if device == "" {
		device = core.DefaultDevice
	}
	originalDevice := device
	device = p115.NormalizeLoginDevice(device)
	if _, ok := p115.AvailableDevices[device]; !ok {
		return sign115Target{}, fmt.Errorf("不支持的 115 登录设备：%s", originalDevice)
	}
	return sign115Target{Account: account, Client: client, Device: device}, nil
}

type recycleScanResult struct {
	Total        int
	Days         int
	Account      string
	UseOpen      bool
	Client       *p115.Client
	Device       string
	MatchedIDs   []string
	MatchedItems []p115.RecycleItem
}

func (f *Flowpan) scan115Recycle(ctx context.Context, days int, account string) (recycleScanResult, error) {
	target, err := f.recycle115Target(account)
	if err != nil {
		return recycleScanResult{}, err
	}
	return f.scan115RecycleWithTarget(ctx, days, target)
}

func (f *Flowpan) scan115RecycleWithTarget(ctx context.Context, days int, target recycle115Target) (recycleScanResult, error) {
	offset := 0
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	result := recycleScanResult{Days: days, Account: target.Account, UseOpen: target.UseOpen, Client: target.Client, Device: target.Device}
	seen := make(map[string]struct{})
	for {
		page, err := f.list115RecyclePage(ctx, offset, recycleScanLimit, result)
		if err != nil {
			return recycleScanResult{}, err
		}
		if page.Count > result.Total {
			result.Total = page.Count
		}
		if result.Total == 0 {
			result.Total = offset + len(page.Items)
		}
		for _, item := range page.Items {
			if !recycleItemMatchesDays(item, days, cutoff) {
				continue
			}
			id := strings.TrimSpace(item.ID)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			result.MatchedIDs = append(result.MatchedIDs, id)
			result.MatchedItems = append(result.MatchedItems, item)
		}
		if len(page.Items) == 0 {
			break
		}
		offset += len(page.Items)
		if page.Count > 0 && offset >= page.Count {
			break
		}
	}
	if result.Total == 0 {
		result.Total = offset
	}
	return result, nil
}

type recycle115Target struct {
	Account string
	UseOpen bool
	Client  *p115.Client
	Device  string
}

func (f *Flowpan) recycle115Target(account string) (recycle115Target, error) {
	account = normalizeRecycleAccount(account)
	if account == recycleAccountMain && f.OpenAPIEnabled() {
		return f.openRecycle115Target(account)
	}
	return f.cookieRecycle115Target(account)
}

func (f *Flowpan) openRecycle115Target(account string) (recycle115Target, error) {
	account = normalizeRecycleAccount(account)
	if account != recycleAccountMain {
		return recycle115Target{}, errors.New("OpenAPI recycle only supports main account")
	}
	if !f.OpenAPIEnabled() {
		return recycle115Target{}, errors.New("OpenAPI is not enabled")
	}
	return recycle115Target{Account: recycleAccountMain, UseOpen: true, Client: f.client}, nil
}

func (f *Flowpan) cookieRecycle115Target(account string) (recycle115Target, error) {
	signTarget, err := f.sign115Target(account)
	if err != nil {
		return recycle115Target{}, err
	}
	return recycle115Target{Account: signTarget.Account, Client: signTarget.Client, Device: signTarget.Device}, nil
}

func normalizeRecycleAccount(account string) string {
	raw := strings.TrimSpace(account)
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, recycleAccountPoolPrefix) {
		id := strings.TrimSpace(raw[len(recycleAccountPoolPrefix):])
		if id != "" {
			return recycleAccountPoolPrefix + id
		}
	}
	switch lower {
	case recycleAccountSub115, "sub", "small":
		return recycleAccountSub115
	default:
		return recycleAccountMain
	}
}

func isRecyclePoolAccount(account string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(account)), recycleAccountPoolPrefix)
}

func recyclePoolAccountID(account string) string {
	account = strings.TrimSpace(account)
	if !isRecyclePoolAccount(account) || len(account) <= len(recycleAccountPoolPrefix) {
		return ""
	}
	return strings.TrimSpace(account[len(recycleAccountPoolPrefix):])
}

func normalizeRecycleAccounts(accounts []string) []string {
	result := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	for _, account := range accounts {
		normalized := normalizeRecycleAccount(account)
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}
	if len(result) == 0 {
		return []string{recycleAccountMain}
	}
	return result
}

func (f *Flowpan) normalizeAvailablePlugin115Accounts(accounts []string) []string {
	allowed := map[string]bool{recycleAccountMain: true}
	for _, account := range f.sub115PoolAccounts() {
		if !account.Enabled || strings.TrimSpace(account.CookieString) == "" {
			continue
		}
		if account.ID == legacySub115PoolAccountID {
			allowed[recycleAccountSub115] = true
			allowed[recycleAccountPoolPrefix+account.ID] = true
			continue
		}
		allowed[recycleAccountPoolPrefix+account.ID] = true
	}
	result := make([]string, 0, len(accounts))
	for _, account := range normalizeRecycleAccounts(accounts) {
		if allowed[account] {
			result = append(result, account)
		}
	}
	if len(result) == 0 {
		return []string{recycleAccountMain}
	}
	return result
}

func (f *Flowpan) list115RecyclePage(ctx context.Context, offset int, limit int, scan recycleScanResult) (p115.RecycleListResult, error) {
	if scan.UseOpen {
		return f.openRecycleListWithRetry(ctx, offset, limit)
	}
	return scan.Client.WebRecycleList(ctx, offset, limit)
}

func (f *Flowpan) clean115RecycleIDs(ctx context.Context, ids []string, password string, scan recycleScanResult) error {
	if err := p115.ValidateRecycleIDs(ids); err != nil {
		return err
	}
	if scan.UseOpen {
		return f.openRecycleCleanWithRetry(ctx, ids)
	}
	var firstErr error
	if scan.Device == "ios" || scan.Device == "ipad" {
		if err := scan.Client.AppRecycleClean(ctx, scan.Device, ids, password); err != nil {
			firstErr = recycleCleanWebError(scan.Account, err)
		} else {
			return nil
		}
	}
	if err := scan.Client.WebRecycleClean(ctx, ids, password); err != nil {
		if firstErr == nil {
			firstErr = recycleCleanWebError(scan.Account, err)
		}
		if cleanErr := scan.Client.WebRecycleClean2(ctx, ids, password); cleanErr != nil {
			return recycleCleanFallbackError(firstErr, recycleCleanWebError(scan.Account, cleanErr))
		}
		return nil
	}
	return nil
}

func (f *Flowpan) revert115RecycleIDs(ctx context.Context, ids []string, target recycle115Target) error {
	if err := p115.ValidateRecycleIDs(ids); err != nil {
		return err
	}
	if target.UseOpen {
		return f.openRecycleRevertWithRetry(ctx, ids)
	}
	return target.Client.WebRecycleRevert(ctx, ids)
}

func (f *Flowpan) openRecycleListWithRetry(ctx context.Context, offset int, limit int) (p115.RecycleListResult, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) {
			return f.ensureOpenToken(ctx, forceRefresh)
		},
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (p115.RecycleListResult, error) {
			return f.client.OpenRecycleList(ctx, token, offset, limit)
		},
	)
}

func (f *Flowpan) openRecycleCleanWithRetry(ctx context.Context, ids []string) error {
	_, err := retryOpenAction(
		func(forceRefresh bool) (string, error) {
			return f.ensureOpenToken(ctx, forceRefresh)
		},
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (struct{}, error) {
			return struct{}{}, f.client.OpenRecycleClean(ctx, token, ids)
		},
	)
	return err
}

func (f *Flowpan) openRecycleRevertWithRetry(ctx context.Context, ids []string) error {
	_, err := retryOpenAction(
		func(forceRefresh bool) (string, error) {
			return f.ensureOpenToken(ctx, forceRefresh)
		},
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (struct{}, error) {
			return struct{}{}, f.client.OpenRecycleRevert(ctx, token, ids)
		},
	)
	return err
}

func recycleIDListForResult(ids []string) []string {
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

func recycleItemMatchesDays(item p115.RecycleItem, days int, cutoff int64) bool {
	if days <= 0 {
		return true
	}
	return item.DeleteTime > 0 && item.DeleteTime < cutoff
}

func normalizeRecycleDays(days int) int {
	if days < 0 {
		return 0
	}
	return days
}

func recycleCleanWebError(account string, err error) error {
	var apiErr *p115.APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		if apiErr.Code == 99 || strings.Contains(apiErr.Message, "99") {
			return recycleCleanSecurityKeyError(account)
		}
	}
	message := err.Error()
	if strings.Contains(message, "错误99") || strings.Contains(message, "code=99") || strings.Contains(strings.ToLower(message), "error 99") {
		return recycleCleanSecurityKeyError(account)
	}
	return err
}

func recycleCleanFallbackError(first error, last error) error {
	if last == nil {
		return nil
	}
	if first == nil {
		return last
	}
	return fmt.Errorf("%w；备用接口也失败：%v", first, last)
}

func recycleCleanSecurityKeyError(account string) error {
	accountName := "大号"
	normalized := normalizeRecycleAccount(account)
	if normalized == recycleAccountSub115 || isRecyclePoolAccount(normalized) {
		accountName = "小号"
	}
	return fmt.Errorf("%s安全密钥错误或未配置，请在插件的 115 回收站清理配置中填写对应账号的 6 位安全密钥（code=99）", accountName)
}

func ValidateRecycleCleanConfirm(confirm string) error {
	if strings.TrimSpace(confirm) != "清空回收站" {
		return errors.New("请确认清理回收站")
	}
	return nil
}

func RecycleCleanMessage(result RecycleCleanResult) string {
	if result.Deleted == 0 {
		return "回收站没有需要清理的项目"
	}
	return fmt.Sprintf("回收站清理完成，删除 %d 个项目", result.Deleted)
}

func Sign115Message(result Sign115Result) string {
	account := "大号"
	if result.Account == recycleAccountSub115 || isRecyclePoolAccount(result.Account) {
		account = "小号"
	}

	balance := pointsBalanceSummary(result.Points)
	if balance == "" {
		balance = "-"
	}

	signCount := "-"
	if result.Result.SignCount > 0 {
		signCount = fmt.Sprintf("%d 天", result.Result.SignCount)
	}

	signTime := core.DisplayNow()
	if result.Result.SignTime > 0 {
		signTime = time.Unix(result.Result.SignTime, 0).In(core.DisplayLocation())
	}

	message := strings.TrimSpace(result.Result.Message)
	if message == "" {
		message = "签到成功"
	}
	if !result.Result.AlreadySigned && result.Result.Points > 0 {
		message = fmt.Sprintf("签到成功，获得 %d 积分", result.Result.Points)
	}

	lines := []string{
		"账号：" + account,
		"类型：正常签到",
		"积分：" + balance,
		"累计：" + signCount,
		"时间：" + signTime.Format(time.DateTime),
		"结果：" + message,
	}
	if result.PointsError != "" {
		lines = append(lines, "积分明细："+result.PointsError)
	}
	return strings.Join(lines, "\n")
}

func pointsBalanceSummary(points *Plugin115PointsResult) string {
	if points == nil {
		return ""
	}
	if value, ok := firstNestedValue(points.Balance, "balance", "point", "points", "total", "score"); ok {
		return fmt.Sprint(value)
	}
	return ""
}

func firstNestedValue(source any, keys ...string) (any, bool) {
	switch data := source.(type) {
	case map[string]any:
		for _, key := range keys {
			if value, ok := data[key]; ok && value != nil {
				return value, true
			}
		}
		for _, value := range data {
			if found, ok := firstNestedValue(value, keys...); ok {
				return found, true
			}
		}
	case []any:
		for _, value := range data {
			if found, ok := firstNestedValue(value, keys...); ok {
				return found, true
			}
		}
	}
	return nil, false
}
