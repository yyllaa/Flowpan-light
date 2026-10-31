package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"flowpan/app/p115"
)

func TestRecycleCleanWebErrorExplainsCode99(t *testing.T) {
	cases := []error{
		&p115.APIError{Code: 99},
		&p115.APIError{Message: "错误99"},
		errors.New("错误99"),
	}
	for _, tc := range cases {
		err := recycleCleanWebError(recycleAccountSub115, tc)
		text := err.Error()
		if !strings.Contains(text, "小号安全密钥错误或未配置") || !strings.Contains(text, "code=99") {
			t.Fatalf("unexpected error: %s", text)
		}
	}
}

func TestScheduleCronValidationAndLegacyMigration(t *testing.T) {
	if got := NormalizeScheduleCron("08:00", "0 1 1 * * *"); got != "0 0 8 * * *" {
		t.Fatalf("legacy time migrated to %q", got)
	}
	if err := ValidateScheduleCron("0 0 8 * * *"); err != nil {
		t.Fatalf("valid cron rejected: %v", err)
	}
	if err := ValidateScheduleCron("08:00"); err == nil {
		t.Fatalf("time-only schedule should not be accepted as cron")
	}
	if got := normalizeScheduleCronInput("08:00", "0 1 1 * * *"); got != "08:00" {
		t.Fatalf("cron input should not auto-convert time-only value, got %q", got)
	}
	if err := ValidateScheduleCron("30 0 8 * * *"); err == nil {
		t.Fatalf("non-zero seconds should not be accepted")
	}
	at := time.Date(2026, 7, 11, 8, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	if !ScheduleCronMatches("0 0 8 * * *", at) {
		t.Fatalf("cron should match at 08:00")
	}
	if ScheduleCronMatches("0 5 8 * * *", at) {
		t.Fatalf("cron should not match at 08:00")
	}
}
