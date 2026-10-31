package server

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

const runtimeLogNoiseLimit = 2048

type runtimeLogNoise struct {
	mu     sync.Mutex
	items  map[string]*runtimeLogRepeat
	timer  *time.Timer
	closed bool
}

type runtimeLogRepeat struct {
	line        string
	count       int
	maxDuration time.Duration
}

// Only known successful hot-path messages are eligible. Errors, real outbound
// requests, cache misses/stale fallback and slow resolutions always remain.
var runtimeLogVariable = regexp.MustCompile(`\b(range|duration)=("(?:\\.|[^"\\])*"|\S*)`)
var runtimeLogDuration = regexp.MustCompile(`\bduration=(\S+)`)

func runtimeLogNoiseKey(line string) (string, time.Duration) {
	eligible := strings.HasPrefix(line, "[115][direct] cache=hit ") ||
		strings.HasPrefix(line, "[fntv][play] request ") ||
		strings.HasPrefix(line, "[fntv][redirect] status=302 ") ||
		strings.HasPrefix(line, "[direct] probe bypass ") ||
		((strings.HasPrefix(line, "[fntv][resolve] success ") || strings.HasPrefix(line, "[direct][resolve] success ")) &&
			(strings.Contains(line, " cache=hit ") || strings.Contains(line, " cache=shared ")))
	if !eligible || len(line) > 4096 {
		return "", 0
	}
	var elapsed time.Duration
	if match := runtimeLogDuration.FindStringSubmatch(line); len(match) == 2 {
		var err error
		elapsed, err = time.ParseDuration(match[1])
		if err != nil || elapsed >= time.Second {
			return "", 0
		}
	}
	// Range changes are normal playback, not a new event. UA, method, pickcode,
	// cache layer/mode and redirect URL hash stay in the key.
	return runtimeLogVariable.ReplaceAllString(line, "$1=*"), elapsed
}

func (s *server) mergeRuntimeLog(line string) bool {
	key, elapsed := runtimeLogNoiseKey(line)
	if key == "" {
		return false
	}
	n := &s.runtimeLogNoise
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return false
	}
	if item := n.items[key]; item != nil {
		item.count++
		item.line = line
		if elapsed > item.maxDuration {
			item.maxDuration = elapsed
		}
		return true
	}
	if len(n.items) >= runtimeLogNoiseLimit {
		return false
	}
	if n.items == nil {
		n.items = make(map[string]*runtimeLogRepeat)
	}
	n.items[key] = &runtimeLogRepeat{line: line, maxDuration: elapsed}
	if n.timer == nil {
		n.timer = time.AfterFunc(runtimeLogThrottleWindow, func() { s.flushRuntimeLogNoise(false) })
	}
	return false
}

func (s *server) flushRuntimeLogNoise(close bool) {
	n := &s.runtimeLogNoise
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	if close {
		n.closed = true
	}
	for _, item := range n.items {
		if item.count > 0 {
			s.writeRuntimeLog(fmt.Sprintf("%s merged=%d window=30s peak_ms=%d", item.line, item.count, item.maxDuration.Milliseconds()))
		}
	}
	n.items = nil
}

func (s *server) resetRuntimeLogNoise() {
	n := &s.runtimeLogNoise
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	n.items = nil
}
