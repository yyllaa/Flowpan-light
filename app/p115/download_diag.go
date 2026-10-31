package p115

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DownloadURLInfo is the small response snapshot needed to diagnose a direct
// URL without downloading the media body.
type DownloadURLInfo struct {
	Pickcode      string
	Source        string
	UserAgent     string
	StatusCode    int
	ContentType   string
	ContentLength int64
	AcceptRanges  string
	FinalURL      string
	ExpiresAt     time.Time
}

// InspectDownloadURL follows the direct URL with a one-byte range request and
// returns the headers that explain player and cross-device playback failures.
func (c *Client) InspectDownloadURL(ctx context.Context, pickcode string, source string, rawURL string, userAgent string) (DownloadURLInfo, error) {
	info := DownloadURLInfo{
		Pickcode:  strings.ToLower(strings.TrimSpace(pickcode)),
		Source:    strings.TrimSpace(source),
		UserAgent: strings.TrimSpace(userAgent),
		ExpiresAt: downloadURLExpiresAt(rawURL),
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("Range", "bytes=0-0")
	if info.UserAgent != "" {
		req.Header.Set("User-Agent", info.UserAgent)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return info, err
	}
	defer resp.Body.Close()
	info.StatusCode = resp.StatusCode
	info.ContentType = strings.TrimSpace(resp.Header.Get("Content-Type"))
	info.ContentLength = resp.ContentLength
	info.AcceptRanges = strings.TrimSpace(resp.Header.Get("Accept-Ranges"))
	if resp.Request != nil && resp.Request.URL != nil {
		info.FinalURL = resp.Request.URL.String()
	}
	return info, nil
}

func downloadURLExpiresAt(rawURL string) time.Time {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return time.Time{}
	}
	query := parsed.Query()
	if value := query.Get("t"); value != "" {
		if unix, err := strconv.ParseInt(value, 10, 64); err == nil && unix > 0 {
			return time.Unix(unix, 0)
		}
	}
	if value := query.Get("X-Amz-Date"); value != "" {
		if signedAt, err := time.Parse("20060102T150405Z", value); err == nil {
			if seconds, err := strconv.ParseInt(query.Get("X-Amz-Expires"), 10, 64); err == nil && seconds > 0 {
				return signedAt.Add(time.Duration(seconds) * time.Second)
			}
		}
	}
	return time.Time{}
}
