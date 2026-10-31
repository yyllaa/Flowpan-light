package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestMain115DiagnosticsUsesFreshOpenAPIWithoutCookie(t *testing.T) {
	flowpan := &Flowpan{
		config: core.Config{
			UseOpenAPI:         true,
			OpenAppID:          1001,
			OpenAccessToken:    "access-token",
			OpenTokenUpdatedAt: time.Now().Add(-time.Minute).Unix(),
		},
	}

	diag, err := flowpan.GetMain115LoginDiagnostics(context.Background(), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !diag.StatusVerified || !diag.Info.Configured || !diag.Info.Verified {
		t.Fatalf("unexpected diagnostics: %+v", diag)
	}
	if len(diag.Errors) != 0 {
		t.Fatalf("unexpected hard errors: %+v", diag.Errors)
	}
}

func TestLoginDiagnosticsWarningsDoNotBecomeHardErrors(t *testing.T) {
	var diag CloudLoginDiagnostics
	diag.addWarning("login_devices", errors.New("temporary"))

	if len(diag.Errors) != 0 {
		t.Fatalf("unexpected errors: %+v", diag.Errors)
	}
	if len(diag.Warnings) != 1 || diag.Warnings[0].Step != "login_devices" {
		t.Fatalf("unexpected warnings: %+v", diag.Warnings)
	}
}
