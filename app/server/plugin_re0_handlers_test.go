package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRE0ConfigAndActionValidation(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	cases := []struct{ action, method, body, want string }{
		{"config", "GET", "", `"authorized":false`},
		{"config", "POST", `{"enabled":true,"scheduled":true,"cron":"0 0 8 * * *","method":"daily","access_token":"forged"}`, `"authorized":false`},
		{"config", "GET", "", `"scheduled":true`},
		{"config", "POST", `{"method":"invalid","cron":"0 0 8 * * *"}`, `"code":400`},
		{"checkin", "GET", "", `"code":405`},
		{"checkin", "POST", `{}`, `请先授权 RE0 账号`},
		{"auth", "POST", `{"code":"fixture","state":"invalid"}`, `授权回调无效`},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(tc.method, "/api/plugins/re0/"+tc.action, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handlePluginRE0(w, r)
		if !strings.Contains(w.Body.String(), tc.want) || strings.Contains(w.Body.String(), "forged") {
			t.Fatalf("%s %s: %s", tc.method, tc.action, w.Body.String())
		}
	}
	for _, action := range []string{"config", "auth-url", "auth", "me", "checkin", "resources", "unlock"} {
		_, pattern := s.mux.Handler(httptest.NewRequest(http.MethodPost, "/api/plugins/re0/"+action, nil))
		if pattern != "/api/plugins/re0/"+action {
			t.Fatalf("route %s: %s", action, pattern)
		}
	}
}
