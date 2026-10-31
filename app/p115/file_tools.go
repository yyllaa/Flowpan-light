package p115

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// FSSearch searches files or folders.
func (c *Client) FSSearch(ctx context.Context, payload any) (map[string]any, error) {
	return c.fsSearchWithBaseURL(ctx, payload, openAPIBaseURL)
}

func (c *Client) fsSearchWithBaseURL(ctx context.Context, payload any, baseURL string) (map[string]any, error) {
	form := normalize115SearchPayload(payload)
	if _, ok := form["aid"]; !ok {
		form["aid"] = 1
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/open/ufile/search", queryValues(form), nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// FSMoveCheckConflict checks whether moving files would conflict.
func (c *Client) FSMoveCheckConflict(ctx context.Context, payload any, pid int64) (map[string]any, error) {
	return c.fsMoveCheckConflictWithBaseURL(ctx, payload, pid, webAPIBaseURL)
}

func (c *Client) fsMoveCheckConflictWithBaseURL(ctx context.Context, payload any, pid int64, baseURL string) (map[string]any, error) {
	form := normalize115MovePayload(payload, "move_fids")
	form.Set("pid", strconv.FormatInt(max(pid, 0), 10))
	resp, err := c.requestJSON(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/files/move_check_conflict", nil, form, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// FSRepeatSha1 returns files that share the same SHA1.
func (c *Client) FSRepeatSha1(ctx context.Context, payload any) (map[string]any, error) {
	return c.fsRepeatSha1WithBaseURL(ctx, payload, webAPIBaseURL)
}

func (c *Client) fsRepeatSha1WithBaseURL(ctx context.Context, payload any, baseURL string) (map[string]any, error) {
	form := normalize115IDPayload(payload, "file_id")
	resp, err := c.requestJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/files/get_repeat_sha", queryValues(form), nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// FSMusicInfo returns music metadata such as cover art.
func (c *Client) FSMusicInfo(ctx context.Context, payload any) (map[string]any, error) {
	return c.fsMusicInfoWithBaseURL(ctx, payload, webAPIBaseURL)
}

func (c *Client) fsMusicInfoWithBaseURL(ctx context.Context, payload any, baseURL string) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	resp, err := c.requestJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/files/music_info", queryValues(form), nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// FSVideoSubtitle returns subtitle list for a video file.
func (c *Client) FSVideoSubtitle(ctx context.Context, payload any) (map[string]any, error) {
	return c.fsVideoSubtitleWithBaseURL(ctx, payload, webAPIBaseURL)
}

func (c *Client) fsVideoSubtitleWithBaseURL(ctx context.Context, payload any, baseURL string) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	resp, err := c.requestJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/movies/subtitle", queryValues(form), nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// ToolClearEmptyFolder removes empty folders from the cloud drive.
func (c *Client) ToolClearEmptyFolder(ctx context.Context) (map[string]any, error) {
	return c.toolClearEmptyFolderWithBaseURL(ctx, "https://115.com")
}

func (c *Client) toolClearEmptyFolderWithBaseURL(ctx context.Context, baseURL string) (map[string]any, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"?ct=tool&ac=clear_empty_folder", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func normalize115SearchPayload(payload any) map[string]any {
	switch typed := payload.(type) {
	case string:
		return map[string]any{"search_value": strings.TrimSpace(typed)}
	case map[string]any:
		return typed
	case nil:
		return map[string]any{}
	default:
		return map[string]any{"search_value": strings.TrimSpace(fmt.Sprint(typed))}
	}
}

func normalize115MovePayload(payload any, key string) url.Values {
	form := url.Values{}
	switch typed := payload.(type) {
	case int:
		form.Set(key, strconv.Itoa(typed))
	case int64:
		form.Set(key, strconv.FormatInt(typed, 10))
	case string:
		form.Set(key, strings.TrimSpace(typed))
	case []int:
		for i, v := range typed {
			form.Set(key+"["+strconv.Itoa(i)+"]", strconv.Itoa(v))
		}
	case []int64:
		for i, v := range typed {
			form.Set(key+"["+strconv.Itoa(i)+"]", strconv.FormatInt(v, 10))
		}
	case []string:
		for i, v := range typed {
			form.Set(key+"["+strconv.Itoa(i)+"]", strings.TrimSpace(v))
		}
	case map[string]any:
		for k, v := range typed {
			form.Set(k, strings.TrimSpace(fmt.Sprint(v)))
		}
	default:
		if typed != nil {
			form.Set(key, strings.TrimSpace(fmt.Sprint(typed)))
		}
	}
	return form
}

func normalize115IDPayload(payload any, key string) map[string]any {
	switch typed := payload.(type) {
	case int:
		return map[string]any{key: typed}
	case int64:
		return map[string]any{key: typed}
	case string:
		return map[string]any{key: strings.TrimSpace(typed)}
	case map[string]any:
		return typed
	default:
		if typed != nil {
			return map[string]any{key: strings.TrimSpace(fmt.Sprint(typed))}
		}
		return map[string]any{}
	}
}

func queryValues(payload map[string]any) url.Values {
	form := url.Values{}
	for key, value := range payload {
		switch typed := value.(type) {
		case string:
			form.Set(key, typed)
		case int:
			form.Set(key, strconv.Itoa(typed))
		case int64:
			form.Set(key, strconv.FormatInt(typed, 10))
		case bool:
			if typed {
				form.Set(key, "1")
			} else {
				form.Set(key, "0")
			}
		case []string:
			for i, item := range typed {
				form.Set(key+"["+strconv.Itoa(i)+"]", item)
			}
		case []int:
			for i, item := range typed {
				form.Set(key+"["+strconv.Itoa(i)+"]", strconv.Itoa(item))
			}
		case []int64:
			for i, item := range typed {
				form.Set(key+"["+strconv.Itoa(i)+"]", strconv.FormatInt(item, 10))
			}
		default:
			form.Set(key, strings.TrimSpace(fmt.Sprint(typed)))
		}
	}
	return form
}
