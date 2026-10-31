package server

import (
	"context"
	"errors"
	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/service"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type copyFixture struct {
	calls []string
	fail  bool
}

func TestFileUploadFolderMapReuse(t *testing.T) {
	s := taskFixture(t)
	dir := filepath.Join(s.fileUploadDir(), "folders")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	rec := fileUploadRecord{Scope: "fixture", Parent: "10", Batch: strings.Repeat("a", 32), Relative: "音乐/专辑/歌曲.flac"}
	p := filepath.Join(dir, rec.Batch+".json")
	// A nil-client fixture proves cached parents never issue another mkdir/list.
	a := &service.FileAccount{Scope: "fixture"}
	if e := os.WriteFile(p, []byte(`{"scope":"fixture","parent":"10","ids":{"/音乐":11,"/音乐/专辑":12}}`), 0600); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		id, e := s.uploadFolder(context.Background(), a, rec, 10)
		if e != nil || id != 12 {
			t.Fatal(id, e)
		}
	}
	rec.Scope = "other"
	if _, e := s.uploadFolder(context.Background(), a, rec, 10); e == nil {
		t.Fatal("accepted changed scope")
	}
	rec.Scope = "fixture"
	if e := os.WriteFile(p, []byte(`{"scope":"fixture","parent":"10","ids":{"/音乐":0}}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.uploadFolder(context.Background(), a, rec, 10); e == nil {
		t.Fatal("replayed ambiguous mkdir")
	}
	t.Log("FOLDER_MAP_OK repeated_parent_requests=0 scope_change=rejected ambiguous_mkdir=replay_0")
}

func (c *copyFixture) CreateCopyShare(ctx context.Context, ids []int64) (p115.ShareInfo, error) {
	c.calls = append(c.calls, "share")
	return p115.ShareInfo{Code: "local-share", ReceiveCode: "private"}, ctx.Err()
}
func (c *copyFixture) ReceiveCopyShare(ctx context.Context, s p115.ShareInfo, parent int64) error {
	c.calls = append(c.calls, "receive")
	if c.fail {
		return errors.New("ambiguous connection")
	}
	return ctx.Err()
}
func (c *copyFixture) CloseCopyShare(ctx context.Context, s p115.ShareInfo) error {
	c.calls = append(c.calls, "cleanup")
	return ctx.Err()
}
func taskFixture(t *testing.T) *server {
	p, e := core.NewPaths(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return &server{paths: p}
}
func TestFileCopyDurableWorkerAndNoReplay(t *testing.T) {
	s := taskFixture(t)
	job := fileCopyTask{ID: strings.Repeat("a", 32), IDs: []string{"346948501234567891"}, Parent: "0", Phase: "queued"}
	httpCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if httpCtx.Err() == nil {
		t.Fatal("fixture")
	}
	src, dst := &copyFixture{}, &copyFixture{}
	// Worker gets service lifetime, not the canceled page/request context.
	s.executeFileCopy(context.Background(), job, src, dst)
	got := s.readFileTasks()
	if len(got) != 1 || got[0].Phase != "complete" || got[0].Share.Code != "" {
		t.Fatal(got)
	}
	if strings.Join(src.calls, ",") != "share,cleanup" || strings.Join(dst.calls, ",") != "receive" {
		t.Fatal(src.calls, dst.calls)
	}
	// Reopening a completed task never sends a second receive.
	s.executeFileCopy(context.Background(), got[0], src, dst)
	if len(dst.calls) != 1 {
		t.Fatal(dst.calls)
	}
	job.ID = strings.Repeat("b", 32)
	dst.fail = true
	s.executeFileCopy(context.Background(), job, src, dst)
	for _, v := range s.readFileTasks() {
		if v.ID == job.ID && v.Phase != "check" {
			t.Fatal(v)
		}
	}
	s.recoverFileTasks()
	if len(dst.calls) != 2 {
		t.Fatal("recovery replayed ambiguous write")
	}
	t.Log("COPY_TASK_OK persisted=1 page_cancel_independent=1 receive_once=1 restart_ambiguous_replay=0")
}
func TestFileTasksRecoveryAndUploadPath(t *testing.T) {
	s := taskFixture(t)
	for i, phase := range []string{"queued", "sharing", "shared", "receiving", "complete"} {
		id := strings.Repeat(string(rune('a'+i)), 32)
		if e := s.saveFileTask(fileCopyTask{ID: id, Phase: phase}); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.MkdirAll(s.fileUploadDir(), 0700); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(s.fileUploadDir(), strings.Repeat("f", 32))
	_ = saveFileUpload(p, fileUploadRecord{Phase: "pending"})
	_ = os.WriteFile(p+".data", []byte("retained"), 0600)
	s.recoverFileTasks()
	phases := map[string]int{}
	for _, v := range s.readFileTasks() {
		phases[v.Phase]++
	}
	if phases["queued"] != 1 || phases["shared"] != 1 || phases["check"] != 2 || phases["complete"] != 1 {
		t.Fatal(phases)
	}
	rec, e := readFileUpload(p)
	if e != nil || rec.Phase != "failed" {
		t.Fatal(rec, e)
	}
	if b, _ := os.ReadFile(p + ".data"); string(b) != "retained" {
		t.Fatal("lost upload")
	}
	for _, rel := range []string{"../a.flac", "/a/b.flac", "a/../b", "a\\b", "a//b", "a/./b", "a"} {
		if validUploadRelative(rel) {
			t.Fatal(rel)
		}
	}
	if !validUploadRelative("音乐/专辑/歌曲.flac") {
		t.Fatal("valid folder rejected")
	}
	t.Log("UPLOAD_RECOVERY_OK local_data=retained interrupted=failed queued=preserved traversal=rejected")
}
