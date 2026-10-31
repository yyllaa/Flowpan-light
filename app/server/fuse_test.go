package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFuseOptInDoesNotInitializeCloudWhenDisabled(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	s := &server{}
	stop, err := s.startFuse()
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if s.flowpan != nil {
		t.Fatal("default serve initialized FUSE cloud service")
	}
	file := filepath.Join(t.TempDir(), "fuse.json")
	if err := os.WriteFile(file, []byte(`{"enabled":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLOWPAN_FUSE_CONFIG", file)
	stop, err = s.startFuse()
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if s.flowpan != nil {
		t.Fatal("disabled FUSE initialized cloud service")
	}
	if err := os.WriteFile(file, []byte(`{"enabled":true,"unknown":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.startFuse(); err == nil {
		t.Fatal("invalid FUSE configuration ignored")
	}
}
