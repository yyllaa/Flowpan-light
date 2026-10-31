package p115

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type PointsSignResult struct {
	UserID        int64          `json:"user_id"`
	Device        string         `json:"device,omitempty"`
	App           string         `json:"app,omitempty"`
	Signed        bool           `json:"signed"`
	AlreadySigned bool           `json:"already_signed,omitempty"`
	Verified      bool           `json:"verified,omitempty"`
	Message       string         `json:"message"`
	Raw           map[string]any `json:"raw,omitempty"`
	Data          map[string]any `json:"data,omitempty"`
	SignTime      int64          `json:"sign_time,omitempty"`
	SignCount     int64          `json:"sign_count,omitempty"`
	Points        int64          `json:"points,omitempty"`
}

func (c *Client) PointsSignWithDevice(ctx context.Context, device string) (PointsSignResult, error) {
	app, userAgent, err := pointsSignAppForDevice(device)
	if err != nil {
		return PointsSignResult{}, err
	}
	userID := UserIDFromCookieString(c.SaveCookieString())
	if userID == 0 {
		return PointsSignResult{}, fmt.Errorf("115 Cookie 缺少 UID")
	}
	result, err := c.pointsSignWithApp(ctx, device, app, userAgent, userID)
	if err == nil {
		return result, nil
	}
	if fallbackDevice, ok := pointsSignFallbackDevice(device); ok && isPointsSignLoginError(err) {
		fallbackApp, fallbackUserAgent, fallbackErr := pointsSignAppForDevice(fallbackDevice)
		if fallbackErr != nil {
			return PointsSignResult{}, fallbackErr
		}
		return c.pointsSignWithApp(ctx, fallbackDevice, fallbackApp, fallbackUserAgent, userID)
	}
	return PointsSignResult{}, err
}

func (c *Client) pointsSignWithApp(ctx context.Context, device string, app string, userAgent string, userID int64) (PointsSignResult, error) {
	status, err := c.pointsSignStatus(ctx, device, app, userAgent, userID)
	if err == nil && status.Signed {
		status.Device = device
		status.App = app
		status.AlreadySigned = true
		status.Verified = true
		if status.Message == "" {
			status.Message = "今日已签到，无需重复签到"
		}
		return status, nil
	}
	if isPointsSignLoginError(err) {
		return PointsSignResult{}, err
	}

	var result PointsSignResult
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		result, lastErr = c.pointsSignPost(ctx, device, app, userAgent, userID)
		if lastErr == nil {
			break
		}
		if isPointsSignLoginError(lastErr) {
			break
		}
		if attempt < 2 {
			if err := sleepContext(ctx, 3*time.Second); err != nil {
				return PointsSignResult{}, err
			}
		}
	}
	if lastErr != nil {
		return PointsSignResult{}, lastErr
	}
	result.Device = device

	verified, err := c.pointsSignStatus(ctx, device, app, userAgent, userID)
	if err == nil && verified.Signed {
		result.Signed = true
		result.Verified = true
		if result.SignCount == 0 {
			result.SignCount = verified.SignCount
		}
		if result.Points == 0 {
			result.Points = verified.Points
		}
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("115 签到后状态校验失败：%w", err)
	}
	return result, fmt.Errorf("115 签到接口返回成功，但未确认今日已签到")
}

func pointsSignFallbackDevice(device string) (string, bool) {
	switch NormalizeLoginDevice(device) {
	case "ios", "ipad":
		return "android", true
	default:
		return "", false
	}
}

func isPointsSignLoginError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		if apiErr.Code == 99 || apiErr.Code == 990001 {
			return true
		}
		message := strings.TrimSpace(apiErr.Message)
		if strings.Contains(message, "重新登录") || strings.Contains(message, "登录") {
			return true
		}
	}
	message := err.Error()
	return strings.Contains(message, "code=99") || strings.Contains(message, "重新登录") || strings.Contains(message, "登录")
}

func (c *Client) pointsSignStatus(ctx context.Context, device string, app string, userAgent string, userID int64) (PointsSignResult, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, pointsSignURL(app), nil, nil, pointsSignHeaders(userAgent))
	if err != nil {
		return PointsSignResult{}, err
	}
	if err := checkResponse(resp); err != nil {
		return PointsSignResult{}, err
	}
	result := normalizePointsSignResult(resp)
	result.UserID = userID
	result.Device = device
	result.App = app
	result.Raw = resp
	result.Signed = false
	if data, err := getMap(resp, "data"); err == nil {
		result.Signed = boolValue(data, "is_sign_today")
	}
	return result, nil
}

func (c *Client) pointsSignPost(ctx context.Context, device string, app string, userAgent string, userID int64) (PointsSignResult, error) {
	now := time.Now().Unix()
	form := url.Values{
		"token":      {pointsSignToken(userID, now)},
		"token_time": {strconv.FormatInt(now, 10)},
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, pointsSignURL(app), nil, form, pointsSignHeaders(userAgent))
	if err != nil {
		return PointsSignResult{}, err
	}
	if err := checkResponse(resp); err != nil {
		return PointsSignResult{}, err
	}
	result := normalizePointsSignResult(resp)
	result.UserID = userID
	result.Device = device
	result.App = app
	result.Raw = resp
	return result, nil
}

func pointsSignURL(app string) string {
	return openAPIBaseURL + "/" + app + "/2.0/user/points_sign"
}

func pointsSignHeaders(userAgent string) map[string]string {
	if userAgent == "" {
		return nil
	}
	return map[string]string{"User-Agent": userAgent}
}

func pointsSignAppForDevice(device string) (string, string, error) {
	device = NormalizeLoginDevice(device)
	app, userAgent, err := normalizeLoginApp(device)
	if err != nil {
		return "", "", err
	}
	switch device {
	case "ios", "ipad":
		if userAgent == "" {
			userAgent = loginDeviceUserAgent(device)
		}
		return "ios", userAgent, nil
	case "android", "alipaymini", "harmony":
		if userAgent == "" {
			userAgent = loginDeviceUserAgent("android")
		}
		return "android", userAgent, nil
	default:
		if app == "ios" || app == "android" {
			return app, userAgent, nil
		}
		return "android", loginDeviceUserAgent("android"), nil
	}
}

func pointsSignToken(userID int64, tokenTime int64) string {
	sum := sha1.Sum([]byte(fmt.Sprintf("%d-Points_Sign@#115-%d", userID, tokenTime)))
	return fmt.Sprintf("%x", sum[:])
}

func normalizePointsSignResult(resp map[string]any) PointsSignResult {
	result := PointsSignResult{
		Signed:  true,
		Message: FirstString(resp, "msg", "message", "error_msg"),
	}
	if data, err := getMap(resp, "data"); err == nil {
		result.Data = data
		if result.Message == "" {
			result.Message = FirstString(data, "msg", "message", "error_msg")
		}
		result.SignTime = firstInt64(data, "sign_time", "time", "date")
		result.SignCount = firstInt64(data, "sign_count", "days", "continuous_day", "continuous_days", "sign_num")
		result.Points = firstInt64(data, "points_num", "points", "point", "reward", "reward_points")
	}
	if result.Message == "" {
		result.Message = "签到成功"
	}
	return result
}
