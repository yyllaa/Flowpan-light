package service

import (
	"context"
	"testing"

	"flowpan/app/core"
)

func TestIncrementalDirectoryScanCoverage(t *testing.T) {
	for _, tc := range []struct {
		name, scanned, target string
		entry                 incrementalDirectoryCacheEntry
		want                  bool
	}{
		{"same directory", "/shows/A", "/shows/A", incrementalDirectoryCacheEntry{}, true},
		{"descendant", "/shows/A", "/shows/A/Season 1", incrementalDirectoryCacheEntry{recursive: true}, true},
		{"deep descendant", "/shows/A", "/shows/A/Season 1/extras", incrementalDirectoryCacheEntry{recursive: true}, true},
		{"root", "/", "/shows/A", incrementalDirectoryCacheEntry{recursive: true}, true},
		{"similar prefix", "/shows/A", "/shows/AB", incrementalDirectoryCacheEntry{recursive: true}, false},
		{"parent not covered", "/shows/A/Season 1", "/shows/A", incrementalDirectoryCacheEntry{recursive: true}, false},
		{"failed parent", "/shows/A", "/shows/A/Season 1", incrementalDirectoryCacheEntry{recursive: true, failed: true}, false},
		{"nonrecursive parent", "/shows/A", "/shows/A/Season 1", incrementalDirectoryCacheEntry{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := IncrementalSyncResult{directoryCache: map[string]incrementalDirectoryCacheEntry{tc.scanned: tc.entry}}
			_, got := r.cachedIncrementalDirectory(tc.target)
			if got != tc.want {
				t.Fatalf("coverage = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIncrementalCoveredDirectorySkipsRemoteResolution(t *testing.T) {
	// A nil receiver makes any attempt to resolve the remote target fail.
	var f *Flowpan
	r := IncrementalSyncResult{Generated: 50, directoryCache: map[string]incrementalDirectoryCacheEntry{
		"/shows/A": {recursive: true},
	}}
	for i := 0; i < 50; i++ {
		changed, err := f.syncIncrementalDirectory(context.Background(), core.Config{}, "/shows", "/shows/A/Season 1", "", &r)
		if err != nil || changed {
			t.Fatalf("covered scan: changed=%v err=%v", changed, err)
		}
	}
	if r.Generated != 50 || r.Reused != 0 || r.Failed != 0 {
		t.Fatalf("covered scans changed counters: %+v", r)
	}
}

func TestIncrementalFailedDirectoryStaysFailed(t *testing.T) {
	var f *Flowpan
	r := IncrementalSyncResult{directoryCache: map[string]incrementalDirectoryCacheEntry{
		"/shows/A":          {recursive: true},
		"/shows/A/Season 1": {failed: true},
	}}
	changed, err := f.syncIncrementalDirectory(context.Background(), core.Config{}, "/shows", "/shows/A/Season 1", "", &r)
	if err == nil || changed {
		t.Fatalf("failed scan: changed=%v err=%v", changed, err)
	}
	// A new sync result has no coverage inherited from an earlier run.
	next := IncrementalSyncResult{}
	if _, ok := next.cachedIncrementalDirectory("/shows/A/Season 1"); ok {
		t.Fatal("scan coverage leaked across runs")
	}
}
