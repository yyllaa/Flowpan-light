package service

import (
	"context"
	"errors"
	"strings"

	"flowpan/app/p115"
)

type MP115WebListOptions = p115.WebListOptions
type MP115WebSearchOptions = p115.WebSearchOptions
type MP115WebStoragePage = p115.WebStoragePage
type MP115WebShareSendOptions = p115.WebShareSendOptions
type MP115WebShareUpdateOptions = p115.WebShareUpdateOptions

type MP115StoragePageResult struct {
	Items  []MP115ItemResult `json:"items"`
	Total  int               `json:"total"`
	Offset int               `json:"offset"`
	Limit  int               `json:"limit"`
}

func (f *Flowpan) MP115ListPage(ctx context.Context, opts MP115WebListOptions) (MP115WebStoragePage, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115WebStoragePage{}, err
	}
	return f.client.CookieStorage().ListPage(ctx, opts)
}

func (f *Flowpan) MP115Search(ctx context.Context, opts MP115WebSearchOptions) (MP115WebStoragePage, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115WebStoragePage{}, err
	}
	return f.client.CookieStorage().Search(ctx, opts)
}

func (f *Flowpan) MP115ListPageItems(ctx context.Context, opts MP115WebListOptions, storage string) (MP115StoragePageResult, error) {
	page, err := f.MP115ListPage(ctx, opts)
	if err != nil {
		return MP115StoragePageResult{}, err
	}
	return mp115StoragePageResult(page, storage), nil
}

func (f *Flowpan) MP115SearchItems(ctx context.Context, opts MP115WebSearchOptions, storage string) (MP115StoragePageResult, error) {
	page, err := f.MP115Search(ctx, opts)
	if err != nil {
		return MP115StoragePageResult{}, err
	}
	return mp115StoragePageResult(page, storage), nil
}

func (f *Flowpan) MP115Move(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.CookieStorage().Move(ctx, ids, parentID)
}

func (f *Flowpan) MP115Copy(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.CookieStorage().Copy(ctx, ids, parentID)
}

func (f *Flowpan) MP115Paste(ctx context.Context, action string, ids []int64, parentID int64) (map[string]any, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "copy":
		return f.MP115Copy(ctx, ids, parentID)
	case "move", "cut":
		return f.MP115Move(ctx, ids, parentID)
	default:
		return nil, errors.New("paste action must be copy or move")
	}
}

func (f *Flowpan) MP115MoveCheckConflict(ctx context.Context, ids []int64, parentID int64) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.CookieStorage().MoveCheckConflict(ctx, ids, parentID)
}

func (f *Flowpan) MP115Rename(ctx context.Context, id int64, name string) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.CookieStorage().Rename(ctx, id, name)
}

func (f *Flowpan) MP115Delete(ctx context.Context, ids []int64) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.CookieStorage().Delete(ctx, ids)
}

func (f *Flowpan) MP115StarSet(ctx context.Context, ids []int64, starred bool) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.CookieStorage().StarSet(ctx, ids, starred)
}

func (f *Flowpan) MP115DownloadURL(ctx context.Context, pickcode string, userAgent string) (MP115OpenDownloadURLResult, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return MP115OpenDownloadURLResult{}, err
	}
	pickcode = strings.TrimSpace(pickcode)
	if pickcode == "" {
		return MP115OpenDownloadURLResult{}, errors.New("pickcode 不能为空")
	}
	rawURL, err := f.client.CookieDownloadURL(ctx, pickcode, userAgent)
	if err != nil {
		return MP115OpenDownloadURLResult{}, err
	}
	return MP115OpenDownloadURLResult{URL: rawURL, Pickcode: pickcode}, nil
}

func (f *Flowpan) MP115ShareSend(ctx context.Context, opts MP115WebShareSendOptions) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebShareSend(ctx, opts)
}

func (f *Flowpan) MP115ShareInfo(ctx context.Context, shareCode string) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebShareInfo(ctx, shareCode)
}

func (f *Flowpan) MP115ShareUpdate(ctx context.Context, opts MP115WebShareUpdateOptions) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebShareUpdate(ctx, opts)
}

func (f *Flowpan) MP115VideoInfo(ctx context.Context, payload any) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebVideoInfo(ctx, payload)
}

func (f *Flowpan) MP115VideoSubtitle(ctx context.Context, payload any) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebVideoSubtitle(ctx, payload)
}

func (f *Flowpan) MP115VideoHistory(ctx context.Context, payload any) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebVideoHistory(ctx, payload)
}

func (f *Flowpan) MP115VideoSaveHistory(ctx context.Context, payload any) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebVideoSaveHistory(ctx, payload)
}

func (f *Flowpan) MP115MusicInfo(ctx context.Context, payload any) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebMusicInfo(ctx, payload)
}

func (f *Flowpan) MP115MusicList(ctx context.Context, payload map[string]any) (map[string]any, error) {
	if err := f.requireMain115CookieClient(); err != nil {
		return nil, err
	}
	return f.client.WebMusicList(ctx, payload)
}

func mp115StoragePageResult(page MP115WebStoragePage, storage string) MP115StoragePageResult {
	items := make([]MP115ItemResult, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, mp115ItemResultFromEntry(item, storage))
	}
	return MP115StoragePageResult{
		Items:  items,
		Total:  page.Total,
		Offset: page.Offset,
		Limit:  page.Limit,
	}
}
