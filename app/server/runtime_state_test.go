package server

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestServerCloseCancelsAndWaitsForRuntime(t *testing.T) {
	s := &server{runtime: newServerRuntimeState()}
	canceled := make(chan struct{})
	release := make(chan struct{})
	s.runtime.goRun(func(ctx context.Context) {
		<-ctx.Done()
		close(canceled)
		<-release
	})

	closed := make(chan struct{})
	go func() {
		s.close()
		close(closed)
	}()

	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("server close did not cancel the root context")
	}
	select {
	case <-closed:
		t.Fatal("server close returned before the background task stopped")
	default:
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("server close did not finish after the background task stopped")
	}
	if !errors.Is(s.runtime.context().Err(), context.Canceled) {
		t.Fatalf("root context error = %v, want context canceled", s.runtime.context().Err())
	}
}
