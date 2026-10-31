package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestRuntimeLogNoiseMergeAndExceptions(t *testing.T) {
	s := &server{runtimeLogFile: filepath.Join(t.TempDir(), "flowpan.log")}
	defer s.flushRuntimeLogNoise(true)
	for i := 0; i < 100; i++ {
		s.appendRuntimeLog("[fntv][play] request kind=stream method=GET pickcode=fixture range=%q ua=%q", fmt.Sprintf("bytes=%d-", i), "player fixture")
	}
	important := []string{
		"[115][direct] request source=cookie pickcode=fixture ua=player",
		"[115][direct] error source=cookie pickcode=fixture duration=2s err=timeout",
		"[fntv][resolve] success pickcode=fixture mode=main cache=miss layer=playback ua=player duration=2ms",
		"[fntv][resolve] success pickcode=fixture mode=main cache=stale layer=playback ua=player duration=2ms",
		"[fntv][resolve] success pickcode=fixture mode=main cache=hit layer=playback ua=player duration=2s",
	}
	for _, line := range important {
		s.appendRuntimeLog("%s", line)
		s.appendRuntimeLog("%s", line)
	}
	s.flushRuntimeLogNoise(false)
	b, err := os.ReadFile(s.runtimeLogFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if strings.Count(text, "[fntv][play]") != 2 || !strings.Contains(text, "merged=99") || !strings.Contains(text, `range="bytes=99-"`) {
		t.Fatal(text)
	}
	for _, line := range important {
		if strings.Count(text, localizeRuntimeLog(line)) != 2 {
			t.Fatal("important log dropped", line, text)
		}
	}
	t.Log("LOG_MERGE input=100 output=2 merged=99 actual_requests/errors/miss/stale/slow=all_retained")
}

func TestRuntimeLogNoiseIsolationAndBound(t *testing.T) {
	s := &server{runtimeLogFile: filepath.Join(t.TempDir(), "flowpan.log")}
	defer s.flushRuntimeLogNoise(true)
	lines := []string{
		`[fntv][redirect] status=302 pickcode=fixture method=GET cdn_host="cdn" url_hash=aaa expires=10 ua="A" duration=1ms`,
		`[fntv][redirect] status=302 pickcode=fixture method=GET cdn_host="cdn" url_hash=bbb expires=10 ua="A" duration=1ms`,
		`[fntv][redirect] status=302 pickcode=fixture method=GET cdn_host="cdn" url_hash=aaa expires=10 ua="B" duration=1ms`,
		`[115][direct] cache=hit source=redirect-cache pickcode=fixture ua=Flowpan-FUSE/1.0`,
		`[direct] probe bypass method=HEAD pickcode=fixture range="" ua="A" cloud_request=0`,
	}
	for _, line := range lines {
		if s.mergeRuntimeLog(line) {
			t.Fatal("first log hidden", line)
		}
	}
	if len(s.runtimeLogNoise.items) != len(lines) {
		t.Fatal("identities merged")
	}
	for i := 0; i < runtimeLogNoiseLimit+10; i++ {
		s.mergeRuntimeLog(fmt.Sprintf("[115][direct] cache=hit source=redirect-cache pickcode=file%d ua=FUSE", i))
	}
	if len(s.runtimeLogNoise.items) != runtimeLogNoiseLimit {
		t.Fatal("unbounded groups")
	}
}

func TestRuntimeLogNoiseConcurrentAndClear(t *testing.T) {
	s := &server{runtimeLogFile: filepath.Join(t.TempDir(), "flowpan.log")}
	defer s.flushRuntimeLogNoise(true)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				s.appendRuntimeLog("[115][direct] cache=hit source=redirect-cache pickcode=fixture ua=FUSE")
			}
		}()
	}
	wg.Wait()
	s.flushRuntimeLogNoise(false)
	b, _ := os.ReadFile(s.runtimeLogFile)
	if !strings.Contains(string(b), "merged=399") {
		t.Fatal(string(b))
	}
	s.appendRuntimeLog("[115][direct] cache=hit source=redirect-cache pickcode=fixture ua=FUSE")
	s.appendRuntimeLog("[115][direct] cache=hit source=redirect-cache pickcode=fixture ua=FUSE")
	if err := s.clearRuntimeLogs(); err != nil {
		t.Fatal(err)
	}
	s.flushRuntimeLogNoise(false)
	b, _ = os.ReadFile(s.runtimeLogFile)
	if len(b) != 0 {
		t.Fatal("cleared repeats reappeared", string(b))
	}
}
