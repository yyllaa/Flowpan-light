package service

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestAppendOrganizeRunItemDefersTransientRedundantFailure(t *testing.T) {
	result := OrganizeRunResult{}
	appendOrganizeRunItem(&result, OrganizeRunItem{
		Name:    "整理目录",
		Kind:    "redundant",
		Status:  "deferred",
		Message: "冗余扫描超时，主整理结果已保留；下次整理时重试",
	})
	if result.Failed != 0 {
		t.Fatalf("deferred cleanup must not fail the main organize result: %+v", result)
	}
	if result.Deferred != 1 {
		t.Fatalf("deferred=%d, want 1", result.Deferred)
	}
	message := formatLinkTransferOrganizeResult(OrganizeRunResult{
		Scanned:  3,
		Moved:    1,
		Deferred: 1,
		Items: []OrganizeRunItem{{
			Name:    "整理目录",
			Status:  "deferred",
			Message: "冗余扫描超时，主整理结果已保留；下次整理时重试",
		}},
	})
	if !strings.Contains(message, "移动 1") || !strings.Contains(message, "待重试 1") {
		t.Fatalf("message=%q, want successful move plus deferred retry", message)
	}
}

func TestOrganizeRedundantScanDeferredOnlyForContextExpiry(t *testing.T) {
	if !organizeRedundantScanDeferred(context.DeadlineExceeded) {
		t.Fatal("deadline expiry must be deferred")
	}
	if !organizeRedundantScanDeferred(context.Canceled) {
		t.Fatal("cancellation must be deferred")
	}
	if organizeRedundantScanDeferred(errors.New("HTTP 500")) {
		t.Fatal("server errors must remain failures")
	}
}
