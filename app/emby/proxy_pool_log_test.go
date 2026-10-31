package emby

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

func TestSub115PoolRouteLogThrottle(t *testing.T) {
	for _, mode := range []string{"no-matching-rule", "pool-disabled", "account", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			paths, err := core.NewPaths(home)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := core.LoadConfig(paths)
			if err != nil {
				t.Fatal(err)
			}
			cfg.EmbyPlaybackMode = core.EmbyModeRedirect
			accounts, _ := json.Marshal([]service.Sub115PoolAccount{{ID: "sub-a", Name: "Test", Enabled: mode != "blocked", Device: core.DefaultDevice, CookieString: "UID=1001; CID=test", ReceivePath: "/Flowpan"}})
			rules, _ := json.Marshal([]service.Sub115PoolRule{{EmbyUserID: "bound-user", AccountID: "sub-a", Enabled: true}})
			cfg.Sub115PoolAccounts, cfg.Sub115PoolRules = string(accounts), string(rules)
			if mode == "pool-disabled" {
				cfg.Sub115PoolRules = "[]"
			}
			if err := core.SaveConfig(paths, cfg); err != nil {
				t.Fatal(err)
			}
			flowpan, err := service.New(home)
			if err != nil {
				t.Fatal(err)
			}
			logs := []string{}
			proxy := NewProxy(home, "http://127.0.0.1:8088", func(format string, args ...any) {
				line := fmt.Sprintf(format, args...)
				if strings.Contains(line, "[sub115-pool]") {
					logs = append(logs, line)
				}
			})
			user, account := "deleted-user", ""
			if mode == "account" || mode == "blocked" {
				user = "bound-user"
			}
			if mode == "account" {
				account = "sub-a"
			}
			request := func(item, uid string) {
				proxy.rememberItemPath(item, "", "http://127.0.0.1:8088/d/abc123.mp4?/movie.mp4")
				req := httptest.NewRequest(http.MethodGet, "/Videos/"+item+"/stream.mp4?UserId="+uid, nil)
				req.Header.Set("User-Agent", "PlayerUA")
				scope := playbackDirectURLCacheScope(flowpan, account, flowpan.Sub115PoolRulesConfigured())
				proxy.directMu.Lock()
				proxy.cacheDirectURLLocked(directURLCacheKey(scope+":abc123", "PlayerUA", embyPlaybackCacheIdentity(req)), "https://cdn.example/video.mp4?t=4102444800")
				proxy.directMu.Unlock()
				rec := httptest.NewRecorder()
				handled, err := proxy.tryHandlePlayback(rec, req, flowpan, cfg, nil)
				want := http.StatusFound
				if mode == "blocked" {
					want = http.StatusForbidden
				}
				if err != nil || !handled || rec.Code != want {
					t.Fatalf("handled=%t status=%d err=%v", handled, rec.Code, err)
				}
			}
			for i := 0; i < 60; i++ {
				request(fmt.Sprint(139800+i%2), user)
			}
			want := 1
			if mode == "blocked" {
				want = 60
			}
			t.Logf("mode=%s requests=60 route_logs=%d", mode, len(logs))
			if len(logs) != want {
				t.Errorf("route_logs=%d want=%d", len(logs), want)
			}
			if mode == "blocked" {
				return
			}
			proxy.hitLogMu.Lock()
			for key := range proxy.hitLogs {
				proxy.hitLogs[key] = time.Now().Add(-redirectHitLogWindow - time.Second)
			}
			proxy.hitLogMu.Unlock()
			before := len(logs)
			request("139800", user)
			if len(logs) != before+1 {
				t.Error("route log did not resume after the throttle window")
			}
			if mode == "no-matching-rule" {
				before = len(logs)
				request("139800", "another-user")
				if len(logs) != before+1 {
					t.Error("different user log was suppressed")
				}
			}
		})
	}
}
