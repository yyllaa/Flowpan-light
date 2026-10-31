package server

import (
	"context"
	"sync"
	"time"
)

type serverRuntimeState struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newServerRuntimeState() serverRuntimeState {
	ctx, cancel := context.WithCancel(context.Background())
	return serverRuntimeState{ctx: ctx, cancel: cancel}
}

func (r *serverRuntimeState) context() context.Context {
	if r.ctx == nil {
		return context.Background()
	}
	return r.ctx
}

func (r *serverRuntimeState) goRun(run func(context.Context)) {
	ctx := r.context()
	r.wg.Go(func() { run(ctx) })
}

func (r *serverRuntimeState) stop() {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
}

type incrementalRuntimeState struct {
	incrementalMu          sync.Mutex
	autoIncrementalNextRun time.Time
	autoIncrementalMinutes int
}

type intervalScheduleState struct {
	mu      sync.Mutex
	nextRun time.Time
	minutes int
}

type pluginScheduleState struct {
	mu      sync.Mutex
	lastRun map[string]string
}
