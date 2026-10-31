package server

import (
	"context"
	"os"
	"reflect"
	"testing"

	"flowpan/app/service"
)

func TestPonytailLoggerInitializedAndReused(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	first, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	var previous int
	for range 3 {
		f, err := s.flowpanService()
		if err != nil {
			t.Fatal(err)
		}
		if f != first || reflect.ValueOf(f).Elem().FieldByName("logf").IsNil() {
			t.Fatal("service/logger not initialized or not reused")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := f.Parse115OfflineTorrent(ctx, service.Offline115TorrentOptions{}); err == nil {
			t.Fatal("expected fixture validation error")
		}
		data, err := os.ReadFile(s.runtimeLogFile)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) <= previous {
			t.Fatal("service no longer writes runtime logs")
		}
		previous = len(data)
	}
}
