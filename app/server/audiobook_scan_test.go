package server

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/audiobook"
)

type fakeAudiobookScanner func(context.Context, string, audiobook.ScanOptions) (audiobook.ScanRun, error)

func (f fakeAudiobookScanner) Scan(ctx context.Context, root string, options audiobook.ScanOptions) (audiobook.ScanRun, error) {
	return f(ctx, root, options)
}

func TestAudiobookScanManagerRejectsDuplicateStart(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	store := fakeAudiobookScanner(func(context.Context, string, audiobook.ScanOptions) (audiobook.ScanRun, error) {
		calls.Add(1)
		close(started)
		<-release
		return audiobook.ScanRun{ID: "first", FilesSeen: 2}, nil
	})

	var manager audiobookScanManager
	if !manager.Start(context.Background(), "library", store) {
		t.Fatal("first start was rejected")
	}
	<-started
	if manager.Start(context.Background(), "library", store) {
		t.Fatal("duplicate start was accepted")
	}
	close(release)
	waitAudiobookScanStopped(t, &manager)
	if got := calls.Load(); got != 1 {
		t.Fatalf("scan calls = %d, want 1", got)
	}
}

func TestAudiobookScanManagerStopCancelsScan(t *testing.T) {
	started := make(chan struct{})
	store := fakeAudiobookScanner(func(ctx context.Context, root string, _ audiobook.ScanOptions) (audiobook.ScanRun, error) {
		close(started)
		<-ctx.Done()
		return audiobook.ScanRun{ID: "cancelled", RootPath: root, FilesSeen: 3}, ctx.Err()
	})

	var manager audiobookScanManager
	if !manager.Start(context.Background(), "library", store) {
		t.Fatal("start was rejected")
	}
	<-started
	if !manager.Stop() {
		t.Fatal("stop did not cancel the running scan")
	}
	status := waitAudiobookScanStopped(t, &manager)
	if status.Phase != audiobookScanPhaseCancelled {
		t.Fatalf("phase = %q, want %q", status.Phase, audiobookScanPhaseCancelled)
	}
	if status.LastError != context.Canceled.Error() {
		t.Fatalf("last error = %q, want %q", status.LastError, context.Canceled)
	}
	if status.LatestRun == nil || status.LatestRun.ID != "cancelled" {
		t.Fatalf("latest run = %+v", status.LatestRun)
	}
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	if !json.Valid(data) {
		t.Fatalf("invalid status JSON: %s", data)
	}
}

func TestAudiobookScanManagerRecordsCompletedRun(t *testing.T) {
	store := fakeAudiobookScanner(func(_ context.Context, root string, options audiobook.ScanOptions) (audiobook.ScanRun, error) {
		if options.FFprobePath != "" || options.SkipProbe || options.Progress == nil {
			t.Fatalf("scan options = %+v", options)
		}
		return audiobook.ScanRun{ID: "completed", RootPath: root, Status: "completed", FilesSeen: 7}, nil
	})

	var manager audiobookScanManager
	if !manager.Start(context.Background(), "library", store) {
		t.Fatal("start was rejected")
	}
	status := waitAudiobookScanStopped(t, &manager)
	if status.Phase != audiobookScanPhaseCompleted || status.Current != "" {
		t.Fatalf("completed status = %+v", status)
	}
	if status.Processed != 7 || status.Total != 7 {
		t.Fatalf("progress = %d/%d, want 7/7", status.Processed, status.Total)
	}
	if status.LastError != "" || status.LatestRun == nil || status.LatestRun.ID != "completed" {
		t.Fatalf("completed status = %+v", status)
	}
}

func TestAudiobookScanManagerUsesManagedFFprobe(t *testing.T) {
	const managedFFprobe = "/config/runtime/ffmpeg/bin/ffprobe"
	store := fakeAudiobookScanner(func(_ context.Context, root string, options audiobook.ScanOptions) (audiobook.ScanRun, error) {
		if options.FFprobePath != managedFFprobe {
			t.Fatalf("FFprobePath = %q, want %q", options.FFprobePath, managedFFprobe)
		}
		return audiobook.ScanRun{ID: "managed-ffprobe", RootPath: root, Status: "completed"}, nil
	})

	manager := audiobookScanManager{ffprobePath: func() (string, bool) {
		return managedFFprobe, true
	}}
	if !manager.Start(context.Background(), "library", store) {
		t.Fatal("start was rejected")
	}
	status := waitAudiobookScanStopped(t, &manager)
	if status.Phase != audiobookScanPhaseCompleted {
		t.Fatalf("completed status = %+v", status)
	}
}

func TestAudiobookScanManagerReportsProgress(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	store := fakeAudiobookScanner(func(_ context.Context, root string, options audiobook.ScanOptions) (audiobook.ScanRun, error) {
		options.Progress(3, 10, "Book/0003.m4b")
		close(started)
		<-release
		return audiobook.ScanRun{ID: "progress", RootPath: root, Status: "completed", FilesSeen: 10}, nil
	})

	var manager audiobookScanManager
	if !manager.Start(context.Background(), "library", store) {
		t.Fatal("start was rejected")
	}
	<-started
	status := manager.Status()
	if status.Processed != 3 || status.Total != 10 || status.Current != "Book/0003.m4b" {
		t.Fatalf("progress status = %+v", status)
	}
	close(release)
	waitAudiobookScanStopped(t, &manager)
}

func waitAudiobookScanStopped(t *testing.T, manager *audiobookScanManager) audiobookScanStatus {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		status := manager.Status()
		if !status.Running {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan did not stop: %+v", status)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAudiobookCloseWaitsForScanner(t *testing.T) {
	started := make(chan struct{})
	finished := make(chan struct{})
	store := fakeAudiobookScanner(func(ctx context.Context, _ string, _ audiobook.ScanOptions) (audiobook.ScanRun, error) {
		close(started)
		<-ctx.Done()
		close(finished)
		return audiobook.ScanRun{}, ctx.Err()
	})
	var manager audiobookScanManager
	if !manager.Start(context.Background(), "fixture", store) {
		t.Fatal("start")
	}
	<-started
	manager.Close()
	select {
	case <-finished:
	default:
		t.Fatal("Close returned before scan finished")
	}
	if manager.Start(context.Background(), "fixture", store) {
		t.Fatal("closed scanner restarted")
	}
}
