package server

import (
	"context"
	"crypto/sha1"
	"errors"
	"flowpan/app/p115"
	"flowpan/app/service"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type moveAccountFixture struct {
	pages        map[int64][]service.MP115ItemResult
	current      bool
	failReceive  bool
	failDelete   bool
	received     bool
	deletes      int
	afterReceive func()
}

func (a *moveAccountFixture) Current() bool { return a.current }
func (a *moveAccountFixture) List(_ context.Context, cid int64, off, limit int, _ string, _ bool, _ string) (service.MP115StoragePageResult, error) {
	items := a.pages[cid]
	if off >= len(items) {
		items = nil
	}
	return service.MP115StoragePageResult{Items: items, Total: len(a.pages[cid])}, nil
}
func (a *moveAccountFixture) Action(_ context.Context, action string, _ []int64, _ int64, _ string) error {
	if action != "delete" {
		return errors.New("unexpected action")
	}
	a.deletes++
	if a.failDelete {
		return errors.New("delete ambiguous")
	}
	return nil
}
func (a *moveAccountFixture) CreateCopyShare(context.Context, []int64) (p115.ShareInfo, error) {
	return p115.ShareInfo{}, nil
}
func (a *moveAccountFixture) ReceiveCopyShare(context.Context, p115.ShareInfo, int64) error {
	if a.failReceive {
		return errors.New("copy failed")
	}
	a.received = true
	if a.afterReceive != nil {
		a.afterReceive()
	}
	return nil
}
func (a *moveAccountFixture) CloseCopyShare(context.Context, p115.ShareInfo) error { return nil }
func moveItem(id, name, sha string) service.MP115ItemResult {
	return service.MP115ItemResult{FileIDText: id, Name: name, Type: "file", Size: 7, SHA1: sha}
}
func TestUnifiedCrossCloudMoveVerifiesBeforeSourceRemoval(t *testing.T) {
	for _, kind := range []string{"success", "receive-fails", "hash-mismatch", "source-changed", "delete-ambiguous", "collision"} {
		t.Run(kind, func(t *testing.T) {
			s := taskFixture(t)
			sum := strings.Repeat("a", 40)
			src := &moveAccountFixture{current: true, pages: map[int64][]service.MP115ItemResult{10: {moveItem("11", "歌曲.flac", sum)}}}
			dst := &moveAccountFixture{current: true, pages: map[int64][]service.MP115ItemResult{20: {}}}
			dst.afterReceive = func() {
				dst.pages[20] = []service.MP115ItemResult{moveItem("99", "歌曲.flac", sum)}
				if kind == "hash-mismatch" {
					dst.pages[20][0].SHA1 = strings.Repeat("b", 40)
				}
				if kind == "source-changed" {
					src.pages[10][0].SHA1 = strings.Repeat("b", 40)
				}
			}
			dst.failReceive = kind == "receive-fails"
			src.failDelete = kind == "delete-ambiguous"
			if kind == "collision" {
				dst.pages[20] = []service.MP115ItemResult{moveItem("99", "歌曲.flac", sum)}
			}
			job := fileCopyTask{ID: strings.Repeat("a", 32), Action: "move", Source: "10", Parent: "20", IDs: []string{"11"}, Phase: "queued"}
			s.executeFileCopy(context.Background(), job, src, dst)
			done := s.readFileTasks()[0]
			if kind == "success" {
				if done.Phase != "complete" || src.deletes != 1 {
					t.Fatal(done, src.deletes)
				}
			} else {
				if done.Phase == "complete" {
					t.Fatal("false completion", done)
				}
				want := 0
				if kind == "delete-ambiguous" {
					want = 1
				}
				if src.deletes != want {
					t.Fatal("source removed before verification", kind, src.deletes)
				}
				s.recoverFileTasks()
				if src.deletes != want {
					t.Fatal("removal replayed")
				}
			}
		})
	}
}
func TestUnifiedMoveInterruptedPhasesNeverReplaySourceRemoval(t *testing.T) {
	s := taskFixture(t)
	for i, phase := range []string{"verifying", "removing-source"} {
		id := strings.Repeat(string(rune('b'+i)), 32)
		s.saveFileTask(fileCopyTask{ID: id, Action: "move", Phase: phase})
		s.saveLocalTask(fileLocalTask{ID: id, Move: true, Phase: phase})
	}
	s.recoverFileTasks()
	for _, job := range s.readFileTasks() {
		if job.Phase != "check" {
			t.Fatal(job)
		}
	}
	for _, job := range s.readLocalTasks() {
		if job.Phase != "check" {
			t.Fatal(job)
		}
	}
}

type localMoveFixture struct {
	*localAccountFixture
	*moveAccountFixture
	list func(int64) []service.MP115ItemResult
}

func (a *localMoveFixture) Current() bool { return a.moveAccountFixture.current }
func (a *localMoveFixture) List(_ context.Context, cid int64, off, limit int, _ string, _ bool, _ string) (service.MP115StoragePageResult, error) {
	items := a.list(cid)
	if off >= len(items) {
		items = nil
	}
	return service.MP115StoragePageResult{Items: items, Total: len(a.list(cid))}, nil
}
func TestUnifiedLocalToCloudMoveRecyclesOnlyAfterHashMatch(t *testing.T) {
	for _, match := range []bool{true, false} {
		t.Run(map[bool]string{true: "verified", false: "mismatch"}[match], func(t *testing.T) {
			s := taskFixture(t)
			root := t.TempDir()
			source := filepath.Join(root, "歌曲.flac")
			os.WriteFile(source, []byte("payload"), 0600)
			sum, _ := localMoveHash(context.Background(), source)
			if !match {
				sum = strings.Repeat("f", 40)
			}
			a := &localMoveFixture{localAccountFixture: &localAccountFixture{current: true}, moveAccountFixture: &moveAccountFixture{current: true}}
			a.list = func(int64) []service.MP115ItemResult {
				if len(a.localAccountFixture.calls) == 0 {
					return nil
				}
				return []service.MP115ItemResult{moveItem("99", "歌曲.flac", sum)}
			}
			job := fileLocalTask{ID: strings.Repeat("d", 32), Move: true, Direction: "to-cloud", Root: root, Parent: "20", Paths: []string{"歌曲.flac"}, Phase: "queued"}
			s.executeLocalTask(context.Background(), job, a)
			done := s.readLocalTasks()[0]
			if match {
				if done.Phase != "complete" {
					t.Fatal(done)
				}
				b, e := os.ReadFile(filepath.Join(root, ".flowpan-trash", job.ID, "歌曲.flac"))
				if e != nil || string(b) != "payload" {
					t.Fatal("source not recoverable", e)
				}
			} else {
				if done.Phase != "check" {
					t.Fatal(done)
				}
				if _, e := os.Stat(source); e != nil {
					t.Fatal("source removed", e)
				}
			}
		})
	}
}

func TestUnifiedCloudToLocalMoveVerifiesDownloadedBytes(t *testing.T) {
	for _, match := range []bool{true, false} {
		t.Run(map[bool]string{true: "verified", false: "mismatch"}[match], func(t *testing.T) {
			web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("payload")) }))
			defer web.Close()
			s := taskFixture(t)
			root := t.TempDir()
			sum := fmt.Sprintf("%X", sha1.Sum([]byte("payload")))
			if !match {
				sum = strings.Repeat("a", 40)
			}
			a := &localMoveFixture{localAccountFixture: &localAccountFixture{url: web.URL, current: true}, moveAccountFixture: &moveAccountFixture{current: true}}
			a.list = func(int64) []service.MP115ItemResult {
				return []service.MP115ItemResult{moveItem("11", "歌曲.flac", sum)}
			}
			job := fileLocalTask{ID: strings.Repeat("e", 32), Move: true, Direction: "to-local", Root: root, Parent: "10", IDs: []string{"11"}, Phase: "queued"}
			s.executeLocalTask(context.Background(), job, a)
			done := s.readLocalTasks()[0]
			want := 0
			if match {
				want = 1
				if done.Phase != "complete" {
					t.Fatal(done)
				}
			} else if done.Phase != "check" {
				t.Fatal(done)
			}
			if a.deletes != want {
				t.Fatal("unverified deletion", a.deletes)
			}
			b, e := os.ReadFile(filepath.Join(root, "歌曲.flac"))
			if e != nil || string(b) != "payload" {
				t.Fatal(string(b), e)
			}
		})
	}
}
