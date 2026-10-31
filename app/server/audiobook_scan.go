package server

import (
	"context"
	"errors"
	"sync"

	"flowpan/app/audiobook"
)

const (
	audiobookScanPhaseIdle      = "idle"
	audiobookScanPhaseScanning  = "scanning"
	audiobookScanPhaseStopping  = "stopping"
	audiobookScanPhaseCompleted = "completed"
	audiobookScanPhaseCancelled = "cancelled"
	audiobookScanPhaseFailed    = "failed"
)

type audiobookScanner interface {
	Scan(context.Context, string, audiobook.ScanOptions) (audiobook.ScanRun, error)
}

var _ audiobookScanner = (*audiobook.Store)(nil)

type audiobookScanStatus struct {
	Running   bool               `json:"running"`
	Phase     string             `json:"phase"`
	Current   string             `json:"current,omitempty"`
	Processed int                `json:"processed"`
	Total     int                `json:"total"`
	LastError string             `json:"last_error,omitempty"`
	LatestRun *audiobook.ScanRun `json:"latest_run,omitempty"`
}

type audiobookScanManager struct {
	mu          sync.Mutex
	workers     sync.WaitGroup
	closed      bool
	cancel      context.CancelFunc
	status      audiobookScanStatus
	ffprobePath func() (string, bool)
}

func (m *audiobookScanManager) Start(ctx context.Context, root string, store audiobookScanner) bool {
	if store == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}

	m.mu.Lock()
	if m.closed || m.status.Running {
		m.mu.Unlock()
		return false
	}
	runCtx, cancel := context.WithCancel(ctx)
	latestRun := m.status.LatestRun
	m.workers.Add(1)
	m.cancel = cancel
	m.status = audiobookScanStatus{
		Running:   true,
		Phase:     audiobookScanPhaseScanning,
		Current:   root,
		LatestRun: latestRun,
	}
	m.mu.Unlock()

	go func() {
		defer m.workers.Done()
		options := audiobook.ScanOptions{Progress: func(processed, total int, current string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !m.status.Running || m.status.Phase != audiobookScanPhaseScanning {
				return
			}
			m.status.Processed = processed
			m.status.Total = total
			m.status.Current = current
		}}
		if m.ffprobePath != nil {
			if ffprobePath, ok := m.ffprobePath(); ok {
				options.FFprobePath = ffprobePath
			}
		}
		run, err := store.Scan(runCtx, root, options)
		cancel()

		m.mu.Lock()
		defer m.mu.Unlock()
		m.cancel = nil
		m.status.Running = false
		m.status.Current = ""
		m.status.Processed = run.FilesSeen
		m.status.Total = run.FilesSeen
		m.status.LatestRun = &run
		if err == nil {
			m.status.Phase = audiobookScanPhaseCompleted
			m.status.LastError = ""
			return
		}
		m.status.LastError = err.Error()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			m.status.Phase = audiobookScanPhaseCancelled
			return
		}
		m.status.Phase = audiobookScanPhaseFailed
	}()
	return true
}

func (m *audiobookScanManager) Stop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.status.Running || m.cancel == nil {
		return false
	}
	m.status.Phase = audiobookScanPhaseStopping
	m.cancel()
	return true
}

func (m *audiobookScanManager) Status() audiobookScanStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.status
	if status.Phase == "" {
		status.Phase = audiobookScanPhaseIdle
	}
	if status.LatestRun != nil {
		run := *status.LatestRun
		status.LatestRun = &run
	}
	return status
}

func (m *audiobookScanManager) Close() {
	m.mu.Lock()
	m.closed = true
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	m.workers.Wait()
}
