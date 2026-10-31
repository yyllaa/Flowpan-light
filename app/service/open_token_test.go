package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestIsOpenAccessTokenError(t *testing.T) {
	cases := []error{
		errors.New("access_token invalid"),
		errors.New("access token invalid"),
		errors.New("code=40140126: token expired"),
		errors.New("40140125"),
		&p115.APIError{Code: 40140126, Message: "token expired"},
	}
	for _, err := range cases {
		if !isOpenAccessTokenError(err) {
			t.Fatalf("expected access token error for %q", err.Error())
		}
	}
	if isOpenAccessTokenError(errors.New("refresh token error")) {
		t.Fatal("refresh token errors should not be treated as access token errors")
	}
}

func TestIsOpenRefreshTokenError(t *testing.T) {
	if !p115.IsOpenRefreshTokenError(&p115.APIError{Code: 40140116, Message: "refresh_token invalid"}) {
		t.Fatal("expected refresh token invalid error")
	}
	if p115.IsOpenRefreshTokenError(&p115.APIError{Code: 40140117, Message: "refresh too frequent"}) {
		t.Fatal("refresh frequency error should not require reauthorization")
	}
}

func TestIsOpenRefreshTooFrequentError(t *testing.T) {
	if !isOpenRefreshTooFrequentError(&p115.APIError{Code: 40140117, Message: "refresh too frequent"}) {
		t.Fatal("expected 40140117 to be treated as refresh throttling")
	}
	if !isOpenRefreshTooFrequentError(errors.New("code=40140117: 刷新过于频繁，请稍后再试")) {
		t.Fatal("expected refresh throttling text to be recognized")
	}
	if isOpenRefreshTooFrequentError(&p115.APIError{Code: 40140116, Message: "refresh_token invalid"}) {
		t.Fatal("refresh token invalid should not be treated as throttling")
	}
}

func TestIsOpenAPIBootstrapRetryableError(t *testing.T) {
	retryable := []error{
		context.Canceled,
		context.DeadlineExceeded,
		errors.New(`Post "https://passportapi.115.com/open/authDeviceCode": context canceled`),
		errors.New("unexpected EOF"),
		errors.New("read tcp: i/o timeout"),
		errors.New("connection reset by peer"),
		errors.New("HTTP 503: upstream unavailable"),
	}
	for _, err := range retryable {
		if !isOpenAPIBootstrapRetryableError(err) {
			t.Fatalf("expected retryable bootstrap error for %q", err.Error())
		}
	}

	nonRetryable := []error{
		errors.New("code=40140100: invalid client_id"),
		errors.New("HTTP 404: not found"),
		&p115.APIError{Code: 40140100, Message: "invalid client_id"},
	}
	for _, err := range nonRetryable {
		if isOpenAPIBootstrapRetryableError(err) {
			t.Fatalf("expected non-retryable bootstrap error for %q", err.Error())
		}
	}
}

func TestMain115CookieConfiguredUsesSavedCookie(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{CookieString: "UID=123; CID=cid; SEID=seid"}}
	if !flowpan.Main115CookieConfigured() {
		t.Fatal("expected saved main cookie to be available")
	}

	flowpan.config.CookieString = ""
	if flowpan.Main115CookieConfigured() {
		t.Fatal("empty cookie should not be available")
	}
}

func TestBootstrapCookieStringLoadsSavedConfigCookie(t *testing.T) {
	client, err := p115.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{
		client: client,
		config: core.Config{CookieString: "UID=123; CID=cid; SEID=seid"},
	}
	cookieText, err := flowpan.bootstrapCookieString()
	if err != nil {
		t.Fatal(err)
	}
	if p115.UserIDFromCookieString(cookieText) != 123 {
		t.Fatalf("bootstrap cookie was not loaded from config: %q", cookieText)
	}
	if p115.UserIDFromCookieString(client.SaveCookieString()) != 123 {
		t.Fatalf("client cookie jar was not updated: %q", client.SaveCookieString())
	}
}

func TestSaveOpenTokenPreserveModeDoesNotReenableCookieMode(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{UseOpenAPI: false}}
	if err := flowpan.saveOpenTokenWithMode(1001, p115.OpenToken{AppID: 1001, AccessToken: "access-token", RefreshToken: "refresh-token"}, false); err != nil {
		t.Fatal(err)
	}
	cfg := flowpan.Config()
	if cfg.UseOpenAPI {
		t.Fatalf("background token save should not re-enable OpenAPI: %+v", cfg)
	}
	if cfg.OpenAccessToken != "access-token" || cfg.OpenRefreshToken != "refresh-token" {
		t.Fatalf("background token save lost tokens: %+v", cfg)
	}
}

func TestClearOpenAuthorizationDisablesOpenAPI(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{
		UseOpenAPI:         true,
		OpenAppID:          1001,
		OpenAccessToken:    "access-token",
		OpenRefreshToken:   "refresh-token",
		OpenTokenUpdatedAt: time.Now().Unix(),
	}}
	if err := flowpan.clearOpenAuthorization(); err != nil {
		t.Fatal(err)
	}
	cfg := flowpan.Config()
	if cfg.UseOpenAPI || cfg.OpenAccessToken != "" || cfg.OpenRefreshToken != "" || cfg.OpenTokenUpdatedAt != 0 {
		t.Fatalf("clear authorization should disable OpenAPI and clear tokens: %+v", cfg)
	}
}

func TestRetryOpenActionRefreshesAccessTokenOnce(t *testing.T) {
	var tokenCalls []bool
	var actionTokens []string
	clearCalls := 0

	got, err := retryOpenAction(
		func(forceRefresh bool) (string, error) {
			tokenCalls = append(tokenCalls, forceRefresh)
			if forceRefresh {
				return "new-token", nil
			}
			return "old-token", nil
		},
		func(string) bool {
			clearCalls++
			return true
		},
		isOpenAccessTokenError,
		func(token string) (string, error) {
			actionTokens = append(actionTokens, token)
			if token == "old-token" {
				return "", errors.New("access_token invalid")
			}
			return "ok", nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got != "ok" {
		t.Fatalf("unexpected result: %s", got)
	}
	if len(tokenCalls) != 2 || tokenCalls[0] || !tokenCalls[1] {
		t.Fatalf("unexpected token calls: %v", tokenCalls)
	}
	if len(actionTokens) != 2 || actionTokens[0] != "old-token" || actionTokens[1] != "new-token" {
		t.Fatalf("unexpected action tokens: %v", actionTokens)
	}
	if clearCalls != 1 {
		t.Fatalf("expected one clear call, got %d", clearCalls)
	}
}

func TestRetryOpenActionDoesNotRefreshOtherErrors(t *testing.T) {
	tokenCalls := 0
	clearCalls := 0

	_, err := retryOpenAction(
		func(forceRefresh bool) (string, error) {
			tokenCalls++
			return "old-token", nil
		},
		func(string) bool {
			clearCalls++
			return true
		},
		isOpenAccessTokenError,
		func(token string) (string, error) {
			return "", errors.New("network failed")
		},
	)
	if err == nil {
		t.Fatal("expected original error")
	}
	if tokenCalls != 1 {
		t.Fatalf("expected one token call, got %d", tokenCalls)
	}
	if clearCalls != 0 {
		t.Fatalf("unexpected clear call count: %d", clearCalls)
	}
}

func TestRetryOpenActionReusesLatestTokenWhenClearDoesNotForce(t *testing.T) {
	var tokenCalls []bool
	clearCalls := 0

	got, err := retryOpenAction(
		func(forceRefresh bool) (string, error) {
			tokenCalls = append(tokenCalls, forceRefresh)
			if len(tokenCalls) == 1 {
				return "old-token", nil
			}
			return "latest-token", nil
		},
		func(string) bool {
			clearCalls++
			return false
		},
		isOpenAccessTokenError,
		func(token string) (string, error) {
			if token == "old-token" {
				return "", errors.New("access_token invalid")
			}
			return "ok", nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got != "ok" {
		t.Fatalf("unexpected result: %s", got)
	}
	if len(tokenCalls) != 2 || tokenCalls[0] || tokenCalls[1] {
		t.Fatalf("unexpected token calls: %v", tokenCalls)
	}
	if clearCalls != 1 {
		t.Fatalf("expected one clear call, got %d", clearCalls)
	}
}

func TestOpenAccessTokenFresh(t *testing.T) {
	now := time.Unix(2_000_000, 0)
	cfg := core.Config{
		OpenAccessToken:    "access-token",
		OpenTokenUpdatedAt: now.Add(-openAccessTokenRefreshBefore + time.Minute).Unix(),
	}
	if !openAccessTokenFresh(cfg, now) {
		t.Fatal("expected token inside refresh window to be fresh")
	}

	cfg.OpenTokenUpdatedAt = now.Add(-openAccessTokenRefreshBefore - time.Second).Unix()
	if openAccessTokenFresh(cfg, now) {
		t.Fatal("expected old token to need proactive refresh")
	}

	cfg.OpenTokenUpdatedAt = 0
	if openAccessTokenFresh(cfg, now) {
		t.Fatal("expected legacy token without timestamp to need proactive refresh")
	}

	cfg.OpenTokenUpdatedAt = now.Add(time.Minute).Unix()
	if openAccessTokenFresh(cfg, now) {
		t.Fatal("expected future timestamp to need refresh")
	}
}

func TestSavedOpenAccessTokenFallback(t *testing.T) {
	if token, ok := savedOpenAccessTokenFallback(false, " saved-token "); !ok || token != "saved-token" {
		t.Fatalf("expected saved token fallback, got=%q ok=%v", token, ok)
	}
	if token, ok := savedOpenAccessTokenFallback(true, "saved-token"); ok || token != "" {
		t.Fatalf("forced refresh should not reuse stale token, got=%q ok=%v", token, ok)
	}
	if token, ok := savedOpenAccessTokenFallback(false, " "); ok || token != "" {
		t.Fatalf("empty token should not fallback, got=%q ok=%v", token, ok)
	}
}

func TestOpenTokenRefreshThrottle(t *testing.T) {
	clearOpenTokenRefreshThrottle()
	t.Cleanup(clearOpenTokenRefreshThrottle)

	now := time.Unix(2_000_000, 0)
	if openTokenRefreshThrottled(now) {
		t.Fatal("expected throttle to be clear")
	}

	noteOpenTokenRefreshThrottle(now)
	if !openTokenRefreshThrottled(now.Add(4 * time.Minute)) {
		t.Fatal("expected throttle to stay active inside the cooldown window")
	}
	if openTokenRefreshThrottled(now.Add(6 * time.Minute)) {
		t.Fatal("expected throttle to expire after the cooldown window")
	}
}
