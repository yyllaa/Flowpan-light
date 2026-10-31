package audiobook

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSTRMPointerValidation(t *testing.T) {
	for _, value := range []string{"", "file:///secret.mp3", "ftp://example/a", "https://a/x\nhttps://a/y", "https://user:pass@example/a", "http:///x", strings.Repeat("x", 17000)} {
		if _, err := ReadSTRM(strings.NewReader(value)); err == nil {
			t.Fatalf("accepted invalid pointer %q", value[:min(len(value), 50)])
		}
	}
	got, err := ReadSTRM(strings.NewReader("\ufeffhttps://example.test/audio.m4b?x=1\r\n"))
	if err != nil || got != "https://example.test/audio.m4b?x=1" {
		t.Fatalf("got %q %v", got, err)
	}
}

func TestSTRMIncrementalReusesLocalFingerprint(t *testing.T) {
	s := openTestStore(t)
	root := t.TempDir()
	path := filepath.Join(root, "Book", "01.strm")
	writeTestFile(t, path, "https://example.test/a.mp3")
	probes := 0
	s.probe = func(_ context.Context, _, p string) (fileMetadata, error) {
		probes++
		if !IsSTRM(p) {
			t.Fatal(p)
		}
		return fileMetadata{Title: "Chapter", DurationMS: 120000, Codec: "mp3"}, nil
	}
	options := ScanOptions{FFprobePath: "fixture"}
	first, err := s.Scan(context.Background(), root, options)
	if err != nil || first.AddedTracks != 1 || probes != 1 {
		t.Fatalf("first %+v probes=%d err=%v", first, probes, err)
	}
	second, err := s.Scan(context.Background(), root, options)
	if err != nil || second.UnchangedTracks != 1 || probes != 1 {
		t.Fatalf("second %+v probes=%d err=%v", second, probes, err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(context.Background(), root, options); err != nil || probes != 1 {
		t.Fatalf("touch probes=%d err=%v", probes, err)
	}
	newPath := filepath.Join(root, "Book", "renamed.strm")
	if err := os.Rename(path, newPath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(context.Background(), root, options); err != nil || probes != 1 {
		t.Fatalf("rename probes=%d err=%v", probes, err)
	}
	info, _ := os.Stat(newPath)
	writeTestFile(t, newPath, "https://example.test/b.mp3")
	_ = os.Chtimes(newPath, info.ModTime(), info.ModTime())
	if _, err := s.Scan(context.Background(), root, options); err != nil || probes != 2 {
		t.Fatalf("changed pointer probes=%d err=%v", probes, err)
	}
	books, _ := s.ListBooks(context.Background(), BookListOptions{Limit: 10})
	id := books.Items[0].ID
	s.probe = func(context.Context, string, string) (fileMetadata, error) {
		return fileMetadata{}, fmt.Errorf("source offline")
	}
	writeTestFile(t, newPath, "https://example.test/c.mp3")
	if _, err := s.Scan(context.Background(), root, options); err == nil {
		t.Fatal("probe failure reported as successful scan")
	}
	tracks, _ := s.ListTracks(context.Background(), id, TrackListOptions{Limit: 10})
	if len(tracks.Items) != 1 || tracks.Items[0].DurationMS != 120000 {
		t.Fatalf("lost previous snapshot: %+v", tracks)
	}
	t.Log("first_probe=1 unchanged_probe=0 touch_probe=0 rename_probe=0 changed_probe=1 failed_scan=preserved")
}

func TestSTRMContainerMIME(t *testing.T) {
	for format, want := range map[string]string{"aac": "audio/aac", "mov,mp4,m4a,3gp,3g2,mj2": "audio/mp4", "flac": "audio/flac", "wav": "audio/wav"} {
		if got := audioFormatMIME(format); got != want {
			t.Fatalf("format=%s got=%s want=%s", format, got, want)
		}
	}
}
