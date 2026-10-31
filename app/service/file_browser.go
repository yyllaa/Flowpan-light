package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"flowpan/app/core"
	"flowpan/app/p115"
)

// FileBrowserScope is local-only: no usage, identity or directory request.
// Cookie UID survives re-login; Open authorization has a persisted local namespace.
func (f *Flowpan) FileBrowserScope() string {
	cfg := f.Config()
	identity := cfg.CookieString
	if uid := p115.UserIDFromCookieString(identity); uid > 0 {
		identity = strconv.FormatInt(uid, 10)
	} else {
		identity += "|" + cfg.OpenRefreshToken + "|" + cfg.OpenAccessToken
	}
	if openAPIEnabled(cfg) {
		identity = fileBrowserOpenScope(cfg)
	}
	sum := sha256.Sum256([]byte(identity))
	driver := "cookie:"
	if openAPIEnabled(cfg) {
		driver = "open:"
	}
	return driver + hex.EncodeToString(sum[:])
}

// Automatic token rotation keeps the namespace; explicit authorization replaces it.
func fileBrowserOpenScope(cfg core.Config) string {
	if cfg.FileBrowserOpenScope != "" {
		return cfg.FileBrowserOpenScope
	}
	credential := cfg.OpenRefreshToken
	if credential == "" {
		credential = cfg.OpenAccessToken
	}
	sum := sha256.Sum256([]byte(strconv.FormatInt(cfg.OpenAppID, 10) + "|" + credential))
	return hex.EncodeToString(sum[:])
}

func (f *Flowpan) FileBrowserRevision() uint64 { return f.fileBrowserRevision.Load() }

func (f *Flowpan) FileBrowserList(ctx context.Context, cid int64, offset, limit int, order string, asc bool, keyword string) (MP115StoragePageResult, error) {
	if openAPIEnabled(f.Config()) {
		if keyword != "" {
			return f.MP115OpenSearchItems(ctx, MP115OpenSearchOptions{CID: cid, Offset: offset, Limit: limit, Keyword: keyword})
		}
		return f.MP115OpenListPageItems(ctx, MP115OpenListOptions{CID: cid, Offset: offset, Limit: limit, Order: order, Asc: &asc})
	}
	if keyword != "" {
		return f.MP115SearchItems(ctx, p115.WebSearchOptions{CID: cid, Offset: offset, Limit: limit, Keyword: keyword}, "main")
	}
	return f.MP115ListPageItems(ctx, p115.WebListOptions{CID: cid, Offset: offset, Limit: limit, Order: order, Asc: &asc}, "main")
}

// FileBrowserAction never resolves a path or scans a directory before mutation.
func (f *Flowpan) FileBrowserAction(ctx context.Context, action string, ids []int64, parent int64, name string) error {
	useOpen := openAPIEnabled(f.Config())
	var err error
	switch action {
	case "mkdir":
		if useOpen {
			_, err = mp115OpenAction(ctx, f, func(token string) (int64, error) { return f.client.OpenCreateFolder(ctx, token, parent, name) })
		} else {
			if err = f.requireMain115CookieClient(); err == nil {
				_, err = f.client.WebMkdir(ctx, parent, name)
			}
		}
	case "rename":
		if useOpen {
			_, err = f.MP115OpenRename(ctx, ids[0], name)
		} else {
			_, err = f.MP115Rename(ctx, ids[0], name)
		}
	case "copy":
		if useOpen {
			_, err = f.MP115OpenCopy(ctx, ids, parent)
		} else {
			_, err = f.MP115Copy(ctx, ids, parent)
		}
	case "move":
		if useOpen {
			_, err = f.MP115OpenMove(ctx, ids, parent)
		} else {
			_, err = f.MP115Move(ctx, ids, parent)
		}
	case "delete":
		if useOpen {
			_, err = f.MP115OpenDelete(ctx, ids)
		} else {
			_, err = f.MP115Delete(ctx, ids)
		}
	default:
		return errors.New("未知文件操作")
	}
	return err
}

func (f *Flowpan) FileBrowserDownload(ctx context.Context, pickcode, ua string) (MP115OpenDownloadURLResult, error) {
	if openAPIEnabled(f.Config()) {
		return f.MP115OpenDownloadURL(ctx, pickcode, ua)
	}
	return f.MP115DownloadURL(ctx, pickcode, ua)
}

// Upload goes through the existing upload implementation, never through FUSE.
func (f *Flowpan) FileBrowserUpload(ctx context.Context, opts p115.CookieUploadOptions) error {
	if openAPIEnabled(f.Config()) {
		_, err := f.MP115OpenUploadFile(ctx, p115.OpenUploadOptions{LocalPath: opts.LocalPath, Name: opts.Name, TargetCID: opts.TargetCID, Progress: opts.Progress})
		return err
	}
	_, err := f.MP115UploadFile(ctx, opts)
	return err
}

func ValidFileBrowserName(name string) bool {
	return strings.TrimSpace(name) == name && name != "" && name != "." && name != ".." && len(name) <= 255 && !strings.ContainsAny(name, "/\\\x00\r\n")
}
