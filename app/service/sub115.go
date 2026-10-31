package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type Sub115ConfigPayload struct {
	Enabled     bool   `json:"enabled"`
	Device      string `json:"device"`
	ReceivePath string `json:"receive_path"`
}

type PlaybackRedirect struct {
	URL            string
	Mode           string
	Pickcode       string
	SourcePickcode string
}

type Sub115DirList struct {
	Current       string          `json:"current"`
	CurrentID     int64           `json:"current_id,omitempty"`
	CurrentIDText string          `json:"current_id_text,omitempty"`
	ParentID      int64           `json:"parent_id,omitempty"`
	ParentIDText  string          `json:"parent_id_text,omitempty"`
	Parent        string          `json:"parent"`
	Items         []Sub115DirItem `json:"items"`
}

type Sub115DirItem struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Type         string `json:"type"`
	IsDir        bool   `json:"is_dir"`
	ID           int64  `json:"id,omitempty"`
	IDText       string `json:"id_text,omitempty"`
	ParentID     int64  `json:"parent_id,omitempty"`
	ParentIDText string `json:"parent_id_text,omitempty"`
	Size         int64  `json:"size,omitempty"`
	Pickcode     string `json:"pickcode,omitempty"`
	SHA1         string `json:"sha1,omitempty"`
	UpdateTime   int64  `json:"update_time,omitempty"`
}

const sub115Mode = "sub115"

const (
	sub115TransferUserAgent = "Mozilla/5.0 FlowpanSub115/1.0"
	sub115MaxRangeRead      = 8 * 1024 * 1024
	sub115SourceInfoTTL     = 10 * time.Minute
	sub115PoolPlaybackTTL   = 2 * time.Minute
)

var sub115SourceInfoCache = struct {
	sync.Mutex
	items map[string]sub115SourceInfoCacheEntry
}{items: map[string]sub115SourceInfoCacheEntry{}}

var sub115RangeHTTPClient = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       3 * time.Minute,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	},
}

type sub115SourceInfoCacheEntry struct {
	entry     p115.Entry
	expiresAt time.Time
}

type sub115SourceURLPrefetch struct {
	done    chan struct{}
	rawURL  string
	err     error
	started time.Time
}

type sub115UploadInfoPrefetch struct {
	done chan struct{}
	err  error
}

func (f *Flowpan) Sub115Config() Sub115ConfigPayload {
	cfg := f.Config()
	return Sub115ConfigPayload{
		Enabled:     cfg.Sub115Enabled,
		Device:      cfg.Sub115Device,
		ReceivePath: cfg.Sub115ReceivePath,
	}
}

func (f *Flowpan) SaveSub115Config(payload Sub115ConfigPayload) (Sub115ConfigPayload, error) {
	device, err := f.resolveDevice(payload.Device)
	if err != nil {
		return Sub115ConfigPayload{}, err
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Sub115Enabled = payload.Enabled
		cfg.Sub115Device = device
		oldReceivePath := p115.CleanPath(cfg.Sub115ReceivePath)
		cfg.Sub115ReceivePath = p115.CleanPath(payload.ReceivePath)
		if cfg.Sub115ReceivePath == "" || cfg.Sub115ReceivePath == "/" {
			cfg.Sub115ReceivePath = "/FlowpanSub115"
		}
		if oldReceivePath != cfg.Sub115ReceivePath {
			cfg.Sub115ReceiveCID = 0
		}
	}); err != nil {
		return Sub115ConfigPayload{}, err
	}
	return f.Sub115Config(), nil
}

func (f *Flowpan) GetSub115LoginInfo(ctx context.Context) (CloudLoginInfo, error) {
	return f.GetSub115LoginInfoCached(ctx, false)
}

func (f *Flowpan) GetSub115LoginInfoCached(ctx context.Context, refresh bool) (CloudLoginInfo, error) {
	cfg := f.Config()
	if strings.TrimSpace(cfg.Sub115CookieString) == "" {
		return CloudLoginInfo{Verified: false}, nil
	}
	cacheKey := sub115LoginInfoCacheKey(cfg)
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
		return f.fetchSub115LoginInfo(ctx, cfg, cacheKey)
	})
}

func (f *Flowpan) fetchSub115LoginInfo(ctx context.Context, cfg core.Config, cacheKey string) (CloudLoginInfo, error) {
	client, err := f.sub115ClientWithConfig(cfg)
	if err != nil {
		if fallback, ok := accountLoginInfoFallback(cacheKey, f.savedSub115LoginInfo(cfg, err)); ok {
			return fallback, nil
		}
		return CloudLoginInfo{Verified: false}, nil
	}
	info, err := client.LoginInfo(ctx)
	if err != nil {
		if fallback, ok := accountLoginInfoFallback(cacheKey, f.savedSub115LoginInfo(cfg, err)); ok {
			return fallback, nil
		}
		return CloudLoginInfo{}, err
	}
	if info.UserID == 0 {
		info.UserID = p115.UserIDFromCookieString(cfg.Sub115CookieString)
	}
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

func (f *Flowpan) savedSub115LoginInfo(cfg core.Config, err error) CloudLoginInfo {
	cookieText := p115.NormalizeCookieString(cfg.Sub115CookieString)
	if cookieText == "" {
		return CloudLoginInfo{}
	}
	return CloudLoginInfo{
		UserID:     p115.UserIDFromCookieString(cookieText),
		UserName:   "已保存",
		Configured: true,
		Verified:   false,
		Error:      err.Error(),
	}
}

func (f *Flowpan) RequestSub115LoginQRCode(ctx context.Context, device string) (p115.QRToken, error) {
	cfg := f.Config()
	device, err := f.resolveQRCodeLoginDevice(device)
	if err != nil {
		return p115.QRToken{}, err
	}
	client, err := p115.NewClient()
	if err != nil {
		return p115.QRToken{}, err
	}
	client.SetStatsLabel("115小号")
	client.SetAPIWaitTime(cfg.APIWaitTime)
	token, err := client.LoginQRCodeToken(ctx, device)
	if err != nil {
		return p115.QRToken{}, err
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Sub115Device = device
	}); err != nil {
		return p115.QRToken{}, err
	}
	return token, nil
}

func (f *Flowpan) CheckSub115QRCode(ctx context.Context, token p115.QRToken) (int, string, error) {
	cfg := f.Config()
	client, err := p115.NewClient()
	if err != nil {
		return 0, "", err
	}
	client.SetStatsLabel("115小号")
	client.SetAPIWaitTime(cfg.APIWaitTime)
	return client.CheckQRCodeStatus(ctx, token)
}

func (f *Flowpan) BindSub115DeviceLogin(ctx context.Context, uid string, device string) (*LoginResult, error) {
	cfg := f.Config()
	device, err := f.resolveQRCodeLoginDevice(device)
	if err != nil {
		return nil, err
	}
	client, err := p115.NewClient()
	if err != nil {
		return nil, err
	}
	client.SetStatsLabel("115小号")
	client.SetAPIWaitTime(cfg.APIWaitTime)
	cookieText, err := client.CompleteDeviceLogin(ctx, uid, device)
	if err != nil {
		return nil, err
	}
	cookieText = p115.NormalizeCookieString(cookieText)
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Sub115CookieString = cookieText
		cfg.Sub115Device = device
	}); err != nil {
		return nil, err
	}
	return &LoginResult{
		Message:     "小号扫码登录成功",
		UserID:      p115.UserIDFromCookieString(cookieText),
		Device:      device,
		DeviceName:  p115.AvailableDevices[device],
		CookiesPath: f.paths.ConfigFile,
	}, nil
}

func (f *Flowpan) ListSub115Dirs(ctx context.Context, target string) (Sub115DirList, error) {
	return f.ListSub115DirsWithCID(ctx, target, 0, 0, false)
}

func (f *Flowpan) ListSub115DirsWithCID(ctx context.Context, target string, targetCID int64, parentCID int64, onlyDirs bool) (Sub115DirList, error) {
	client, account, device, err := f.plugin115ClientWithDevice(recycleAccountSub115)
	if err != nil {
		return Sub115DirList{}, err
	}
	return f.listSub115DirsWithClient(ctx, client, device, account, target, targetCID, parentCID, onlyDirs)
}

func (f *Flowpan) listSub115DirsWithClient(ctx context.Context, client *p115.Client, device string, account string, target string, targetCID int64, parentCID int64, onlyDirs bool) (Sub115DirList, error) {
	target = p115.CleanPath(target)
	cid := targetCID
	if cid <= 0 && target != "/" {
		var err error
		cid, err = f.clean115FolderDirID(ctx, client, device, account, target)
		if err != nil {
			return Sub115DirList{}, err
		}
	}
	items, err := f.clean115FolderListAll(ctx, client, device, account, cid)
	if err != nil && targetCID > 0 {
		f.log("[115-sub] dirs list by cid failed account=%s path=%s cid=%d device=%s err=%v; retry path getid", account, target, targetCID, device, err)
		refreshedCID, refreshErr := f.clean115FolderDirID(ctx, client, device, account, target)
		if refreshErr == nil && refreshedCID > 0 {
			cid = refreshedCID
			items, err = f.clean115FolderListAll(ctx, client, device, account, cid)
		}
	}
	if err != nil {
		return Sub115DirList{}, err
	}
	out := make([]Sub115DirItem, 0)
	for _, item := range items {
		if onlyDirs && !item.IsDir {
			continue
		}
		itemPath := item.Path
		if itemPath == "" {
			itemPath = path.Join(target, item.Name)
			if !strings.HasPrefix(itemPath, "/") {
				itemPath = "/" + itemPath
			}
		}
		itemType := "file"
		if item.IsDir {
			itemType = "dir"
		}
		out = append(out, Sub115DirItem{
			Name:         item.Name,
			Path:         p115.CleanPath(itemPath),
			Type:         itemType,
			IsDir:        item.IsDir,
			ID:           item.ID,
			IDText:       strconv.FormatInt(item.ID, 10),
			ParentID:     item.ParentID,
			ParentIDText: strconv.FormatInt(item.ParentID, 10),
			Size:         item.Size,
			Pickcode:     item.Pickcode,
			SHA1:         item.SHA1,
			UpdateTime:   item.UpdateTime,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	parent := ""
	if target != "/" {
		parent = path.Dir(target)
		if parent == "." {
			parent = "/"
		}
	}
	return Sub115DirList{
		Current:       target,
		CurrentID:     cid,
		CurrentIDText: strconv.FormatInt(cid, 10),
		ParentID:      parentCID,
		ParentIDText:  strconv.FormatInt(parentCID, 10),
		Parent:        parent,
		Items:         out,
	}, nil
}

func (f *Flowpan) PlaybackRedirectURL(ctx context.Context, pickcode string, userAgent string, cacheIdentity ...string) (result PlaybackRedirect, resultErr error) {
	started := time.Now()
	cacheStatus := "shared"
	prefix := "direct"
	if firstPlaybackCacheIdentity(cacheIdentity) == "fntv" {
		prefix = "fntv"
	}
	defer func() {
		if resultErr != nil {
			f.log("[%s][resolve] failed pickcode=%s cache=%s ua=%q duration=%s error_type=%T", prefix, strings.ToLower(strings.TrimSpace(pickcode)), cacheStatus, playbackLogUA(userAgent), time.Since(started).Round(time.Millisecond), resultErr)
			return
		}
		f.log("[%s][resolve] success pickcode=%s mode=%s cache=%s layer=playback ua=%q duration=%s", prefix, strings.ToLower(strings.TrimSpace(pickcode)), result.Mode, cacheStatus, playbackLogUA(userAgent), time.Since(started).Round(time.Millisecond))
	}()
	cfg := f.Config()
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if !cfg.Sub115Enabled {
		cacheKey := playbackRedirectCacheKey(f.PlaybackDirectURLCacheScope("", false), pickcode, userAgent, cacheIdentity...)
		if cached, ok := cachedPlaybackRedirect(cacheKey); ok {
			cacheStatus = "hit"
			return cached, nil
		}
		return playbackRedirectGroup.do(ctx, cacheKey, func() (PlaybackRedirect, error) {
			cacheStatus = "miss"
			if cached, ok := cachedPlaybackRedirect(cacheKey); ok {
				cacheStatus = "hit"
				return cached, nil
			}
			rawURL, err := f.redirectURLFast(ctx, cfg, pickcode, userAgent)
			if err != nil {
				if stale, expiresAt, ok := stalePlaybackRedirect(cacheKey); ok && playbackRedirectFallbackAllowed(expiresAt) {
					f.log("[115][direct] refresh failed fallback=stale pickcode=%s err=%v", pickcode, err)
					cacheStatus = "stale"
					return stale, nil
				}
				return PlaybackRedirect{}, err
			}
			redirect := PlaybackRedirect{URL: rawURL, Mode: "main115", Pickcode: pickcode, SourcePickcode: pickcode}
			savePlaybackRedirect(cacheKey, redirect)
			return redirect, nil
		})
	}
	subUserID := p115.UserIDFromCookieString(cfg.Sub115CookieString)
	cacheKey := sub115RedirectCacheKey(subUserID, cfg.Sub115ReceivePath, pickcode, userAgent, cacheIdentity...)
	if cached, ok := cachedSub115PlaybackRedirect(cacheKey); ok {
		cacheStatus = "hit"
		return cached, nil
	}
	return sub115RedirectGroup.do(ctx, cacheKey, func() (PlaybackRedirect, error) {
		cacheStatus = "miss"
		if cached, ok := cachedSub115PlaybackRedirect(cacheKey); ok {
			cacheStatus = "hit"
			return cached, nil
		}
		f.log("[115-sub] mode=on source_pickcode=%s target=%s", pickcode, cfg.Sub115ReceivePath)
		entry, err := f.resolveSub115PlaybackEntryGrouped(ctx, cfg, pickcode)
		if err != nil {
			f.log("[115-sub] fallback=disabled source_pickcode=%s err=%v", pickcode, err)
			return PlaybackRedirect{}, err
		}
		client, err := f.sub115ClientFastWithConfig(cfg)
		if err != nil {
			f.log("[115-sub] fallback=disabled source_pickcode=%s err=%v", pickcode, err)
			return PlaybackRedirect{}, err
		}
		rawURL, err := client.CookieDownloadURL(ctx, entry.Pickcode, userAgent)
		if err != nil {
			deleteSub115PlaybackRedirect(cacheKey)
			f.log("[115-sub] direct failed source_pickcode=%s sub_pickcode=%s err=%v", pickcode, entry.Pickcode, err)
			if isSub115MissingFileError(err) {
				subUserID := p115.UserIDFromCookieString(client.SaveCookieString())
				if subUserID != 0 {
					_ = core.DeleteSub115PlaybackCache(f.paths, subUserID, cfg.Sub115ReceivePath, pickcode)
					f.log("[115-sub] stale cache deleted source_pickcode=%s sub_pickcode=%s", pickcode, entry.Pickcode)
				}
				retryEntry, retryErr := f.resolveSub115PlaybackEntryGrouped(ctx, cfg, pickcode)
				if retryErr == nil && retryEntry.Pickcode != "" && retryEntry.Pickcode != entry.Pickcode {
					rawURL, err = client.CookieDownloadURL(ctx, retryEntry.Pickcode, userAgent)
					if err == nil {
						f.log("[115-sub] direct retry ok source_pickcode=%s sub_pickcode=%s name=%s", pickcode, retryEntry.Pickcode, trimLogName(retryEntry.Name))
						redirect := PlaybackRedirect{URL: rawURL, Mode: sub115Mode, Pickcode: retryEntry.Pickcode, SourcePickcode: pickcode}
						saveSub115PlaybackRedirect(cacheKey, redirect)
						return redirect, nil
					}
					f.log("[115-sub] direct retry failed source_pickcode=%s sub_pickcode=%s err=%v", pickcode, retryEntry.Pickcode, err)
				} else if retryErr != nil {
					f.log("[115-sub] stale cache retry resolve failed source_pickcode=%s err=%v", pickcode, retryErr)
				}
			}
			return PlaybackRedirect{}, err
		}
		f.log("[115-sub] direct ok source_pickcode=%s sub_pickcode=%s name=%s", pickcode, entry.Pickcode, trimLogName(entry.Name))
		redirect := PlaybackRedirect{URL: rawURL, Mode: sub115Mode, Pickcode: entry.Pickcode, SourcePickcode: pickcode}
		saveSub115PlaybackRedirect(cacheKey, redirect)
		return redirect, nil
	})
}

func (f *Flowpan) PlaybackRedirectURLForSub115Account(ctx context.Context, pickcode string, userAgent string, accountID string, cacheIdentity ...string) (PlaybackRedirect, error) {
	cfg := f.Config()
	account, ok := f.sub115PoolAccountByID(accountID)
	if !ok {
		return PlaybackRedirect{}, errors.New("绑定的小号不存在")
	}
	if !account.Enabled {
		return PlaybackRedirect{}, errors.New("绑定的小号已停用")
	}
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	subUserID := p115.UserIDFromCookieString(account.CookieString)
	cacheKey := sub115RedirectCacheKey(subUserID, account.ReceivePath, pickcode, userAgent, cacheIdentity...)
	if cached, ok := cachedSub115PlaybackRedirect(cacheKey); ok {
		return cached, nil
	}
	return sub115RedirectGroup.do(ctx, cacheKey, func() (PlaybackRedirect, error) {
		workCtx, cancel := sub115PoolPlaybackContext(ctx)
		defer cancel()
		if cached, ok := cachedSub115PlaybackRedirect(cacheKey); ok {
			return cached, nil
		}
		f.log("[115-sub] pool mode=on account=%s source_pickcode=%s target=%s", account.ID, pickcode, account.ReceivePath)
		entry, err := f.resolveSub115PoolPlaybackEntryGrouped(workCtx, cfg, pickcode, account)
		if err != nil {
			f.log("[115-sub] pool failed account=%s source_pickcode=%s err=%v", account.ID, pickcode, err)
			return PlaybackRedirect{}, err
		}
		client, err := f.sub115ClientForAccountFastWithConfig(cfg, account)
		if err != nil {
			f.log("[115-sub] pool client failed account=%s source_pickcode=%s err=%v", account.ID, pickcode, err)
			return PlaybackRedirect{}, err
		}
		rawURL, err := client.CookieDownloadURL(workCtx, entry.Pickcode, userAgent)
		if err != nil {
			deleteSub115PlaybackRedirect(cacheKey)
			f.log("[115-sub] pool direct failed account=%s source_pickcode=%s sub_pickcode=%s err=%v", account.ID, pickcode, entry.Pickcode, err)
			if isSub115MissingFileError(err) {
				subUserID := p115.UserIDFromCookieString(client.SaveCookieString())
				if subUserID != 0 {
					_ = core.DeleteSub115PlaybackCache(f.paths, subUserID, account.ReceivePath, pickcode)
				}
				retryEntry, retryErr := f.resolveSub115PoolPlaybackEntryGrouped(workCtx, cfg, pickcode, account)
				if retryErr == nil && retryEntry.Pickcode != "" && retryEntry.Pickcode != entry.Pickcode {
					rawURL, err = client.CookieDownloadURL(workCtx, retryEntry.Pickcode, userAgent)
					if err == nil {
						redirect := PlaybackRedirect{URL: rawURL, Mode: sub115Mode, Pickcode: retryEntry.Pickcode, SourcePickcode: pickcode}
						saveSub115PlaybackRedirect(cacheKey, redirect)
						return redirect, nil
					}
				} else if retryErr != nil {
					f.log("[115-sub] pool retry resolve failed account=%s source_pickcode=%s err=%v", account.ID, pickcode, retryErr)
					return PlaybackRedirect{}, fmt.Errorf("小号缓存文件已失效，重新秒传失败: %w", retryErr)
				}
			}
			return PlaybackRedirect{}, err
		}
		f.log("[115-sub] pool direct ok account=%s source_pickcode=%s sub_pickcode=%s name=%s", account.ID, pickcode, entry.Pickcode, trimLogName(entry.Name))
		redirect := PlaybackRedirect{URL: rawURL, Mode: sub115Mode, Pickcode: entry.Pickcode, SourcePickcode: pickcode}
		saveSub115PlaybackRedirect(cacheKey, redirect)
		return redirect, nil
	})
}

func sub115PoolPlaybackContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		return context.WithTimeout(context.Background(), sub115PoolPlaybackTTL)
	}
	return context.WithTimeout(context.WithoutCancel(parent), sub115PoolPlaybackTTL)
}

func (f *Flowpan) ResolveSub115PlaybackEntry(ctx context.Context, pickcode string) (p115.Entry, error) {
	return f.resolveSub115PlaybackEntryGrouped(ctx, f.Config(), pickcode)
}

func (f *Flowpan) resolveSub115PlaybackEntryGrouped(ctx context.Context, cfg core.Config, pickcode string) (p115.Entry, error) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	key := strings.Join([]string{
		strconv.FormatInt(p115.UserIDFromCookieString(cfg.Sub115CookieString), 10),
		strings.TrimSpace(cfg.Sub115ReceivePath),
		pickcode,
	}, "\x00")
	return sub115Group.do(ctx, key, func() (p115.Entry, error) {
		return f.resolveSub115PlaybackEntry(ctx, cfg, pickcode)
	})
}

func (f *Flowpan) ResolveSub115PoolPlaybackEntry(ctx context.Context, pickcode string, account Sub115PoolAccount) (p115.Entry, error) {
	return f.resolveSub115PoolPlaybackEntryGrouped(ctx, f.Config(), pickcode, account)
}

func (f *Flowpan) resolveSub115PoolPlaybackEntryGrouped(ctx context.Context, cfg core.Config, pickcode string, account Sub115PoolAccount) (p115.Entry, error) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	key := strings.Join([]string{
		account.ID,
		strconv.FormatInt(p115.UserIDFromCookieString(account.CookieString), 10),
		strings.TrimSpace(account.ReceivePath),
		pickcode,
	}, "\x00")
	return sub115Group.do(ctx, key, func() (p115.Entry, error) {
		return f.resolveSub115PoolPlaybackEntry(ctx, cfg, pickcode, account)
	})
}

func (f *Flowpan) resolveSub115PoolPlaybackEntry(ctx context.Context, cfg core.Config, pickcode string, account Sub115PoolAccount) (p115.Entry, error) {
	if !p115.IsLikelyPickcode(pickcode) {
		return p115.Entry{}, fmt.Errorf("Bad pickcode: %s", pickcode)
	}
	if strings.TrimSpace(account.CookieString) == "" {
		return p115.Entry{}, errors.New("小号未登录，请先在号池规则中完成登录")
	}
	subClient, err := f.sub115ClientForAccountFastWithConfig(cfg, account)
	if err != nil {
		return p115.Entry{}, err
	}
	subUserID := p115.UserIDFromCookieString(subClient.SaveCookieString())
	if subUserID == 0 {
		return p115.Entry{}, errors.New("小号 Cookie 缺少 UID")
	}
	receivePath := p115.CleanPath(account.ReceivePath)
	if receivePath == "" || receivePath == "/" {
		receivePath = "/FlowpanSub115"
	}
	if cached, ok, err := core.GetSub115PlaybackCache(f.paths, subUserID, receivePath, pickcode); err == nil && ok {
		entry, cacheErr := f.cachedSub115Entry(ctx, subClient, cached, p115.Entry{})
		if cacheErr == nil {
			f.log("[115-sub] pool cache hit account=%s source_pickcode=%s sub_pickcode=%s", account.ID, pickcode, entry.Pickcode)
			return entry, nil
		}
		_ = core.DeleteSub115PlaybackCache(f.paths, subUserID, receivePath, pickcode)
	} else if err != nil {
		f.log("[115-sub] pool cache read failed account=%s source_pickcode=%s err=%v", account.ID, pickcode, err)
	}
	uploadInfoClient, _ := f.sub115ClientForAccountFastWithConfig(cfg, account)
	uploadInfoPrefetch := startSub115UploadInfoPrefetch(ctx, uploadInfoClient)
	source, err := f.sub115SourceInfo(ctx, pickcode)
	if err != nil {
		return p115.Entry{}, fmt.Errorf("大号文件信息失败: %w", err)
	}
	if source.IsDir {
		return p115.Entry{}, errors.New("小号模式不支持目录播放")
	}
	if source.Name == "" {
		return p115.Entry{}, errors.New("大号文件名为空")
	}
	if source.ID <= 0 {
		return p115.Entry{}, errors.New("大号文件 ID 为空")
	}
	targetID, err := f.sub115PoolReceiveCID(ctx, subClient, account)
	if err != nil {
		return p115.Entry{}, fmt.Errorf("小号接收目录准备失败: %w", err)
	}
	if strings.TrimSpace(source.SHA1) == "" {
		return p115.Entry{}, errors.New("大号文件缺少 SHA1，无法走小号秒传")
	}
	if err := waitSub115UploadInfoPrefetch(ctx, uploadInfoPrefetch); err != nil {
		f.log("[115-sub] pool upload info prefetch failed account=%s source_pickcode=%s err=%v", account.ID, pickcode, err)
	}
	sourceURLPrefetch := f.startSub115SourceURLPrefetch(ctx, cfg, pickcode)
	f.log("[115-sub] pool rapid start account=%s source_pickcode=%s file_id=%d size=%d sha1=%s name=%s", account.ID, pickcode, source.ID, source.Size, source.SHA1, trimLogName(source.Name))
	uploadResult, err := f.sub115RapidUpload(ctx, subClient, pickcode, p115.RapidUploadOptions{
		Name:          source.Name,
		Size:          source.Size,
		SHA1:          source.SHA1,
		TargetCID:     targetID,
		ReadRangeSHA1: f.sub115RangeSHA1Reader(cfg, pickcode, sourceURLPrefetch),
	})
	if err != nil {
		account.ReceiveCID = 0
		_ = f.upsertSub115PoolAccount(account)
		if retryTargetID, retryErr := f.sub115PoolReceiveCID(ctx, subClient, account); retryErr == nil && retryTargetID != targetID {
			targetID = retryTargetID
			uploadResult, err = f.sub115RapidUpload(ctx, subClient, pickcode, p115.RapidUploadOptions{
				Name:          source.Name,
				Size:          source.Size,
				SHA1:          source.SHA1,
				TargetCID:     targetID,
				ReadRangeSHA1: f.sub115RangeSHA1Reader(cfg, pickcode, sourceURLPrefetch),
			})
		}
	}
	if err != nil {
		return p115.Entry{}, fmt.Errorf("小号秒传失败: %w", err)
	}
	if uploadResult.Pickcode != "" {
		entry := p115.Entry{
			ID:       uploadResult.FileID,
			ParentID: targetID,
			Name:     source.Name,
			IsDir:    false,
			Pickcode: uploadResult.Pickcode,
			Size:     source.Size,
			SHA1:     source.SHA1,
		}
		f.saveSub115PlaybackCacheForReceivePath(subUserID, receivePath, pickcode, source, entry)
		return entry, nil
	}
	for attempt := 1; attempt <= 5; attempt++ {
		if existing, ok := findSub115Entry(ctx, subClient, targetID, source); ok {
			f.saveSub115PlaybackCacheForReceivePath(subUserID, receivePath, pickcode, source, existing)
			return existing, nil
		}
		time.Sleep(time.Duration(attempt) * 300 * time.Millisecond)
	}
	return p115.Entry{}, errors.New("小号秒传成功但未找到可播放文件")
}

func (f *Flowpan) resolveSub115PlaybackEntry(ctx context.Context, cfg core.Config, pickcode string) (p115.Entry, error) {
	if !p115.IsLikelyPickcode(pickcode) {
		return p115.Entry{}, fmt.Errorf("Bad pickcode: %s", pickcode)
	}
	if strings.TrimSpace(cfg.Sub115CookieString) == "" {
		return p115.Entry{}, errors.New("小号未登录，请先在账号入口完成小号登录")
	}
	subClient, err := f.sub115ClientFastWithConfig(cfg)
	if err != nil {
		return p115.Entry{}, err
	}
	subUserID := p115.UserIDFromCookieString(subClient.SaveCookieString())
	if subUserID == 0 {
		return p115.Entry{}, errors.New("小号 Cookie 缺少 UID")
	}
	if cached, ok, err := core.GetSub115PlaybackCache(f.paths, subUserID, cfg.Sub115ReceivePath, pickcode); err == nil && ok {
		entry, cacheErr := f.cachedSub115Entry(ctx, subClient, cached, p115.Entry{})
		if cacheErr == nil {
			f.log("[115-sub] cache hit source_pickcode=%s sub_pickcode=%s", pickcode, entry.Pickcode)
			return entry, nil
		}
		f.log("[115-sub] cache invalid source_pickcode=%s sub_pickcode=%s err=%v", pickcode, cached.SubPickcode, cacheErr)
		_ = core.DeleteSub115PlaybackCache(f.paths, subUserID, cfg.Sub115ReceivePath, pickcode)
	} else if err != nil {
		f.log("[115-sub] cache read failed source_pickcode=%s err=%v", pickcode, err)
	}
	uploadInfoClient, _ := f.sub115ClientFastWithConfig(cfg)
	uploadInfoPrefetch := startSub115UploadInfoPrefetch(ctx, uploadInfoClient)
	source, err := f.sub115SourceInfo(ctx, pickcode)
	if err != nil {
		return p115.Entry{}, fmt.Errorf("大号文件信息失败: %w", err)
	}
	if source.IsDir {
		return p115.Entry{}, errors.New("小号模式不支持目录播放")
	}
	if source.Name == "" {
		return p115.Entry{}, errors.New("大号文件名为空")
	}
	if source.ID <= 0 {
		return p115.Entry{}, errors.New("大号文件 ID 为空")
	}
	targetID, err := f.sub115ReceiveCID(ctx, cfg, subClient)
	if err != nil {
		return p115.Entry{}, fmt.Errorf("小号接收目录准备失败: %w", err)
	}
	if strings.TrimSpace(source.SHA1) == "" {
		return p115.Entry{}, errors.New("大号文件缺少 SHA1，无法走小号秒传")
	}
	if err := waitSub115UploadInfoPrefetch(ctx, uploadInfoPrefetch); err != nil {
		f.log("[115-sub] upload info prefetch failed source_pickcode=%s err=%v", pickcode, err)
	}
	sourceURLPrefetch := f.startSub115SourceURLPrefetch(ctx, cfg, pickcode)
	f.log("[115-sub] rapid start source_pickcode=%s file_id=%d size=%d sha1=%s name=%s", pickcode, source.ID, source.Size, source.SHA1, trimLogName(source.Name))
	uploadResult, err := f.sub115RapidUpload(ctx, subClient, pickcode, p115.RapidUploadOptions{
		Name:          source.Name,
		Size:          source.Size,
		SHA1:          source.SHA1,
		TargetCID:     targetID,
		ReadRangeSHA1: f.sub115RangeSHA1Reader(cfg, pickcode, sourceURLPrefetch),
	})
	if err != nil {
		if cfg.Sub115ReceiveCID == targetID {
			f.clearSub115ReceiveCID()
			retryCfg := cfg
			retryCfg.Sub115ReceiveCID = 0
			if retryTargetID, retryErr := f.sub115ReceiveCID(ctx, retryCfg, subClient); retryErr == nil && retryTargetID != targetID {
				targetID = retryTargetID
				uploadResult, err = f.sub115RapidUpload(ctx, subClient, pickcode, p115.RapidUploadOptions{
					Name:          source.Name,
					Size:          source.Size,
					SHA1:          source.SHA1,
					TargetCID:     targetID,
					ReadRangeSHA1: f.sub115RangeSHA1Reader(cfg, pickcode, sourceURLPrefetch),
				})
			}
		}
	}
	if err != nil {
		return p115.Entry{}, fmt.Errorf("小号秒传失败: %w", err)
	}
	f.log("[115-sub] rapid ok source_pickcode=%s status=%d file_id=%d pickcode=%s", pickcode, uploadResult.Status, uploadResult.FileID, uploadResult.Pickcode)
	if uploadResult.Pickcode != "" {
		entry := p115.Entry{
			ID:       uploadResult.FileID,
			ParentID: targetID,
			Name:     source.Name,
			IsDir:    false,
			Pickcode: uploadResult.Pickcode,
			Size:     source.Size,
			SHA1:     source.SHA1,
		}
		f.saveSub115PlaybackCache(cfg, subUserID, pickcode, source, entry)
		return entry, nil
	}
	for attempt := 1; attempt <= 5; attempt++ {
		if existing, ok := findSub115Entry(ctx, subClient, targetID, source); ok {
			f.log("[115-sub] rapid found source_pickcode=%s sub_pickcode=%s attempt=%d", pickcode, existing.Pickcode, attempt)
			f.saveSub115PlaybackCache(cfg, subUserID, pickcode, source, existing)
			return existing, nil
		}
		time.Sleep(time.Duration(attempt) * 300 * time.Millisecond)
	}
	return p115.Entry{}, errors.New("小号秒传成功但未找到可播放文件")
}

func (f *Flowpan) sub115SourceInfo(ctx context.Context, pickcode string) (p115.Entry, error) {
	if entry, ok := cachedSub115SourceInfo(pickcode); ok {
		return entry, nil
	}
	if entry, source, ok := f.sub115IndexedSourceInfo(pickcode); ok {
		saveSub115SourceInfo(pickcode, entry)
		f.log("[115-sub] source info index hit source=%s source_pickcode=%s file_id=%d", source, pickcode, entry.ID)
		return entry, nil
	}
	client := f.client.WithPlaybackFastPath()
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		entry, err := client.WebInfoByPickcode(ctx, pickcode)
		if err == nil {
			saveSub115SourceInfo(pickcode, entry)
			if attempt > 1 {
				f.log("[115-sub] source info retry ok source_pickcode=%s attempt=%d", pickcode, attempt)
			}
			return entry, nil
		}
		lastErr = err
		if !isSub115TransientError(err) || ctx.Err() != nil {
			break
		}
		f.log("[115-sub] source info retry source_pickcode=%s attempt=%d err=%v", pickcode, attempt, err)
		time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
	}
	return p115.Entry{}, lastErr
}

func (f *Flowpan) sub115IndexedSourceInfo(pickcode string) (p115.Entry, string, bool) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if pickcode == "" {
		return p115.Entry{}, "", false
	}
	if indexed, ok, err := core.FindCloudIndexEntryByPickcode(f.paths, pickcode); err == nil && ok {
		entry := p115.Entry{
			ID:       indexed.ID,
			ParentID: indexed.ParentID,
			Name:     indexed.Name,
			Pickcode: pickcode,
			Size:     indexed.Size,
			SHA1:     strings.ToUpper(strings.TrimSpace(indexed.SHA1)),
		}
		if validSub115IndexedEntry(entry) {
			return entry, "cloud", true
		}
	}
	fileID := p115.FileIDFromPickcode(pickcode)
	if fileID <= 0 {
		return p115.Entry{}, "", false
	}
	indexed, ok, err := getOrganizeLogByFileID(f.paths, fileID)
	if err != nil || !ok {
		return p115.Entry{}, "", false
	}
	name := strings.TrimSpace(indexed.Name)
	if indexed.Status == "moved" && strings.TrimSpace(indexed.NewName) != "" {
		name = strings.TrimSpace(indexed.NewName)
	}
	entry := p115.Entry{
		ID:       fileID,
		ParentID: indexed.ParentID,
		Name:     name,
		Pickcode: pickcode,
		Size:     indexed.Size,
		SHA1:     strings.ToUpper(strings.TrimSpace(indexed.SHA1)),
	}
	if !validSub115IndexedEntry(entry) {
		return p115.Entry{}, "", false
	}
	return entry, "organize", true
}

func validSub115IndexedEntry(entry p115.Entry) bool {
	return entry.ID > 0 && strings.TrimSpace(entry.Name) != "" && entry.Size > 0 && len(strings.TrimSpace(entry.SHA1)) == 40
}

func cachedSub115SourceInfo(pickcode string) (p115.Entry, bool) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if pickcode == "" {
		return p115.Entry{}, false
	}
	sub115SourceInfoCache.Lock()
	defer sub115SourceInfoCache.Unlock()
	cached, ok := sub115SourceInfoCache.items[pickcode]
	if !ok {
		return p115.Entry{}, false
	}
	if time.Now().After(cached.expiresAt) {
		delete(sub115SourceInfoCache.items, pickcode)
		return p115.Entry{}, false
	}
	return cached.entry, true
}

func saveSub115SourceInfo(pickcode string, entry p115.Entry) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if pickcode == "" || entry.ID <= 0 || strings.TrimSpace(entry.Name) == "" {
		return
	}
	sub115SourceInfoCache.Lock()
	sub115SourceInfoCache.items[pickcode] = sub115SourceInfoCacheEntry{
		entry:     entry,
		expiresAt: time.Now().Add(sub115SourceInfoTTL),
	}
	sub115SourceInfoCache.Unlock()
}

func (f *Flowpan) sub115RapidUpload(ctx context.Context, client *p115.Client, sourcePickcode string, opts p115.RapidUploadOptions) (p115.UploadInitResult, error) {
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		result, err := client.RapidUpload(ctx, opts)
		if err == nil {
			if attempt > 1 {
				f.log("[115-sub] rapid retry ok source_pickcode=%s attempt=%d", sourcePickcode, attempt)
			}
			return result, nil
		}
		lastErr = err
		if !isSub115TransientError(err) || ctx.Err() != nil {
			break
		}
		f.log("[115-sub] rapid retry source_pickcode=%s attempt=%d err=%v", sourcePickcode, attempt, err)
		time.Sleep(time.Duration(attempt) * 700 * time.Millisecond)
	}
	return p115.UploadInitResult{}, lastErr
}

func isSub115TransientError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "timeout") ||
		strings.Contains(text, "deadline exceeded") ||
		strings.Contains(text, "connection reset") ||
		strings.Contains(text, "temporarily unavailable") ||
		strings.Contains(text, "lz4 响应")
}

func (f *Flowpan) cachedSub115Entry(ctx context.Context, client *p115.Client, cached core.Sub115PlaybackCacheEntry, source p115.Entry) (p115.Entry, error) {
	if cached.SubPickcode == "" {
		return p115.Entry{}, errors.New("缓存缺少小号 pickcode")
	}
	if source.ID == 0 && source.Name == "" && source.Size == 0 && source.SHA1 == "" {
		return p115.Entry{
			ID:       cached.SubFileID,
			Name:     cached.SourceName,
			Pickcode: cached.SubPickcode,
			Size:     cached.SourceSize,
			SHA1:     cached.SourceSHA1,
		}, nil
	}
	if cached.SourceSHA1 != "" && source.SHA1 != "" && !strings.EqualFold(cached.SourceSHA1, source.SHA1) {
		return p115.Entry{}, errors.New("源文件 SHA1 已变化")
	}
	if cached.SourceSize > 0 && source.Size > 0 && cached.SourceSize != source.Size {
		return p115.Entry{}, errors.New("源文件大小已变化")
	}
	if cached.SourceName != "" && source.Name != "" && cached.SourceName != source.Name {
		return p115.Entry{}, errors.New("源文件名已变化")
	}
	if client == nil {
		return p115.Entry{}, errors.New("小号客户端为空")
	}
	entry, err := client.WebInfoByPickcode(ctx, cached.SubPickcode)
	if err != nil {
		return p115.Entry{}, err
	}
	if entry.Pickcode == "" {
		entry.Pickcode = cached.SubPickcode
	}
	if entry.Name == "" {
		entry.Name = source.Name
	}
	if entry.Size > 0 && source.Size > 0 && entry.Size != source.Size {
		return p115.Entry{}, errors.New("小号文件大小不匹配")
	}
	if entry.SHA1 != "" && source.SHA1 != "" && !strings.EqualFold(entry.SHA1, source.SHA1) {
		return p115.Entry{}, errors.New("小号文件 SHA1 不匹配")
	}
	return entry, nil
}

func (f *Flowpan) saveSub115PlaybackCache(cfg core.Config, subUserID int64, sourcePickcode string, source p115.Entry, sub p115.Entry) {
	f.saveSub115PlaybackCacheForReceivePath(subUserID, cfg.Sub115ReceivePath, sourcePickcode, source, sub)
}

func (f *Flowpan) saveSub115PlaybackCacheForReceivePath(subUserID int64, receivePath string, sourcePickcode string, source p115.Entry, sub p115.Entry) {
	if sub.Pickcode == "" {
		return
	}
	err := core.SaveSub115PlaybackCache(f.paths, core.Sub115PlaybackCacheEntry{
		SubUserID:      subUserID,
		ReceivePath:    receivePath,
		SourcePickcode: sourcePickcode,
		SourceSHA1:     source.SHA1,
		SourceSize:     source.Size,
		SourceName:     source.Name,
		SubPickcode:    sub.Pickcode,
		SubFileID:      sub.ID,
	})
	if err != nil {
		f.log("[115-sub] cache save failed source_pickcode=%s sub_pickcode=%s err=%v", sourcePickcode, sub.Pickcode, err)
	}
}

func startSub115UploadInfoPrefetch(ctx context.Context, client *p115.Client) *sub115UploadInfoPrefetch {
	if client == nil {
		return nil
	}
	prefetch := &sub115UploadInfoPrefetch{done: make(chan struct{})}
	go func() {
		_, prefetch.err = client.UploadInfo(ctx)
		close(prefetch.done)
	}()
	return prefetch
}

func waitSub115UploadInfoPrefetch(ctx context.Context, prefetch *sub115UploadInfoPrefetch) error {
	if prefetch == nil {
		return nil
	}
	select {
	case <-prefetch.done:
		return prefetch.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *Flowpan) prewarmSub115PoolUploadInfo(ctx context.Context) {
	cfg := f.Config()
	accounts := f.sub115PoolAccounts()
	var wg sync.WaitGroup
	for _, account := range accounts {
		if !account.Enabled || strings.TrimSpace(account.CookieString) == "" {
			continue
		}
		wg.Add(1)
		go func(poolAccount Sub115PoolAccount) {
			defer wg.Done()
			client, err := f.sub115ClientForAccountFastWithConfig(cfg, poolAccount)
			if err != nil {
				f.log("[115-sub] upload info warm failed account=%s err=%v", poolAccount.ID, err)
				return
			}
			if _, err := client.UploadInfo(ctx); err != nil {
				f.log("[115-sub] upload info warm failed account=%s err=%v", poolAccount.ID, err)
				return
			}
			f.log("[115-sub] upload info warm ready account=%s", poolAccount.ID)
		}(account)
	}
	wg.Wait()
}

func (f *Flowpan) startSub115SourceURLPrefetch(ctx context.Context, cfg core.Config, pickcode string) *sub115SourceURLPrefetch {
	prefetch := &sub115SourceURLPrefetch{done: make(chan struct{}), started: time.Now()}
	go func() {
		prefetch.rawURL, prefetch.err = f.redirectURLFast(ctx, cfg, pickcode, sub115TransferUserAgent)
		close(prefetch.done)
	}()
	return prefetch
}

func waitSub115SourceURLPrefetch(ctx context.Context, prefetch *sub115SourceURLPrefetch) (string, error) {
	if prefetch == nil {
		return "", errors.New("大号校验地址未预取")
	}
	select {
	case <-prefetch.done:
		return prefetch.rawURL, prefetch.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (f *Flowpan) sub115RangeSHA1Reader(cfg core.Config, pickcode string, sourceURLPrefetch *sub115SourceURLPrefetch) func(context.Context, string) (string, error) {
	return func(ctx context.Context, signCheck string) (string, error) {
		signCheck = strings.TrimSpace(signCheck)
		if signCheck == "" {
			return "", errors.New("sign_check 为空")
		}
		cacheKey := sub115RangeSHA1CacheKey(pickcode, signCheck)
		if cached, ok := cachedSub115RangeSHA1(cacheKey); ok {
			return cached, nil
		}
		return sub115RangeGroup.do(ctx, cacheKey, func() (string, error) {
			if cached, ok := cachedSub115RangeSHA1(cacheKey); ok {
				return cached, nil
			}
			rangeSpec := strings.TrimPrefix(signCheck, "bytes=")
			if size, ok := sub115RangeSize(rangeSpec); ok && size > sub115MaxRangeRead {
				return "", fmt.Errorf("sign_check 范围过大: %d", size)
			}
			rawURL, err := waitSub115SourceURLPrefetch(ctx, sourceURLPrefetch)
			if err == nil {
				f.log("[115-sub] rapid source url prefetched source_pickcode=%s elapsed=%s", pickcode, time.Since(sourceURLPrefetch.started).Round(time.Millisecond))
			} else if ctx.Err() == nil {
				f.log("[115-sub] rapid source url prefetch failed source_pickcode=%s err=%v", pickcode, err)
				rawURL, err = f.redirectURLFast(ctx, cfg, pickcode, sub115TransferUserAgent)
			}
			if err != nil {
				return "", err
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
			if err != nil {
				return "", err
			}
			req.Header.Set("User-Agent", sub115TransferUserAgent)
			req.Header.Set("Range", "bytes="+rangeSpec)
			resp, err := sub115RangeHTTPClient.Do(req)
			if err != nil {
				return "", err
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
				return "", fmt.Errorf("Range 请求失败 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
			}
			data, err := io.ReadAll(resp.Body)
			if err != nil {
				return "", err
			}
			sum := sha1.Sum(data)
			f.log("[115-sub] rapid range source_pickcode=%s range=%s bytes=%d", pickcode, signCheck, len(data))
			value := hex.EncodeToString(sum[:])
			saveSub115RangeSHA1(cacheKey, value)
			return value, nil
		})
	}
}

func sub115RangeSize(rangeSpec string) (int64, bool) {
	left, right, ok := strings.Cut(strings.TrimSpace(rangeSpec), "-")
	if !ok || left == "" || right == "" {
		return 0, false
	}
	start, err := strconv.ParseInt(left, 10, 64)
	if err != nil {
		return 0, false
	}
	end, err := strconv.ParseInt(right, 10, 64)
	if err != nil || end < start {
		return 0, false
	}
	return end - start + 1, true
}

func isSub115MissingFileError(err error) bool {
	if err == nil {
		return false
	}
	if p115.IsFileNotFoundError(err) {
		return true
	}
	text := err.Error()
	return strings.Contains(text, "50003") || strings.Contains(text, "50015") || strings.Contains(text, "文件不存在") || strings.Contains(text, "文件已删除")
}

func (f *Flowpan) sub115ReceiveCID(ctx context.Context, cfg core.Config, client *p115.Client) (int64, error) {
	receivePath := p115.CleanPath(cfg.Sub115ReceivePath)
	if receivePath == "" || receivePath == "/" {
		receivePath = "/FlowpanSub115"
	}
	if cfg.Sub115ReceiveCID > 0 {
		return cfg.Sub115ReceiveCID, nil
	}
	cid, err := client.EnsureWebDir(ctx, receivePath)
	if err != nil {
		return 0, err
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Sub115ReceivePath = receivePath
		cfg.Sub115ReceiveCID = cid
	}); err != nil {
		f.log("[115-sub] receive cid cache save failed path=%s cid=%d err=%v", receivePath, cid, err)
	}
	return cid, nil
}

func (f *Flowpan) sub115PoolReceiveCID(ctx context.Context, client *p115.Client, account Sub115PoolAccount) (int64, error) {
	receivePath := p115.CleanPath(account.ReceivePath)
	if receivePath == "" || receivePath == "/" {
		receivePath = "/FlowpanSub115"
	}
	if account.ReceiveCID > 0 {
		return account.ReceiveCID, nil
	}
	cid, err := client.EnsureWebDir(ctx, receivePath)
	if err != nil {
		return 0, err
	}
	account.ReceivePath = receivePath
	account.ReceiveCID = cid
	if err := f.upsertSub115PoolAccount(account); err != nil {
		f.log("[115-sub] pool receive cid cache save failed account=%s path=%s cid=%d err=%v", account.ID, receivePath, cid, err)
	}
	return cid, nil
}

func (f *Flowpan) clearSub115ReceiveCID() {
	cfg := f.Config()
	if cfg.Sub115ReceiveCID == 0 {
		return
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Sub115ReceiveCID = 0
	}); err != nil {
		f.log("[115-sub] receive cid cache clear failed path=%s err=%v", cfg.Sub115ReceivePath, err)
	}
}

func (f *Flowpan) sub115Client() (*p115.Client, error) {
	return f.sub115ClientWithConfig(f.Config())
}

func (f *Flowpan) sub115ClientWithConfig(cfg core.Config) (*p115.Client, error) {
	client, err := p115.NewClient()
	if err != nil {
		return nil, err
	}
	client.SetStatsLabel("115小号")
	client.SetAPIWaitTime(cfg.APIWaitTime)
	client.SetLogger(f.logf)
	if strings.TrimSpace(cfg.Sub115CookieString) == "" {
		return nil, errors.New("小号未登录，请先在账号入口完成小号登录")
	}
	if err := client.LoadCookieString(cfg.Sub115CookieString); err != nil {
		return nil, err
	}
	if err := requireSub115Login(client); err != nil {
		return nil, err
	}
	return client, nil
}

func (f *Flowpan) sub115ClientForAccount(account Sub115PoolAccount) (*p115.Client, error) {
	return f.sub115ClientForAccountWithConfig(f.Config(), account)
}

func (f *Flowpan) sub115ClientForAccountWithConfig(cfg core.Config, account Sub115PoolAccount) (*p115.Client, error) {
	client, err := p115.NewClient()
	if err != nil {
		return nil, err
	}
	label := strings.TrimSpace(account.Name)
	if label == "" {
		label = strings.TrimSpace(account.ID)
	}
	client.SetStatsLabel("115小号:" + label)
	client.SetAPIWaitTime(cfg.APIWaitTime)
	client.SetLogger(f.logf)
	if strings.TrimSpace(account.CookieString) == "" {
		return nil, errors.New("小号未登录，请先在号池规则中完成登录")
	}
	if err := client.LoadCookieString(account.CookieString); err != nil {
		return nil, err
	}
	if err := requireSub115Login(client); err != nil {
		return nil, err
	}
	return client, nil
}

func (f *Flowpan) sub115ClientForAccountFastWithConfig(cfg core.Config, account Sub115PoolAccount) (*p115.Client, error) {
	client, err := f.sub115ClientForAccountWithConfig(cfg, account)
	if err != nil {
		return nil, err
	}
	return client.WithPlaybackFastPath(), nil
}

func (f *Flowpan) sub115ClientFastWithConfig(cfg core.Config) (*p115.Client, error) {
	client, err := f.sub115ClientWithConfig(cfg)
	if err != nil {
		return nil, err
	}
	return client.WithPlaybackFastPath(), nil
}

func requireSub115Login(client *p115.Client) error {
	if p115.UserIDFromCookieString(client.SaveCookieString()) == 0 {
		return errors.New("小号未登录，请先在账号入口完成小号登录")
	}
	return nil
}

func findSub115Entry(ctx context.Context, client *p115.Client, targetID int64, source p115.Entry) (p115.Entry, bool) {
	items, err := client.WebListAll(ctx, targetID)
	if err != nil {
		return p115.Entry{}, false
	}
	var nameMatch p115.Entry
	for _, item := range items {
		if item.IsDir || item.Name != source.Name || item.Pickcode == "" {
			continue
		}
		if source.SHA1 != "" && item.SHA1 != "" && !strings.EqualFold(source.SHA1, item.SHA1) {
			continue
		}
		if source.Size > 0 && item.Size > 0 && source.Size != item.Size {
			continue
		}
		return item, true
	}
	for _, item := range items {
		if item.IsDir || item.Name != source.Name || item.Pickcode == "" {
			continue
		}
		if nameMatch.Pickcode == "" {
			nameMatch = item
		}
	}
	if nameMatch.Pickcode != "" {
		return nameMatch, true
	}
	return p115.Entry{}, false
}

func trimLogName(name string) string {
	name = strings.TrimSpace(path.Base(name))
	if len([]rune(name)) <= 80 {
		return name
	}
	runes := []rune(name)
	return string(runes[:80]) + "..."
}

func playbackLogUA(ua string) string {
	ua = strings.Join(strings.Fields(ua), " ")
	runes := []rune(ua)
	if len(runes) > 160 {
		return string(runes[:160]) + "..."
	}
	return ua
}
