package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"flowpan/app/p115"
)

func TestSummarizeOffline115QuotaFromDetailedPackage(t *testing.T) {
	summary := summarizeOffline115Quota(map[string]any{
		"state": true,
		"data": map[string]any{
			"quota_package": map[string]any{
				"total_count": 1000,
				"used_count":  250,
			},
		},
	})

	if summary.Total != 1000 || summary.Used != 250 || summary.Remaining != 750 {
		t.Fatalf("summary=%+v", summary)
	}
	if summary.Text != "剩余 750 / 1000，已用 250" {
		t.Fatalf("text=%q", summary.Text)
	}
}

func TestSummarizeOffline115QuotaFromRemainingOnly(t *testing.T) {
	summary := summarizeOffline115Quota(map[string]any{
		"state": true,
		"data": map[string]any{
			"month_total": 500,
			"remain":      120,
		},
	})

	if summary.Total != 500 || summary.Used != 380 || summary.Remaining != 120 {
		t.Fatalf("summary=%+v", summary)
	}
}

func TestSummarizeOffline115QuotaIgnoresBareCount(t *testing.T) {
	summary := summarizeOffline115Quota(map[string]any{
		"state": true,
		"count": 30,
	})

	if summary.Total != 0 || summary.Used != 0 || summary.Remaining != 0 || summary.Text != "" {
		t.Fatalf("summary=%+v", summary)
	}
}

func TestIsContextCanceledError(t *testing.T) {
	if !isContextCanceledError(context.Canceled) {
		t.Fatal("expected context.Canceled to be recognized")
	}
	if !isContextCanceledError(errors.New(`Get "https://clouddownload.115.com/": context canceled`)) {
		t.Fatal("expected wrapped HTTP context canceled text to be recognized")
	}
	if isContextCanceledError(context.DeadlineExceeded) {
		t.Fatal("deadline exceeded should remain visible")
	}
}

func TestGet115OfflineQuotaSkipsCanceledLog(t *testing.T) {
	client, err := p115.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{client: client}
	var logs []string
	flowpan.SetLogger(func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = flowpan.Get115OfflineQuota(ctx)
	if !isContextCanceledError(err) {
		t.Fatalf("expected context canceled error, got %v", err)
	}
	for _, line := range logs {
		if strings.Contains(line, "quota failed") {
			t.Fatalf("canceled quota refresh should not be logged as failure: %q", line)
		}
	}
}
