package fntv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFNTVPlaybackLogsAndSecretIsolation(t *testing.T) {
	var logs []string
	calls := 0
	fail := false
	p := fixtureProxy(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(streamFixture("/media/movie.strm")))
	}, func(context.Context, string, string) (string, error) {
		calls++
		if fail {
			return "", errors.New("https://secret.test/?token=private-error")
		}
		return "https://cdn.test/movie?t=4102444800&token=private-signature", nil
	}, func() string { return "private-account" })
	p.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	link := ticketURL(t, p, "private-cookie")
	if calls != 0 {
		t.Fatal("logging triggered early resolution")
	}
	r := httptest.NewRequest("GET", link, nil)
	r.Header.Set("User-Agent", "trim_player\nforged-log")
	r.Header.Set("Range", "bytes=0-0")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 302 || calls != 1 {
		t.Fatalf("status=%d calls=%d", w.Code, calls)
	}
	fail = true
	p.ServeHTTP(httptest.NewRecorder(), r)
	p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://proxy.test"+playPrefix+"private-invalid-ticket", nil))
	joined := strings.Join(logs, "\n")
	for _, want := range []string{"[fntv][metadata] request", "resolve=deferred cloud_request=0", "kind=range-probe", "range=\"bytes=0-0\"", "ua=\"trim_player forged-log\"", "status=302", "cdn_host=\"cdn.test\"", "url_hash=", "expires=2100-01-01T00:00:00Z", "reason=resolve status=502", "reason=session-invalid status=410"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
	for _, secret := range []string{link, "private-cookie", "private-account", "private-signature", "private-error", "private-invalid-ticket", "\nforged-log"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("secret or injected line logged: %q", secret)
		}
	}
	t.Log("FNTV_LOG_PASS: deferred metadata; range probe; player UA; 302 hash/expiry; failures; secrets excluded")
}
