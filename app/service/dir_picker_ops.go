package service

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"

	"flowpan/app/p115"
)

func (f *Flowpan) CreateDirPickerCloudFolder(ctx context.Context, pickerType string, accountID string, currentPath string, name string) (p115.Entry, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return p115.Entry{}, errors.New("文件夹名称不能为空")
	}
	if strings.ContainsAny(name, `/\`) {
		return p115.Entry{}, errors.New("文件夹名称不能包含路径分隔符")
	}
	switch strings.TrimSpace(pickerType) {
	case "sub115":
		client, account, device, err := f.plugin115ClientWithDevice(recycleAccountSub115)
		if err != nil {
			return p115.Entry{}, err
		}
		return f.createDirPickerCookieFolder(ctx, client, device, account, currentPath, name)
	case "sub115Pool":
		account, ok := f.sub115PoolAccountByID(accountID)
		if !ok {
			return p115.Entry{}, errors.New("小号不存在")
		}
		client, err := f.sub115ClientForAccount(account)
		if err != nil {
			return p115.Entry{}, err
		}
		return f.createDirPickerCookieFolder(ctx, client, p115.NormalizeLoginDevice(account.Device), "pool:"+account.ID, currentPath, name)
	default:
		return f.createMainDirPickerFolder(ctx, currentPath, name)
	}
}

func (f *Flowpan) RenameDirPickerCloudItem(ctx context.Context, pickerType string, accountID string, id int64, name string) error {
	name = strings.TrimSpace(name)
	if id <= 0 {
		return errors.New("文件 ID 不能为空")
	}
	if name == "" {
		return errors.New("新名称不能为空")
	}
	if strings.ContainsAny(name, `/\`) {
		return errors.New("新名称不能包含路径分隔符")
	}
	switch strings.TrimSpace(pickerType) {
	case "sub115":
		client, account, device, err := f.plugin115ClientWithDevice(recycleAccountSub115)
		if err != nil {
			return err
		}
		return f.renameDirPickerCookieItem(ctx, client, device, account, id, name)
	case "sub115Pool":
		account, ok := f.sub115PoolAccountByID(accountID)
		if !ok {
			return errors.New("小号不存在")
		}
		client, err := f.sub115ClientForAccount(account)
		if err != nil {
			return err
		}
		return f.renameDirPickerCookieItem(ctx, client, p115.NormalizeLoginDevice(account.Device), "pool:"+account.ID, id, name)
	default:
		return f.renameMainDirPickerItem(ctx, id, name)
	}
}

func (f *Flowpan) createMainDirPickerFolder(ctx context.Context, currentPath string, name string) (p115.Entry, error) {
	cfg := f.Config()
	useOpen := openAPIEnabled(cfg)
	if !useOpen {
		if err := f.requireMain115CookieClient(); err != nil {
			return p115.Entry{}, err
		}
	}
	unlock := lockWebFilesystem(useOpen)
	defer unlock()
	parent, err := f.resolveTarget(ctx, currentPath, useOpen)
	if err != nil {
		return p115.Entry{}, err
	}
	if !parent.IsDir {
		return p115.Entry{}, errors.New("当前目标不是目录")
	}
	parentPath := parent.Path
	if parentPath == "" {
		parentPath = p115.CleanPath(currentPath)
	}
	if parentPath == "" {
		parentPath = "/"
	}
	targetPath := p115.CleanPath(path.Join(parentPath, name))
	if useOpen {
		id, err := retryOpenAction(
			func(forceRefresh bool) (string, error) {
				return f.ensureOpenToken(ctx, forceRefresh)
			},
			f.clearOpenAccessToken,
			isOpenAccessTokenError,
			func(token string) (int64, error) {
				return f.client.OpenCreateFolder(ctx, token, parent.ID, name)
			},
		)
		if err != nil {
			return p115.Entry{}, err
		}
		return p115.Entry{ID: id, ParentID: parent.ID, Name: name, Path: targetPath, IsDir: true}, nil
	}
	created, err := f.client.WebMkdir(ctx, parent.ID, name)
	if err != nil {
		return p115.Entry{}, err
	}
	if created.Path == "" {
		created.Path = targetPath
	}
	return created, nil
}

func (f *Flowpan) renameMainDirPickerItem(ctx context.Context, id int64, name string) error {
	cfg := f.Config()
	useOpen := openAPIEnabled(cfg)
	if !useOpen {
		if err := f.requireMain115CookieClient(); err != nil {
			return err
		}
	}
	unlock := lockWebFilesystem(useOpen)
	defer unlock()
	if useOpen {
		_, err := retryOpenAction(
			func(forceRefresh bool) (string, error) {
				return f.ensureOpenToken(ctx, forceRefresh)
			},
			f.clearOpenAccessToken,
			isOpenAccessTokenError,
			func(token string) (map[string]any, error) {
				return f.client.OpenRename(ctx, token, id, name)
			},
		)
		return err
	}
	_, err := f.client.WebRename(ctx, id, name)
	return err
}

func (f *Flowpan) createDirPickerCookieFolder(ctx context.Context, client *p115.Client, device string, account string, currentPath string, name string) (p115.Entry, error) {
	if client == nil {
		return p115.Entry{}, errors.New("115 客户端未初始化")
	}
	currentPath = p115.CleanPath(currentPath)
	if currentPath == "" {
		currentPath = "/"
	}
	parentID := int64(0)
	if currentPath != "/" {
		id, err := client.WebDirID(ctx, currentPath)
		if err != nil && is115LoginExpired(err) {
			f.log("[cloud-dir] web getid login expired account=%s path=%s device=%s; fallback app api", account, currentPath, device)
			id, err = client.AppDirID(ctx, device, currentPath)
		}
		if err != nil {
			return p115.Entry{}, err
		}
		parentID = id
	}
	created, err := client.WebMkdir(ctx, parentID, name)
	if err != nil && is115LoginExpired(err) {
		f.log("[cloud-dir] web mkdir login expired account=%s parent=%d device=%s; fallback app api", account, parentID, device)
		created, err = client.AppMkdir(ctx, device, parentID, name)
	}
	if err != nil {
		return p115.Entry{}, err
	}
	if created.Path == "" {
		created.Path = p115.CleanPath(path.Join(currentPath, name))
	}
	if created.ID > 0 && created.ParentID == 0 {
		created.ParentID = parentID
	}
	if created.ID == 0 {
		created.ID, _ = strconv.ParseInt(created.Pickcode, 10, 64)
	}
	return created, nil
}

func (f *Flowpan) renameDirPickerCookieItem(ctx context.Context, client *p115.Client, device string, account string, id int64, name string) error {
	if client == nil {
		return errors.New("115 客户端未初始化")
	}
	_, err := client.WebRename(ctx, id, name)
	if err != nil && is115LoginExpired(err) {
		f.log("[cloud-dir] web rename login expired account=%s id=%d device=%s; fallback app api", account, id, device)
		_, err = client.AppRename(ctx, device, id, name)
	}
	return err
}
