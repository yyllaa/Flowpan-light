package pluginjobs

import (
	"context"
	"flowpan/app/pluginapi"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitStatus(t *testing.T, q *Queue, id, status string) Job {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		j, e := q.Get(context.Background(), id)
		if e == nil && j.Status == status {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	j, _ := q.Get(context.Background(), id)
	t.Fatalf("wanted %s, got %+v", status, j)
	return Job{}
}
func TestDisconnectConcurrencyDedupeAndHistoryClear(t *testing.T) {
	gate := make(chan struct{})
	var active, max int32
	var mu sync.Mutex
	seen := map[string]bool{}
	serialViolation := false
	q, e := Open(context.Background(), filepath.Join(t.TempDir(), "plugin_tasks.db"), func(ctx context.Context, r pluginapi.Request) (pluginapi.Result, error) {
		n := atomic.AddInt32(&active, 1)
		for old := atomic.LoadInt32(&max); n > old && !atomic.CompareAndSwapInt32(&max, old, n); old = atomic.LoadInt32(&max) {
		}
		mu.Lock()
		if seen[r.PluginID] {
			serialViolation = true
		}
		seen[r.PluginID] = true
		mu.Unlock()
		defer func() { mu.Lock(); delete(seen, r.PluginID); mu.Unlock(); atomic.AddInt32(&active, -1) }()
		select {
		case <-gate:
		case <-ctx.Done():
			return pluginapi.Result{}, ctx.Err()
		}
		return pluginapi.Result{Message: "continued after disconnect"}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	ctx, cancel := context.WithCancel(context.Background())
	first, e := q.Submit(ctx, pluginapi.Request{PluginID: "same", ActionID: "run"}, pluginapi.Action{Label: "run", Kind: "run"}, "event:stable")
	if e != nil {
		t.Fatal(e)
	}
	cancel()
	duplicate, e := q.Submit(context.Background(), first.Request, first.Action, "event:stable")
	if e != nil || duplicate.ID != first.ID {
		t.Fatalf("dedupe %v %+v", e, duplicate)
	}
	for j := 0; j < 5; j++ {
		id := fmt.Sprint(j)
		if j == 0 {
			id = "same"
		}
		if _, e = q.Submit(context.Background(), pluginapi.Request{PluginID: id}, pluginapi.Action{Kind: "run"}, ""); e != nil {
			t.Fatal(e)
		}
	}
	waitStatus(t, q, first.ID, "running")
	time.Sleep(250 * time.Millisecond)
	if atomic.LoadInt32(&max) != 3 {
		t.Fatalf("global concurrency=%d", max)
	}
	close(gate)
	waitStatus(t, q, first.ID, "success")
	if serialViolation {
		t.Fatal("same plugin overlapped")
	}
	if e = q.Clear(context.Background(), ""); e != nil {
		t.Fatal(e)
	}
	again, e := q.Submit(context.Background(), first.Request, first.Action, "event:stable")
	if e != nil || again.ID != first.ID {
		t.Fatalf("clearing history replayed trigger: %+v %v", again, e)
	}
}
func TestRestartRecoversReadOnlyAndNeverReplaysUnknownWrites(t *testing.T) {
	for _, probe := range []bool{true, false} {
		t.Run(fmt.Sprint(probe), func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "plugin_tasks.db")
			q, e := Open(context.Background(), file, func(ctx context.Context, r pluginapi.Request) (pluginapi.Result, error) {
				<-ctx.Done()
				return pluginapi.Result{}, ctx.Err()
			})
			if e != nil {
				t.Fatal(e)
			}
			kind := "run"
			if probe {
				kind = "probe"
			}
			job, e := q.Submit(context.Background(), pluginapi.Request{PluginID: "restart", Config: map[string]any{"account": "fixed"}}, pluginapi.Action{Kind: kind, Idempotent: true, Cancellable: true}, "")
			if e != nil {
				t.Fatal(e)
			}
			waitStatus(t, q, job.ID, "running")
			q.Close()
			var calls int32
			q, e = Open(context.Background(), file, func(ctx context.Context, r pluginapi.Request) (pluginapi.Result, error) {
				atomic.AddInt32(&calls, 1)
				if r.Config["account"] != "fixed" {
					t.Error("input changed")
				}
				return pluginapi.Result{Message: "recovered"}, nil
			})
			if e != nil {
				t.Fatal(e)
			}
			defer q.Close()
			if probe {
				j := waitStatus(t, q, job.ID, "success")
				if j.Attempt != 2 || calls != 1 {
					t.Fatal(j, calls)
				}
			} else {
				j := waitStatus(t, q, job.ID, "attention")
				if calls != 0 {
					t.Fatal("write replayed")
				}
				retry, e := q.Retry(context.Background(), j.ID)
				if e != nil {
					t.Fatal(e)
				}
				waitStatus(t, q, retry.ID, "success")
				if calls != 1 || retry.ParentID != j.ID {
					t.Fatal("retry lost lineage")
				}
			}
		})
	}
}
func TestCancelProgressAndLifecycleExclusion(t *testing.T) {
	q, e := Open(context.Background(), filepath.Join(t.TempDir(), "plugin_tasks.db"), func(ctx context.Context, r pluginapi.Request) (pluginapi.Result, error) {
		if e := pluginapi.ReportProgress(ctx, pluginapi.Progress{Done: 2, Total: 8}); e != nil {
			return pluginapi.Result{}, e
		}
		<-ctx.Done()
		return pluginapi.Result{}, ctx.Err()
	})
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	job, e := q.Submit(context.Background(), pluginapi.Request{PluginID: "test"}, pluginapi.Action{Kind: "probe", Cancellable: true}, "")
	if e != nil {
		t.Fatal(e)
	}
	waitStatus(t, q, job.ID, "running")
	if e = q.Pause("test", func() error { return nil }); e == nil {
		t.Fatal("upgrade overlapped running job")
	}
	time.Sleep(30 * time.Millisecond)
	if e = q.Cancel(context.Background(), job.ID); e != nil {
		t.Fatal(e)
	}
	j := waitStatus(t, q, job.ID, "cancelled")
	if j.Progress.Percent != 25 {
		t.Fatal(j.Progress)
	}
}

func TestStopPluginCancelsReadAndQueuedButLetsWriteFinish(t *testing.T) {
	ctx := context.Background()
	gate := make(chan struct{})
	q, e := Open(ctx, filepath.Join(t.TempDir(), "jobs.db"), func(ctx context.Context, r pluginapi.Request) (pluginapi.Result, error) {
		if r.PluginID == "read" {
			<-ctx.Done()
			return pluginapi.Result{}, ctx.Err()
		}
		select {
		case <-gate:
			return pluginapi.Result{Message: "write finished"}, nil
		case <-ctx.Done():
			return pluginapi.Result{}, ctx.Err()
		}
	})
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	read, _ := q.Submit(ctx, pluginapi.Request{PluginID: "read"}, pluginapi.Action{Kind: "probe", Cancellable: true}, "")
	write, _ := q.Submit(ctx, pluginapi.Request{PluginID: "write"}, pluginapi.Action{Kind: "run"}, "")
	queued, _ := q.Submit(ctx, pluginapi.Request{PluginID: "write"}, pluginapi.Action{Kind: "run"}, "")
	waitStatus(t, q, read.ID, "running")
	waitStatus(t, q, write.ID, "running")
	if e = q.StopPlugin(ctx, "read", func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	if e = q.StopPlugin(ctx, "write", func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, q, read.ID, "cancelled")
	waitStatus(t, q, queued.ID, "cancelled")
	if j, _ := q.Get(ctx, write.ID); j.Status != "running" {
		t.Fatal("in-flight write interrupted", j)
	}
	close(gate)
	waitStatus(t, q, write.ID, "success")
	t.Log("STOP cancellable=cancelled queued=cancelled in-flight-write=finished PASS")
}
