package core

import "testing"

func TestNormalizeEmbyUserPlaybackRules(t *testing.T) {
	rules := NormalizeEmbyUserPlaybackRules([]EmbyUserPlaybackRule{
		{UserID: " User-A ", UserName: " Alice ", Mode: "PROXY"},
		{UserID: "", Mode: EmbyModeDisabled},
		{UserID: "user-a", UserName: "Alice 2", Mode: EmbyModeRedirect},
		{UserID: "user-b", Mode: "unknown"},
	})
	if len(rules) != 2 {
		t.Fatalf("expected two normalized rules, got %#v", rules)
	}
	if rules[0].UserID != "user-a" || rules[0].UserName != "Alice 2" || rules[0].Mode != EmbyModeRedirect {
		t.Fatalf("expected last duplicate rule to win, got %#v", rules[0])
	}
	if rules[1].Mode != EmbyModeInherit {
		t.Fatalf("unknown mode should normalize to inherit, got %#v", rules[1])
	}
}

func TestResolveEmbyPlaybackMode(t *testing.T) {
	cfg := Config{
		EmbyPlaybackMode: EmbyModeProxy,
		EmbyUserPlaybackRules: []EmbyUserPlaybackRule{
			{UserID: "redirect-user", Mode: EmbyModeRedirect},
			{UserID: "disabled-user", Mode: EmbyModeDisabled},
			{UserID: "inherit-user", Mode: EmbyModeInherit},
		},
	}
	cases := []struct {
		name       string
		userID     string
		wantMode   string
		wantSource string
	}{
		{name: "missing user id", wantMode: EmbyModeProxy, wantSource: "global"},
		{name: "unconfigured user", userID: "other", wantMode: EmbyModeProxy, wantSource: "global"},
		{name: "case insensitive override", userID: "REDIRECT-USER", wantMode: EmbyModeRedirect, wantSource: "user-rule"},
		{name: "disabled override", userID: "disabled-user", wantMode: EmbyModeDisabled, wantSource: "user-rule"},
		{name: "explicit inherit", userID: "inherit-user", wantMode: EmbyModeProxy, wantSource: "user-inherit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mode, source := ResolveEmbyPlaybackMode(cfg, tc.userID)
			if mode != tc.wantMode || source != tc.wantSource {
				t.Fatalf("got mode=%q source=%q, want mode=%q source=%q", mode, source, tc.wantMode, tc.wantSource)
			}
		})
	}
}

func TestResolveEmbyPlaybackModeDefaultsToRedirect(t *testing.T) {
	mode, source := ResolveEmbyPlaybackMode(Config{EmbyPlaybackMode: "invalid"}, "user")
	if mode != EmbyModeRedirect || source != "global" {
		t.Fatalf("invalid global mode should fall back to redirect, got mode=%q source=%q", mode, source)
	}
}
