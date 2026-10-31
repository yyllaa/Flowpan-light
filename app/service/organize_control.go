package service

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"time"
)

type OrganizeTaskStatus struct {
	Provider      string `json:"provider"`
	Running       bool   `json:"running"`
	StopRequested bool   `json:"stop_requested"`
	StartedAt     string `json:"started_at,omitempty"`
}

type organizeTaskState struct {
	running       bool
	stopRequested bool
	startedAt     time.Time
}

var organizeTaskControl = struct {
	sync.Mutex
	byProvider map[string]*organizeTaskState
}{
	byProvider: map[string]*organizeTaskState{},
}

func normalizeOrganizeProvider(provider string) string {
	return "115"
}

func beginOrganizeTask(provider string) error {
	provider = normalizeOrganizeProvider(provider)
	organizeTaskControl.Lock()
	defer organizeTaskControl.Unlock()
	state := organizeTaskControl.byProvider[provider]
	if state != nil && state.running {
		return errors.New("整理任务正在运行")
	}
	organizeTaskControl.byProvider[provider] = &organizeTaskState{
		running:   true,
		startedAt: time.Now(),
	}
	return nil
}

func endOrganizeTask(provider string) {
	provider = normalizeOrganizeProvider(provider)
	organizeTaskControl.Lock()
	defer organizeTaskControl.Unlock()
	state := organizeTaskControl.byProvider[provider]
	if state == nil {
		return
	}
	state.running = false
	state.stopRequested = false
}

func requestOrganizeStop(provider string) bool {
	provider = normalizeOrganizeProvider(provider)
	organizeTaskControl.Lock()
	defer organizeTaskControl.Unlock()
	state := organizeTaskControl.byProvider[provider]
	if state == nil || !state.running {
		return false
	}
	state.stopRequested = true
	return true
}

func organizeStopRequested(provider string) bool {
	provider = normalizeOrganizeProvider(provider)
	organizeTaskControl.Lock()
	defer organizeTaskControl.Unlock()
	state := organizeTaskControl.byProvider[provider]
	return state != nil && state.running && state.stopRequested
}

func organizeTaskStatus(provider string) OrganizeTaskStatus {
	provider = normalizeOrganizeProvider(provider)
	organizeTaskControl.Lock()
	defer organizeTaskControl.Unlock()
	status := OrganizeTaskStatus{Provider: provider}
	state := organizeTaskControl.byProvider[provider]
	if state == nil {
		return status
	}
	status.Running = state.running
	status.StopRequested = state.stopRequested
	if !state.startedAt.IsZero() {
		status.StartedAt = state.startedAt.Format(time.DateTime)
	}
	return status
}

func (f *Flowpan) RequestOrganizeStop(provider string) OrganizeTaskStatus {
	requestOrganizeStop(provider)
	return organizeTaskStatus(provider)
}

func (f *Flowpan) OrganizeTaskStatus(provider string) OrganizeTaskStatus {
	return organizeTaskStatus(provider)
}

func organizePauseBetweenGroups(ctx context.Context, provider string, groupIndex int, totalGroups int, logf func(string, ...any)) {
	provider = normalizeOrganizeProvider(provider)
	if groupIndex >= totalGroups-1 || organizeStopRequested(provider) {
		return
	}
	delay := time.Duration(1+rand.Intn(3)) * time.Second
	if logf != nil {
		logf("[organize][%s] pause before next group duration=%s", provider, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
