package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

func TestStrmEventNotifyTokenOK(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/strm/events/notify", nil)
	if strmEventNotifyTokenOK(req, "") {
		t.Fatal("empty configured token must not authorize requests")
	}
	req.Header.Set("Authorization", "Bearer event-secret")
	if !strmEventNotifyTokenOK(req, "event-secret") {
		t.Fatal("bearer token should authorize request")
	}
	if strmEventNotifyTokenOK(req, "wrong-secret") {
		t.Fatal("wrong bearer token should not authorize request")
	}
}

func TestHandleStrmEventNotifyAcceptsAndCoalesces(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{
		CookieFilePath:       paths.CookiesFile,
		Device:               core.DefaultDevice,
		APIWaitTime:          1,
		StrmMediaExts:        core.DefaultStrmExts,
		StrmRequestInterval:  1.5,
		StrmEventNotifyToken: "event-secret",
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths, strmNotifyRunning: true}
	body, _ := json.Marshal(strmEventNotifyRequest{Source: "moviepilot", Events: 40})
	req := httptest.NewRequest(http.MethodPost, "/api/strm/events/notify", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer event-secret")
	recorder := httptest.NewRecorder()

	s.handleStrmEventNotify(recorder, req)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	s.strmNotifyMu.Lock()
	pending := s.strmNotifyPending
	running := s.strmNotifyRunning
	s.strmNotifyMu.Unlock()
	if !pending || !running {
		t.Fatalf("notify queue state pending=%v running=%v", pending, running)
	}
}

func TestHandleStrmEventNotifyRejectsWrongToken(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{
		CookieFilePath:       paths.CookiesFile,
		Device:               core.DefaultDevice,
		APIWaitTime:          1,
		StrmMediaExts:        core.DefaultStrmExts,
		StrmRequestInterval:  1.5,
		StrmEventNotifyToken: "event-secret",
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths}
	req := httptest.NewRequest(http.MethodPost, "/api/strm/events/notify", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	recorder := httptest.NewRecorder()

	s.handleStrmEventNotify(recorder, req)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestStrmNotifyWorkerRetriesOrdinaryErrors(t *testing.T) {
	s := &server{
		runtimeLogFile:    filepath.Join(t.TempDir(), "flowpan.log"),
		strmNotifyPending: true,
		strmNotifyRunning: true,
	}
	calls := 0
	s.runStrmEventSyncQueueWith("http://127.0.0.1:8080", 4, noStrmNotifyRetryDelay, func(context.Context, string, bool) (service.IncrementalSyncResult, error) {
		calls++
		if calls < 3 {
			return service.IncrementalSyncResult{}, errors.New("temporary failure")
		}
		return service.IncrementalSyncResult{}, nil
	})

	if calls != 3 {
		t.Fatalf("worker calls=%d, want 3", calls)
	}
	assertStrmNotifyQueueState(t, s, false, false)
}

func TestStrmNotifyWorkerRetriesPartialFailures(t *testing.T) {
	s := &server{
		runtimeLogFile:    filepath.Join(t.TempDir(), "flowpan.log"),
		strmNotifyPending: true,
		strmNotifyRunning: true,
	}
	calls := 0
	s.runStrmEventSyncQueueWith("http://127.0.0.1:8080", 3, noStrmNotifyRetryDelay, func(context.Context, string, bool) (service.IncrementalSyncResult, error) {
		calls++
		if calls == 1 {
			return service.IncrementalSyncResult{Failed: 2}, nil
		}
		return service.IncrementalSyncResult{}, nil
	})

	if calls != 2 {
		t.Fatalf("worker calls=%d, want 2", calls)
	}
	assertStrmNotifyQueueState(t, s, false, false)
}

func TestStrmNotifyRetryStopsAtAttemptLimit(t *testing.T) {
	calls := 0
	_, err, attempts := runStrmNotifyWithRetry(3, noStrmNotifyRetryDelay, func() (service.IncrementalSyncResult, error) {
		calls++
		return service.IncrementalSyncResult{}, errors.New("still failing")
	}, nil)

	if err == nil {
		t.Fatal("expected final worker error")
	}
	if calls != 3 || attempts != 3 {
		t.Fatalf("calls=%d attempts=%d, want 3", calls, attempts)
	}
}

func TestStrmNotifyFailureKeepsPendingSignal(t *testing.T) {
	s := &server{strmNotifyRunning: true}
	if !s.parkStrmNotifyAfterFailure() {
		t.Fatal("worker should stop when no newer notification is pending")
	}
	assertStrmNotifyQueueState(t, s, true, false)

	s = &server{strmNotifyPending: true, strmNotifyRunning: true}
	if s.parkStrmNotifyAfterFailure() {
		t.Fatal("worker should continue when a newer notification is pending")
	}
	assertStrmNotifyQueueState(t, s, true, true)
}

func TestStrm115WriteTasksAreMutuallyExclusive(t *testing.T) {
	for _, owner := range strm115WriteTasks {
		t.Run(owner, func(t *testing.T) {
			s := &server{}
			if !s.beginStrmTask(owner) {
				t.Fatalf("failed to start owner task %q", owner)
			}
			for _, contender := range strm115WriteTasks {
				if s.beginStrmTask(contender) {
					s.endStrmTask(contender)
					t.Fatalf("task %q started while %q was running", contender, owner)
				}
			}
			s.endStrmTask(owner)
		})
	}
}

func TestIncrementalConflictReturnsWithoutWaiting(t *testing.T) {
	s := &server{}
	if !s.beginStrmTask(strmTask115Generate) {
		t.Fatal("failed to start full sync task")
	}
	defer s.endStrmTask(strmTask115Generate)

	started := time.Now()
	_, err := s.runIncrementalSync(context.Background(), "http://127.0.0.1:8080", false)
	if !errors.Is(err, errIncrementalSyncRunning) {
		t.Fatalf("error=%v, want errIncrementalSyncRunning", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("incremental conflict waited %s", elapsed)
	}
}

func noStrmNotifyRetryDelay(int) time.Duration {
	return 0
}

func assertStrmNotifyQueueState(t *testing.T, s *server, pending bool, running bool) {
	t.Helper()
	s.strmNotifyMu.Lock()
	defer s.strmNotifyMu.Unlock()
	if s.strmNotifyPending != pending || s.strmNotifyRunning != running {
		t.Fatalf("notify queue state pending=%v running=%v, want pending=%v running=%v", s.strmNotifyPending, s.strmNotifyRunning, pending, running)
	}
}
