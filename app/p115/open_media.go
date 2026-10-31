package p115

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type OpenVideoHistoryOptions struct {
	Pickcode string `json:"pick_code"`
	Time     int    `json:"time,omitempty"`
	WatchEnd int    `json:"watch_end,omitempty"`
}

type OpenVideoPushOptions struct {
	Pickcode string `json:"pick_code"`
	Op       string `json:"op,omitempty"`
}

func (c *Client) OpenVideoPlay(ctx context.Context, token string, pickcode string) (map[string]any, error) {
	query, err := openVideoPickcodeQuery(pickcode)
	if err != nil {
		return nil, err
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/video/play", query, nil, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenVideoSubtitle(ctx context.Context, token string, pickcode string) (map[string]any, error) {
	query, err := openVideoPickcodeQuery(pickcode)
	if err != nil {
		return nil, err
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/video/subtitle", query, nil, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenVideoHistory(ctx context.Context, token string, pickcode string) (map[string]any, error) {
	query, err := openVideoPickcodeQuery(pickcode)
	if err != nil {
		return nil, err
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/video/history", query, nil, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenVideoSaveHistory(ctx context.Context, token string, options OpenVideoHistoryOptions) (map[string]any, error) {
	pickcode := strings.TrimSpace(options.Pickcode)
	if pickcode == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	watchEnd := options.WatchEnd
	if watchEnd != 0 {
		watchEnd = 1
	}
	form := url.Values{
		"pick_code": {pickcode},
		"time":      {strconv.Itoa(max(options.Time, 0))},
		"watch_end": {strconv.Itoa(watchEnd)},
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/video/history", nil, form, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) OpenVideoPush(ctx context.Context, token string, options OpenVideoPushOptions) (map[string]any, error) {
	pickcode := strings.TrimSpace(options.Pickcode)
	if pickcode == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	op := strings.TrimSpace(options.Op)
	if op == "" {
		op = "vip_push"
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/video/video_push", nil, url.Values{
		"pick_code": {pickcode},
		"op":        {op},
	}, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func openVideoPickcodeQuery(pickcode string) (url.Values, error) {
	pickcode = strings.TrimSpace(pickcode)
	if pickcode == "" {
		return nil, errors.New("视频 pick_code 不能为空")
	}
	return url.Values{"pick_code": {pickcode}}, nil
}
