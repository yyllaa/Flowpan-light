package p115

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// LoginStatus performs a lightweight cookie login-state check.
func (c *Client) LoginStatus(ctx context.Context) (bool, error) {
	return c.loginStatusWithBaseURL(ctx, "https://my.115.com")
}

// LoginRenewal performs 115's lightweight renewal check for the current
// cookie session. It is deliberately separate from LoginStatus so callers can
// choose the endpoint without mixing the Cookie and OpenAPI authentication
// paths.
func (c *Client) LoginRenewal(ctx context.Context, app string) (bool, error) {
	return c.loginRenewalWithBaseURL(ctx, app, passportAPIBaseURL)
}

func (c *Client) loginRenewalWithBaseURL(ctx context.Context, app string, baseURL string) (bool, error) {
	rawURL := strings.TrimRight(baseURL, "/") + "/app/1.0/" + safe115App(app) + "/1.0/login/renewal"
	resp, err := c.requestJSONMaybeEncrypted(ctx, http.MethodGet, rawURL, nil, nil, nil)
	if err != nil {
		return false, err
	}
	return boolValue(resp, "state"), nil
}

func (c *Client) loginStatusWithBaseURL(ctx context.Context, baseURL string) (bool, error) {
	resp, err := c.requestJSONMaybeEncrypted(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/", url.Values{
		"ct": {"guide"},
		"ac": {"status"},
	}, nil, nil)
	if err != nil {
		return false, err
	}
	return boolValue(resp, "state"), nil
}

// LoginDevices returns all currently logged-in devices for the selected 115 app channel.
func (c *Client) LoginDevices(ctx context.Context, app string) (map[string]any, error) {
	return c.loginDevicesWithBaseURL(ctx, app, qrCodeBaseURL)
}

func (c *Client) loginDevicesWithBaseURL(ctx context.Context, app string, baseURL string) (map[string]any, error) {
	return c.loginLogRequest(ctx, app, baseURL, "login_devices", nil)
}

// LoginOnline returns the online-login summary for the selected 115 app channel.
func (c *Client) LoginOnline(ctx context.Context, app string) (map[string]any, error) {
	return c.loginOnlineWithBaseURL(ctx, app, qrCodeBaseURL)
}

func (c *Client) loginOnlineWithBaseURL(ctx context.Context, app string, baseURL string) (map[string]any, error) {
	return c.loginLogRequest(ctx, app, baseURL, "login_online", nil)
}

// LoginLog returns recent login logs for the selected 115 app channel.
func (c *Client) LoginLog(ctx context.Context, app string, start int, limit int) (map[string]any, error) {
	return c.loginLogWithBaseURL(ctx, app, start, limit, qrCodeBaseURL)
}

func (c *Client) loginLogWithBaseURL(ctx context.Context, app string, start int, limit int, baseURL string) (map[string]any, error) {
	if start < 0 {
		start = 0
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 100 {
		limit = 100
	}
	return c.loginLogRequest(ctx, app, baseURL, "log", url.Values{
		"start": {strconv.Itoa(start)},
		"limit": {strconv.Itoa(limit)},
	})
}

func (c *Client) loginLogRequest(ctx context.Context, app string, baseURL string, action string, query url.Values) (map[string]any, error) {
	rawURL := strings.TrimRight(baseURL, "/") + "/app/1.0/" + safe115App(app) + "/1.0/login_log/" + action
	resp, err := c.requestJSONMaybeEncrypted(ctx, http.MethodGet, rawURL, query, nil, nil)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func safe115App(app string) string {
	app = strings.TrimSpace(app)
	if app == "" {
		return "web"
	}
	for _, r := range app {
		if r == '/' || r == '\\' || r == '?' || r == '&' || r == '#' || r == ' ' {
			return "web"
		}
	}
	return app
}
