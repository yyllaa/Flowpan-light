package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

type ponytailTrackedBody struct {
	io.Reader
	closed bool
}

func (b *ponytailTrackedBody) Close() error { b.closed = true; return nil }

func TestPonytailWeComResponseContract(t *testing.T) {
	oldHTTP := interactionHTTP
	t.Cleanup(func() { interactionHTTP = oldHTTP })
	const key = "ponytail-corp\x00ponytail-secret"
	wecomTokenCacheMu.Lock()
	wecomTokenCache[key] = wecomTokenCacheEntry{Token: "ponytail-token", ExpiresAt: time.Now().Add(time.Hour)}
	wecomTokenCacheMu.Unlock()
	t.Cleanup(func() { wecomTokenCacheMu.Lock(); delete(wecomTokenCache, key); wecomTokenCacheMu.Unlock() })
	f := &Flowpan{config: core.Config{InteractionWeComCorpID: "ponytail-corp", InteractionWeComSecret: "ponytail-secret", InteractionWeComAgentID: "100"}}
	for _, tc := range []struct {
		name, body, want string
		status           int
		transportError   bool
	}{
		{"success", `{"errcode":0,"errmsg":"ok"}`, "", 200, false},
		{"business-error", `{"errcode":40013,"errmsg":"invalid corp"}`, "40013 invalid corp", 200, false},
		{"malformed", `{`, "unexpected EOF", 200, false},
		{"empty", "", "EOF", 200, false},
		{"http-status-existing-behavior", `{"errcode":0}`, "", 503, false},
		{"transport", "", "offline fixture", 200, true},
	} {
		for _, caller := range []string{"menu", "message"} {
			t.Run(tc.name+"/"+caller, func(t *testing.T) {
				body := &ponytailTrackedBody{Reader: strings.NewReader(tc.body)}
				calls := 0
				interactionHTTP = &http.Client{Transport: wecomRoundTripperFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
						t.Fatal("request contract changed")
					}
					if tc.transportError {
						return nil, errors.New("offline fixture")
					}
					return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: body}, nil
				})}
				var err error
				if caller == "menu" {
					err = updateWeComMenu(context.Background(), "ponytail-token", "100", "menu/create", wecomMenuDefinition())
				} else {
					err = f.sendWeComMessageTo(context.Background(), "fixture-user", "fixture-message")
				}
				if tc.want == "" && err != nil {
					t.Fatal(err)
				}
				if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Fatalf("error=%v want=%q", err, tc.want)
				}
				if err != nil && strings.Contains(err.Error(), "ponytail-token") {
					t.Fatal("token exposed in error")
				}
				if calls != 1 || body.closed == tc.transportError {
					t.Fatalf("calls=%d closed=%v", calls, body.closed)
				}
			})
		}
	}
}
