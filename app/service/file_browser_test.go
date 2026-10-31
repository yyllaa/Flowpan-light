package service

import (
	"context"
	"flowpan/app/core"
	"flowpan/app/p115"
	"testing"
)

func TestFileBrowserScopeAndSharedEvents(t *testing.T) {
	f := &Flowpan{config: core.Config{CookieString: "UID=123_A1; CID=fixture"}}
	first := f.FileBrowserScope()
	f.config.CookieString = "UID=123_A2; CID=renewed"
	if f.FileBrowserScope() != first {
		t.Fatal("relogin changed stable account")
	}
	f.config.CookieString = "UID=456_A1; CID=other"
	if f.FileBrowserScope() == first {
		t.Fatal("account cache crossed identities")
	}
	if f.FileBrowserRevision() != 0 {
		t.Fatal("initial revision")
	}
	_, _, _, err := f.fetchAndFollowEvents(context.Background(), core.CloudIndexEventState{}, func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error) {
		return []p115.LifeEvent{{FileID: 1, ParentID: 2}}, 1, 1, nil
	})
	if err != nil || f.FileBrowserRevision() != 1 {
		t.Fatal("shared event not consumed locally", err)
	}
	t.Log("FILE_BROWSER_EVENT existing_feed=1 additional_fetch=0 account_isolation=PASS same_UID_relogin=PASS")
}
func TestFileBrowserNames(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "a\\b", " bad", "bad\n", "bad\x00"} {
		if ValidFileBrowserName(name) {
			t.Fatalf("accepted %q", name)
		}
	}
	if !ValidFileBrowserName("音乐 2026.flac") {
		t.Fatal("valid unicode name rejected")
	}
}

func TestFileBrowserOpenTokenRotationKeepsStagedAccount(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{paths: paths, config: core.Config{UseOpenAPI: true, OpenAppID: 123, OpenAccessToken: "old-access", OpenRefreshToken: "old-refresh"}}
	original := f.FileBrowserScope()
	if err = f.saveOpenTokenWithMode(123, p115.OpenToken{AccessToken: "new-access", RefreshToken: "new-refresh"}, false); err != nil {
		t.Fatal(err)
	}
	if f.FileBrowserScope() != original {
		t.Fatal("automatic rotation orphaned upload staging")
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	reopened := &Flowpan{config: cfg}
	if reopened.FileBrowserScope() != original {
		t.Fatal("restart changed Open namespace")
	}
	if err = f.saveOpenTokenWithMode(123, p115.OpenToken{AccessToken: "other-access", RefreshToken: "other-refresh"}, true); err != nil {
		t.Fatal(err)
	}
	if f.FileBrowserScope() == original {
		t.Fatal("explicit authorization crossed accounts")
	}
}
