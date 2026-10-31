package p115

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// CookieStorage is the Cookie/web API storage surface. It stays separate from
// OpenAPI methods so one operation cannot accidentally mix authentication
// modes.
type CookieStorage struct {
	Client *Client
}

func (c *Client) CookieStorage() CookieStorage {
	return CookieStorage{Client: c}
}

func (s CookieStorage) List(ctx context.Context, cid int64) ([]Entry, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	if cid < 0 {
		return nil, errors.New("目录 ID 不能为负数")
	}
	return s.Client.WebListAll(ctx, cid)
}

func (s CookieStorage) ListPage(ctx context.Context, opts WebListOptions) (WebStoragePage, error) {
	if s.Client == nil {
		return WebStoragePage{}, errors.New("Cookie client is nil")
	}
	return s.Client.WebListPageWithOptions(ctx, opts)
}

func (s CookieStorage) Search(ctx context.Context, opts WebSearchOptions) (WebStoragePage, error) {
	if s.Client == nil {
		return WebStoragePage{}, errors.New("Cookie client is nil")
	}
	return s.Client.WebSearch(ctx, opts)
}

func (s CookieStorage) Info(ctx context.Context, id int64) (Entry, error) {
	if s.Client == nil {
		return Entry{}, errors.New("Cookie client is nil")
	}
	if id <= 0 {
		return Entry{ID: 0, Name: "/", Path: "/", IsDir: true}, nil
	}
	return s.Client.WebInfoByID(ctx, id)
}

func (s CookieStorage) Find(ctx context.Context, parentID int64, name string) (Entry, error) {
	if s.Client == nil {
		return Entry{}, errors.New("Cookie client is nil")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Entry{}, errors.New("文件名不能为空")
	}
	return s.Client.FindByName(ctx, parentID, name, false, "")
}

func (s CookieStorage) EnsureDir(ctx context.Context, targetPath string) (int64, error) {
	if s.Client == nil {
		return 0, errors.New("Cookie client is nil")
	}
	return s.Client.EnsureWebDir(ctx, targetPath)
}

func (s CookieStorage) Move(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	return s.Client.WebMove(ctx, ids, parentID)
}

func (s CookieStorage) Copy(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	return s.Client.WebCopy(ctx, ids, parentID)
}

func (s CookieStorage) MoveCheckConflict(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	return s.Client.FSMoveCheckConflict(ctx, ids, parentID)
}

func (s CookieStorage) Rename(ctx context.Context, id int64, name string) (map[string]any, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	return s.Client.WebRename(ctx, id, name)
}

func (s CookieStorage) Delete(ctx context.Context, ids []int64) (map[string]any, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	return s.Client.WebDelete(ctx, ids)
}

func (s CookieStorage) StarSet(ctx context.Context, ids []int64, starred bool) (map[string]any, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	return s.Client.WebStarSet(ctx, ids, starred)
}

func (s CookieStorage) RepeatSHA1(ctx context.Context, id int64) (map[string]any, error) {
	if s.Client == nil {
		return nil, errors.New("Cookie client is nil")
	}
	return s.Client.FSRepeatSha1(ctx, id)
}

func (s CookieStorage) Usage(ctx context.Context) (SpaceUsage, map[string]any, error) {
	if s.Client == nil {
		return SpaceUsage{}, nil, errors.New("Cookie client is nil")
	}
	resp, err := s.Client.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/files/index_info", url.Values{
		"count_space_nums": {"0"},
	}, nil, nil)
	if err != nil {
		return SpaceUsage{}, nil, err
	}
	if err := checkResponse(resp); err != nil {
		return SpaceUsage{}, resp, err
	}
	used, total := spaceUsageBytes(resp)
	return SpaceUsage{Used: used, Total: total}, resp, nil
}
