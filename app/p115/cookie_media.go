package p115

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (c *Client) WebVideoInfo(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	if strings.TrimSpace(valueAsString(form["pickcode"])) == "" {
		return nil, errors.New("视频 pickcode 不能为空")
	}
	return c.webGetChecked(ctx, "/files/video", queryValues(form))
}

func (c *Client) WebVideoTranscoded(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pick_code")
	if strings.TrimSpace(valueAsString(form["pick_code"])) == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	return c.webPostChecked(ctx, "/files/is_transcoded", queryValues(form))
}

func (c *Client) WebVideoSubtitle(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	if strings.TrimSpace(valueAsString(form["pickcode"])) == "" {
		return nil, errors.New("视频 pickcode 不能为空")
	}
	return c.webGetChecked(ctx, "/movies/subtitle", queryValues(form))
}

func (c *Client) WebVideoHistory(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pick_code")
	pickcode := strings.TrimSpace(valueAsString(form["pick_code"]))
	if pickcode == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	form["pick_code"] = pickcode
	values := queryValues(form)
	if strings.TrimSpace(values.Get("category")) == "" {
		values.Set("category", "1")
	}
	if strings.TrimSpace(values.Get("fetch")) == "" {
		values.Set("fetch", "one")
	}
	return c.webGetChecked(ctx, "/files/history", values)
}

func (c *Client) WebVideoSaveHistory(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pick_code")
	pickcode := strings.TrimSpace(valueAsString(form["pick_code"]))
	if pickcode == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	form["pick_code"] = pickcode
	values := queryValues(form)
	if strings.TrimSpace(values.Get("category")) == "" {
		values.Set("category", "1")
	}
	if strings.TrimSpace(values.Get("op")) == "" {
		values.Set("op", "update")
	}
	return c.webPostChecked(ctx, "/files/history", values)
}

func (c *Client) WebVideoUserSubtitle(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := queryValues(payload)
	if strings.TrimSpace(form.Get("pick_code")) == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	if strings.TrimSpace(form.Get("sid")) == "" && strings.TrimSpace(form.Get("action")) != "delete" {
		return nil, errors.New("字幕 ID 不能为空")
	}
	if strings.TrimSpace(form.Get("action")) == "" {
		form.Set("action", "set")
	}
	return c.webPostChecked(ctx, "/movies/user_subtitle", form)
}

func (c *Client) WebVideoUserMultitrack(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := queryValues(payload)
	if strings.TrimSpace(form.Get("pick_code")) == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	if strings.TrimSpace(form.Get("track_id")) == "" {
		return nil, errors.New("音轨 ID 不能为空")
	}
	return c.webPostChecked(ctx, "/movies/user_multitrack", form)
}

func (c *Client) WebVideoBatchPush(ctx context.Context, fileIDs []int64, folderIDs []int64) (map[string]any, error) {
	form := url.Values{}
	if ids := uniquePositiveIDs(fileIDs); len(ids) > 0 {
		form.Set("file_ids", joinInt64(ids))
	}
	if ids := uniquePositiveIDs(folderIDs); len(ids) > 0 {
		form.Set("folder_ids", joinInt64(ids))
	}
	if len(form) == 0 {
		return nil, errors.New("视频转码文件或目录 ID 不能为空")
	}
	return c.webPostChecked(ctx, "/movies/batch_push", form)
}

func (c *Client) WebVideoTranscodeJob(ctx context.Context, sha1 string, priority int) (map[string]any, error) {
	sha1 = strings.TrimSpace(sha1)
	if sha1 == "" {
		return nil, errors.New("视频 SHA1 不能为空")
	}
	if priority <= 0 {
		priority = 100
	}
	query := url.Values{
		"sha1":     {sha1},
		"priority": {strconv.Itoa(priority)},
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, "https://transcode.115.com/api/1.0/web/1.0/trans_code/check_transcode_job", query, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) WebMusic(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	if strings.TrimSpace(valueAsString(form["pickcode"])) == "" {
		return nil, errors.New("音乐 pickcode 不能为空")
	}
	return c.webGetChecked(ctx, "/files/music", queryValues(form))
}

func (c *Client) WebMusicFileExist(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	if strings.TrimSpace(valueAsString(form["pickcode"])) == "" {
		return nil, errors.New("音乐 pickcode 不能为空")
	}
	return c.webGetChecked(ctx, "/files/music_file_exist", queryValues(form))
}

func (c *Client) WebMusicFondList(ctx context.Context) (map[string]any, error) {
	return c.webGetChecked(ctx, "/files/music_fond_list", nil)
}

func (c *Client) WebMusicInfo(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	if strings.TrimSpace(valueAsString(form["pickcode"])) == "" {
		return nil, errors.New("音乐 pickcode 不能为空")
	}
	return c.webGetChecked(ctx, "/files/music_info", queryValues(form))
}

func (c *Client) WebMusicList(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := mapWithDefaults(payload, map[string]any{"topic_id": 1, "start": 0, "limit": 1150})
	return c.webGetChecked(ctx, "/files/music_list", queryValues(form))
}

func (c *Client) WebMusicNew(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := mapWithDefaults(payload, map[string]any{"topic_id": 1, "start": 0, "limit": 1150, "type": 0})
	return c.webGetChecked(ctx, "/files/musicnew", queryValues(form))
}

func (c *Client) WebMusicSet(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := mapWithDefaults(payload, map[string]any{"op": "add", "fond": 1, "music_id": 1, "topic_id": 1})
	return c.webPostChecked(ctx, "/files/music", queryValues(form))
}

func (c *Client) WebMusicStatus(ctx context.Context, payload any) (map[string]any, error) {
	form := normalize115IDPayload(payload, "pickcode")
	if strings.TrimSpace(valueAsString(form["pickcode"])) == "" {
		return nil, errors.New("音乐 pickcode 不能为空")
	}
	return c.webGetChecked(ctx, "/files/music_status", queryValues(form))
}

func (c *Client) WebMusicTopicListNew(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := mapWithDefaults(payload, map[string]any{"fond": 0, "hidden": 0, "limit": 1150, "start": 0})
	return c.webGetChecked(ctx, "/files/music_topic_listnew", queryValues(form))
}

func (c *Client) WebMusicTopicFond(ctx context.Context, topicID int64, fond bool) (map[string]any, error) {
	if topicID <= 0 {
		return nil, errors.New("听单 ID 不能为空")
	}
	value := "0"
	if fond {
		value = "1"
	}
	return c.webPostChecked(ctx, "/files/music_topic_fond", url.Values{
		"topic_id": {strconv.FormatInt(topicID, 10)},
		"fond":     {value},
	})
}

func (c *Client) WebMusicIncludeList(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := mapWithDefaults(payload, map[string]any{"type": 0, "start": 0, "limit": 1150})
	return c.webGetChecked(ctx, "/files/include_music_list", queryValues(form))
}

func (c *Client) WebMusicTopic(ctx context.Context, payload map[string]any) (map[string]any, error) {
	form := queryValues(payload)
	if strings.TrimSpace(form.Get("op")) == "" {
		form.Set("op", "add")
	}
	return c.webPostChecked(ctx, "/files/music_topic", form)
}

func mapWithDefaults(payload map[string]any, defaults map[string]any) map[string]any {
	out := make(map[string]any, len(defaults)+len(payload))
	for key, value := range defaults {
		out[key] = value
	}
	for key, value := range payload {
		out[key] = value
	}
	return out
}

func valueAsString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case fmt.Stringer:
		return typed.String()
	default:
		if typed == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}
