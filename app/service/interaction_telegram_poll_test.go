package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestPrepareTelegramPollingDeletesWebhookWithoutDroppingUpdates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botsecret/deleteWebhook" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if got := r.Form.Get("drop_pending_updates"); got != "false" {
			t.Fatalf("unexpected drop_pending_updates: %q", got)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()

	previousBaseURL := telegramAPIBaseURL
	telegramAPIBaseURL = server.URL
	t.Cleanup(func() { telegramAPIBaseURL = previousBaseURL })

	flowpan := &Flowpan{config: core.Config{InteractionTelegramEnabled: true, InteractionTelegramBotToken: "secret"}}
	if err := flowpan.PrepareTelegramPolling(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestTelegramTransportErrorRedactsTokenAndPreservesCause(t *testing.T) {
	token := "123456:secret-token"
	cause := &url.Error{Op: "Get", URL: telegramBotEndpoint(token, "getUpdates"), Err: io.EOF}
	err := telegramRequestError(cause, token)
	if strings.Contains(err.Error(), token) {
		t.Fatalf("telegram token leaked in error: %s", err)
	}
	if !strings.Contains(err.Error(), "<redacted>") {
		t.Fatalf("redacted marker missing: %s", err)
	}
	if !errors.Is(err, io.EOF) {
		t.Fatal("wrapped EOF cause was lost")
	}
}

func TestTelegramPollHTTPTimeoutIncludesNetworkMargin(t *testing.T) {
	if got := telegramPollHTTPTimeout(25); got != 55*time.Second {
		t.Fatalf("unexpected poll timeout: %s", got)
	}
	if got := telegramPollHTTPTimeout(0); got != 35*time.Second {
		t.Fatalf("unexpected minimum timeout: %s", got)
	}
}
