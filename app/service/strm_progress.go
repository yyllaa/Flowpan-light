package service

import (
	"fmt"
	"time"
)

type strmProgressReporter struct {
	flowpan      *Flowpan
	tag          string
	every        int
	minInterval  time.Duration
	lastLoggedAt time.Time
	lastCount    int
}

func newStrmProgressReporter(flowpan *Flowpan, tag string, every int, minInterval time.Duration) *strmProgressReporter {
	if every <= 0 {
		every = 1
	}
	if minInterval <= 0 {
		minInterval = 2 * time.Second
	}
	return &strmProgressReporter{
		flowpan:     flowpan,
		tag:         tag,
		every:       every,
		minInterval: minInterval,
	}
}

func (r *strmProgressReporter) MaybeLog(processed int, format string, args ...any) {
	if r == nil || r.flowpan == nil || processed <= 0 {
		return
	}
	now := time.Now()
	if processed-r.lastCount < r.every && !r.lastLoggedAt.IsZero() && now.Sub(r.lastLoggedAt) < r.minInterval {
		return
	}
	r.lastCount = processed
	r.lastLoggedAt = now
	r.flowpan.log("[%s] 实时进度 %s", r.tag, fmt.Sprintf(format, args...))
}

func (r *strmProgressReporter) Log(format string, args ...any) {
	if r == nil || r.flowpan == nil {
		return
	}
	r.lastLoggedAt = time.Now()
	r.flowpan.log("[%s] %s", r.tag, fmt.Sprintf(format, args...))
}
