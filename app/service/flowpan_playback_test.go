package service

import (
	"context"
	"testing"
)

func TestWarmMain115PlaybackConnectionSkipsWithoutLogin(t *testing.T) {
	flowpan := &Flowpan{}
	duration, configured, err := flowpan.WarmMain115PlaybackConnection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if configured {
		t.Fatal("expected main 115 playback warmup to be skipped without login")
	}
	if duration != 0 {
		t.Fatalf("unexpected warmup duration: %s", duration)
	}
}
