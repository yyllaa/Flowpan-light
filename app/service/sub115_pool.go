package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type Sub115PoolAccount struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	Device       string `json:"device"`
	CookieString string `json:"cookie_string,omitempty"`
	ReceivePath  string `json:"receive_path"`
	ReceiveCID   int64  `json:"receive_cid,omitempty"`
	UserID       int64  `json:"user_id,omitempty"`
	UserName     string `json:"user_name,omitempty"`
}

type Sub115PoolAccountView struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Enabled          bool   `json:"enabled"`
	Device           string `json:"device"`
	ReceivePath      string `json:"receive_path"`
	ReceiveCID       int64  `json:"receive_cid,omitempty"`
	UserID           int64  `json:"user_id,omitempty"`
	UserName         string `json:"user_name,omitempty"`
	CookieConfigured bool   `json:"cookie_configured"`
}

type Sub115PoolRule struct {
	EmbyUserID   string `json:"emby_user_id"`
	EmbyUserName string `json:"emby_user_name"`
	AccountID    string `json:"account_id"`
	Enabled      bool   `json:"enabled"`
}

type Sub115PoolConfigPayload struct {
	Accounts []Sub115PoolAccountView `json:"accounts"`
	Rules    []Sub115PoolRule        `json:"rules"`
}

const legacySub115PoolAccountID = "legacy-sub115"

func (f *Flowpan) Sub115PoolConfig() Sub115PoolConfigPayload {
	accounts := f.sub115PoolAccounts()
	rules := f.sub115PoolRules()
	return Sub115PoolConfigPayload{Accounts: sub115PoolAccountViews(accounts), Rules: rules}
}

func (f *Flowpan) SaveSub115PoolConfig(payload Sub115PoolConfigPayload) (Sub115PoolConfigPayload, error) {
	f.sub115PoolMu.Lock()
	defer f.sub115PoolMu.Unlock()
	oldAccounts := f.sub115PoolAccounts()
	oldByID := map[string]Sub115PoolAccount{}
	for _, account := range oldAccounts {
		oldByID[account.ID] = account
	}
	next := make([]Sub115PoolAccount, 0, len(payload.Accounts))
	used := map[string]bool{}
	for index, view := range payload.Accounts {
		account := oldByID[strings.TrimSpace(view.ID)]
		account.ID = strings.TrimSpace(view.ID)
		if account.ID == "" {
			account.ID = newSub115PoolAccountID(index)
		}
		for used[account.ID] {
			account.ID = newSub115PoolAccountID(index + len(used) + 1)
		}
		used[account.ID] = true
		account.Name = strings.TrimSpace(view.Name)
		if account.Name == "" {
			account.Name = fmt.Sprintf("小号%d", len(next)+1)
		}
		device, err := f.resolveDevice(view.Device)
		if err != nil {
			return Sub115PoolConfigPayload{}, err
		}
		account.Device = device
		account.Enabled = view.Enabled
		account.ReceivePath = p115.CleanPath(view.ReceivePath)
		if account.ReceivePath == "" || account.ReceivePath == "/" {
			account.ReceivePath = "/FlowpanSub115"
		}
		if account.ReceivePath != oldByID[strings.TrimSpace(view.ID)].ReceivePath {
			account.ReceiveCID = 0
		} else if view.ReceiveCID > 0 {
			account.ReceiveCID = view.ReceiveCID
		}
		next = append(next, account)
	}
	rules := normalizeSub115PoolRules(payload.Rules, sub115PoolBindableAccountIDs(next))
	if err := f.saveSub115PoolConfigData(next, rules); err != nil {
		return Sub115PoolConfigPayload{}, err
	}
	return f.Sub115PoolConfig(), nil
}

func (f *Flowpan) Sub115PoolAccountForEmbyUser(embyUserID string) (Sub115PoolAccount, bool) {
	embyUserID = strings.TrimSpace(embyUserID)
	if embyUserID == "" {
		return Sub115PoolAccount{}, false
	}
	accounts := f.sub115PoolAccounts()
	byID := map[string]Sub115PoolAccount{}
	for _, account := range accounts {
		byID[account.ID] = account
	}
	for _, rule := range f.sub115PoolRules() {
		if !rule.Enabled || !strings.EqualFold(strings.TrimSpace(rule.EmbyUserID), embyUserID) {
			continue
		}
		account, ok := byID[strings.TrimSpace(rule.AccountID)]
		if !ok || !account.Enabled || strings.TrimSpace(account.CookieString) == "" {
			return Sub115PoolAccount{}, false
		}
		return account, true
	}
	return Sub115PoolAccount{}, false
}

// Sub115PoolRuleForEmbyUser reports an explicit binding before account
// normalization. Playback uses it to fail closed when a configured small
// account is disabled or no longer has a cookie instead of using the main
// account silently.
func (f *Flowpan) Sub115PoolRuleForEmbyUser(embyUserID string) (Sub115PoolRule, bool) {
	embyUserID = strings.TrimSpace(embyUserID)
	if embyUserID == "" {
		return Sub115PoolRule{}, false
	}
	cfg := f.Config()
	var rules []Sub115PoolRule
	if strings.TrimSpace(cfg.Sub115PoolRules) == "" || json.Unmarshal([]byte(cfg.Sub115PoolRules), &rules) != nil {
		return Sub115PoolRule{}, false
	}
	for _, rule := range rules {
		if rule.Enabled && strings.EqualFold(strings.TrimSpace(rule.EmbyUserID), embyUserID) {
			return rule, true
		}
	}
	return Sub115PoolRule{}, false
}

func (f *Flowpan) Sub115PoolRulesConfigured() bool {
	return len(f.sub115PoolRules()) > 0
}

func (f *Flowpan) GetSub115PoolLoginInfo(ctx context.Context, accountID string) (CloudLoginInfo, error) {
	return f.GetSub115PoolLoginInfoCached(ctx, accountID, false)
}

func (f *Flowpan) GetSub115PoolLoginInfoCached(ctx context.Context, accountID string, refresh bool) (CloudLoginInfo, error) {
	account, ok := f.sub115PoolAccountByID(accountID)
	if !ok {
		return CloudLoginInfo{}, errors.New("小号不存在")
	}
	if strings.TrimSpace(account.CookieString) == "" {
		return CloudLoginInfo{Verified: false}, nil
	}
	cacheKey := sub115PoolLoginInfoCacheKey(account)
	if !refresh {
		if cached, ok := cachedAccountLoginInfo(cacheKey); ok {
			return cached, nil
		}
	}
	return accountLoginInfoGroup.do(ctx, cacheKey, func() (CloudLoginInfo, error) {
		if !refresh {
			if cached, ok := cachedAccountLoginInfo(cacheKey); ok {
				return cached, nil
			}
		}
		return f.fetchSub115PoolLoginInfo(ctx, account, cacheKey)
	})
}

func (f *Flowpan) fetchSub115PoolLoginInfo(ctx context.Context, account Sub115PoolAccount, cacheKey string) (CloudLoginInfo, error) {
	client, err := f.sub115ClientForAccount(account)
	if err != nil {
		if fallback, ok := accountLoginInfoFallback(cacheKey, savedSub115PoolLoginInfo(account, err)); ok {
			return fallback, nil
		}
		return CloudLoginInfo{}, err
	}
	info, err := client.LoginInfo(ctx)
	if err != nil {
		if fallback, ok := accountLoginInfoFallback(cacheKey, savedSub115PoolLoginInfo(account, err)); ok {
			return fallback, nil
		}
		return CloudLoginInfo{}, err
	}
	if info.UserID == 0 {
		info.UserID = p115.UserIDFromCookieString(account.CookieString)
	}
	account.UserID = info.UserID
	account.UserName = info.UserName
	_ = f.upsertSub115PoolAccount(account)
	result := CloudLoginInfo{
		UserID:     info.UserID,
		UserName:   info.UserName,
		SizeUsed:   info.SizeUsed,
		SizeTotal:  info.SizeTotal,
		Configured: true,
		Verified:   true,
	}
	saveAccountLoginInfo(cacheKey, result)
	return result, nil
}

func (f *Flowpan) RequestSub115PoolLoginQRCode(ctx context.Context, accountID string, device string) (p115.QRToken, error) {
	cfg := f.Config()
	account, ok := f.sub115PoolAccountByID(accountID)
	if !ok {
		return p115.QRToken{}, errors.New("小号不存在")
	}
	device, err := f.resolveQRCodeLoginDevice(device)
	if err != nil {
		return p115.QRToken{}, err
	}
	client, err := p115.NewClient()
	if err != nil {
		return p115.QRToken{}, err
	}
	client.SetStatsLabel("115小号:" + account.Name)
	client.SetAPIWaitTime(cfg.APIWaitTime)
	token, err := client.LoginQRCodeToken(ctx, device)
	if err != nil {
		return p115.QRToken{}, err
	}
	account.Device = device
	_ = f.upsertSub115PoolAccount(account)
	return token, nil
}

func (f *Flowpan) BindSub115PoolDeviceLogin(ctx context.Context, accountID string, uid string, device string) (*LoginResult, error) {
	cfg := f.Config()
	account, ok := f.sub115PoolAccountByID(accountID)
	if !ok {
		return nil, errors.New("小号不存在")
	}
	device, err := f.resolveQRCodeLoginDevice(device)
	if err != nil {
		return nil, err
	}
	client, err := p115.NewClient()
	if err != nil {
		return nil, err
	}
	client.SetStatsLabel("115小号:" + account.Name)
	client.SetAPIWaitTime(cfg.APIWaitTime)
	cookieText, err := client.CompleteDeviceLogin(ctx, uid, device)
	if err != nil {
		return nil, err
	}
	account = applySub115PoolLoginCookie(account, cookieText)
	if duplicate, ok := f.duplicateSub115PoolUserAccount(account.ID, account.UserID); ok {
		return nil, fmt.Errorf("该115账号已登录到 %s，请换一个小号或先删除重复账号", duplicate.Name)
	}
	account.Device = device
	if err := f.upsertSub115PoolAccount(account); err != nil {
		return nil, err
	}
	return &LoginResult{
		Message:     "号池小号扫码登录成功",
		UserID:      account.UserID,
		Device:      device,
		DeviceName:  p115.AvailableDevices[device],
		CookiesPath: f.paths.ConfigFile,
	}, nil
}

func (f *Flowpan) ListSub115PoolDirs(ctx context.Context, accountID string, target string) (Sub115DirList, error) {
	return f.ListSub115PoolDirsWithCID(ctx, accountID, target, 0, 0, false)
}

func (f *Flowpan) ListSub115PoolDirsWithCID(ctx context.Context, accountID string, target string, targetCID int64, parentCID int64, onlyDirs bool) (Sub115DirList, error) {
	account, ok := f.sub115PoolAccountByID(accountID)
	if !ok {
		return Sub115DirList{}, errors.New("小号不存在")
	}
	client, err := f.sub115ClientForAccount(account)
	if err != nil {
		return Sub115DirList{}, err
	}
	return f.listSub115DirsWithClient(ctx, client, p115.NormalizeLoginDevice(account.Device), "pool:"+account.ID, target, targetCID, parentCID, onlyDirs)
}

func (f *Flowpan) sub115PoolAccounts() []Sub115PoolAccount {
	cfg := f.Config()
	var accounts []Sub115PoolAccount
	rawAccounts := strings.TrimSpace(cfg.Sub115PoolAccounts)
	if rawAccounts != "" {
		_ = json.Unmarshal([]byte(rawAccounts), &accounts)
		return normalizeSub115PoolAccounts(accounts)
	}
	if strings.TrimSpace(cfg.Sub115CookieString) != "" {
		accounts = append(accounts, Sub115PoolAccount{
			ID:           legacySub115PoolAccountID,
			Name:         "小号1",
			Enabled:      true,
			Device:       cfg.Sub115Device,
			CookieString: p115.NormalizeCookieString(cfg.Sub115CookieString),
			ReceivePath:  cfg.Sub115ReceivePath,
			ReceiveCID:   cfg.Sub115ReceiveCID,
			UserID:       p115.UserIDFromCookieString(cfg.Sub115CookieString),
		})
	}
	return normalizeSub115PoolAccounts(accounts)
}

func (f *Flowpan) sub115PoolRules() []Sub115PoolRule {
	cfg := f.Config()
	var rules []Sub115PoolRule
	if strings.TrimSpace(cfg.Sub115PoolRules) != "" {
		_ = json.Unmarshal([]byte(cfg.Sub115PoolRules), &rules)
	}
	return normalizeSub115PoolRules(rules, sub115PoolBindableAccountIDs(f.sub115PoolAccounts()))
}

func (f *Flowpan) saveSub115PoolAccounts(accounts []Sub115PoolAccount) error {
	data, err := json.Marshal(normalizeSub115PoolAccounts(accounts))
	if err != nil {
		return err
	}
	return f.updateConfig(func(cfg *core.Config) {
		cfg.Sub115PoolAccounts = string(data)
	})
}

func (f *Flowpan) saveSub115PoolConfigData(accounts []Sub115PoolAccount, rules []Sub115PoolRule) error {
	accountsData, err := json.Marshal(normalizeSub115PoolAccounts(accounts))
	if err != nil {
		return err
	}
	rulesData, err := json.Marshal(normalizeSub115PoolRules(rules, sub115PoolBindableAccountIDs(accounts)))
	if err != nil {
		return err
	}
	return f.updateConfig(func(cfg *core.Config) {
		cfg.Sub115PoolAccounts = string(accountsData)
		cfg.Sub115PoolRules = string(rulesData)
	})
}

func (f *Flowpan) upsertSub115PoolAccount(account Sub115PoolAccount) error {
	f.sub115PoolMu.Lock()
	defer f.sub115PoolMu.Unlock()
	accounts := f.sub115PoolAccounts()
	for i := range accounts {
		if accounts[i].ID == account.ID {
			accounts[i] = account
			return f.saveSub115PoolAccounts(accounts)
		}
	}
	accounts = append(accounts, account)
	return f.saveSub115PoolAccounts(accounts)
}

func (f *Flowpan) sub115PoolAccountByID(accountID string) (Sub115PoolAccount, bool) {
	accountID = strings.TrimSpace(accountID)
	for _, account := range f.sub115PoolAccounts() {
		if account.ID == accountID {
			return account, true
		}
	}
	return Sub115PoolAccount{}, false
}

func (f *Flowpan) duplicateSub115PoolUserAccount(accountID string, userID int64) (Sub115PoolAccount, bool) {
	if userID == 0 {
		return Sub115PoolAccount{}, false
	}
	accountID = strings.TrimSpace(accountID)
	for _, account := range f.sub115PoolAccounts() {
		if account.ID == accountID {
			continue
		}
		existingUserID := account.UserID
		if existingUserID == 0 {
			existingUserID = p115.UserIDFromCookieString(account.CookieString)
		}
		if existingUserID == userID && strings.TrimSpace(account.CookieString) != "" {
			return account, true
		}
	}
	return Sub115PoolAccount{}, false
}

func sub115PoolAccountViews(accounts []Sub115PoolAccount) []Sub115PoolAccountView {
	views := make([]Sub115PoolAccountView, 0, len(accounts))
	for _, account := range accounts {
		views = append(views, Sub115PoolAccountView{
			ID:               account.ID,
			Name:             account.Name,
			Enabled:          account.Enabled,
			Device:           account.Device,
			ReceivePath:      account.ReceivePath,
			ReceiveCID:       account.ReceiveCID,
			UserID:           account.UserID,
			UserName:         account.UserName,
			CookieConfigured: strings.TrimSpace(account.CookieString) != "",
		})
	}
	return views
}

func normalizeSub115PoolAccounts(accounts []Sub115PoolAccount) []Sub115PoolAccount {
	result := make([]Sub115PoolAccount, 0, len(accounts))
	used := map[string]bool{}
	for i, account := range accounts {
		account.ID = strings.TrimSpace(account.ID)
		if account.ID == "" {
			account.ID = newSub115PoolAccountID(i)
		}
		if used[account.ID] {
			account.ID = newSub115PoolAccountID(i + len(used) + 1)
		}
		used[account.ID] = true
		account.Name = strings.TrimSpace(account.Name)
		if account.Name == "" {
			account.Name = fmt.Sprintf("小号%d", len(result)+1)
		}
		account.Device = strings.TrimSpace(account.Device)
		if account.Device == "" {
			account.Device = core.DefaultDevice
		}
		account.CookieString = p115.NormalizeCookieString(account.CookieString)
		account.ReceivePath = p115.CleanPath(account.ReceivePath)
		if account.ReceivePath == "" || account.ReceivePath == "/" {
			account.ReceivePath = "/FlowpanSub115"
		}
		if account.UserID == 0 {
			account.UserID = p115.UserIDFromCookieString(account.CookieString)
		}
		result = append(result, account)
	}
	return result
}

func normalizeSub115PoolRules(rules []Sub115PoolRule, allowed map[string]bool) []Sub115PoolRule {
	result := make([]Sub115PoolRule, 0, len(rules))
	seen := map[string]bool{}
	for _, rule := range rules {
		rule.EmbyUserID = strings.TrimSpace(rule.EmbyUserID)
		rule.EmbyUserName = strings.TrimSpace(rule.EmbyUserName)
		rule.AccountID = strings.TrimSpace(rule.AccountID)
		if rule.EmbyUserID == "" || rule.AccountID == "" {
			continue
		}
		if allowed != nil && !allowed[rule.AccountID] {
			continue
		}
		key := strings.ToLower(rule.EmbyUserID)
		if seen[key] {
			continue
		}
		seen[key] = true
		rule.Enabled = true
		result = append(result, rule)
	}
	return result
}

func sub115PoolBindableAccountIDs(accounts []Sub115PoolAccount) map[string]bool {
	allowed := map[string]bool{}
	for _, account := range normalizeSub115PoolAccounts(accounts) {
		if !account.Enabled || strings.TrimSpace(account.CookieString) == "" {
			continue
		}
		allowed[account.ID] = true
	}
	return allowed
}

func applySub115PoolLoginCookie(account Sub115PoolAccount, cookieText string) Sub115PoolAccount {
	oldUserID := account.UserID
	if oldUserID == 0 {
		oldUserID = p115.UserIDFromCookieString(account.CookieString)
	}
	account.CookieString = p115.NormalizeCookieString(cookieText)
	account.UserID = p115.UserIDFromCookieString(account.CookieString)
	account.Enabled = true
	if oldUserID != 0 && account.UserID != 0 && oldUserID != account.UserID {
		account.ReceiveCID = 0
		account.UserName = ""
	}
	account.ReceivePath = p115.CleanPath(account.ReceivePath)
	if account.ReceivePath == "" || account.ReceivePath == "/" {
		account.ReceivePath = "/FlowpanSub115"
	}
	return account
}

func newSub115PoolAccountID(index int) string {
	return "sub115-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.Itoa(index+1)
}

func savedSub115PoolLoginInfo(account Sub115PoolAccount, err error) CloudLoginInfo {
	if strings.TrimSpace(account.CookieString) == "" {
		return CloudLoginInfo{}
	}
	userID := account.UserID
	if userID == 0 {
		userID = p115.UserIDFromCookieString(account.CookieString)
	}
	userName := strings.TrimSpace(account.UserName)
	if userName == "" {
		userName = "已保存"
	}
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	return CloudLoginInfo{
		UserID:     userID,
		UserName:   userName,
		Configured: true,
		Verified:   false,
		Error:      errText,
	}
}
