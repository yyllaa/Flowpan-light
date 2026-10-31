package service

import (
	"context"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestMain115ConfiguredUsesPersistedCredentials(t *testing.T) {
	tests := []struct {
		name string
		cfg  core.Config
		want bool
	}{
		{name: "empty"},
		{name: "cookie", cfg: core.Config{CookieString: "UID=123; CID=abc"}, want: true},
		{name: "enabled openapi", cfg: core.Config{UseOpenAPI: true, OpenAppID: 1001, OpenAccessToken: "token"}, want: true},
		{name: "openapi refresh token only", cfg: core.Config{UseOpenAPI: true, OpenAppID: 1001, OpenRefreshToken: "refresh-token"}, want: true},
		{name: "disabled openapi", cfg: core.Config{OpenAccessToken: "token"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			flowpan := &Flowpan{config: test.cfg}
			if got := flowpan.Main115Configured(); got != test.want {
				t.Fatalf("configured=%t want=%t", got, test.want)
			}
		})
	}
}

func TestMain115SelfCheckUsesOpenAPIToken(t *testing.T) {
	now := time.Now()
	flowpan := &Flowpan{
		config: core.Config{
			UseOpenAPI:         true,
			OpenAppID:          1001,
			OpenAccessToken:    "token",
			OpenTokenUpdatedAt: now.Add(-time.Minute).Unix(),
		},
	}
	item := flowpan.selfCheckMain115(context.Background())
	if item.Status != "正常" || !item.Verified {
		t.Fatalf("status=%s verified=%t", item.Status, item.Verified)
	}
}

func TestOpenAccessTokenExpiresAt(t *testing.T) {
	updatedAt := time.Unix(2_000_000, 0)
	flowpan := &Flowpan{
		config: core.Config{
			UseOpenAPI:         true,
			OpenAppID:          1001,
			OpenAccessToken:    "token",
			OpenTokenUpdatedAt: updatedAt.Unix(),
		},
	}
	if got, want := flowpan.OpenAccessTokenExpiresAt(), updatedAt.Add(openAccessTokenRefreshBefore).Unix(); got != want {
		t.Fatalf("expires=%d want=%d", got, want)
	}
}
