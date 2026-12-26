package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"flowpan/app/pluginapi"
	"flowpan/plugins/storage/wopan/internal/wopanfixture"
)

const batchPath = "/wohome/pass/file/batch/createTask"

func mutationRef(id, parent string, dir bool, ancestors ...string) string {
	return encodeRef(objectRef{ID: id, Parent: parent, Dir: dir, Ancestors: ancestors})
}
func mutationCall(t *testing.T, s *wopanfixture.Server, ctx context.Context, op string, ids []string, parent string) pluginapi.Result {
	t.Helper()
	raw, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, Refresh: "refresh-a", UID: "uid-a"})
	res, err := execute(ctx, &pluginapi.StorageCall{Account: "fixture", Operation: op, Credentials: raw, Params: pluginapi.StorageParams{IDs: ids, ParentID: parent}}, s.Client())
	if err != nil {
		t.Fatal(err)
	}
	return res
}
func TestWopanMoveFileVersionAndDuplicateSelection(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	file := mutationRef("media-a", "0", false, "0")
	dir := mutationRef("dir-a", "0", true, "0")
	res := mutationCall(t, s, context.Background(), "move", []string{file, file}, dir)
	if res.Failed || s.Count(batchPath) != 1 {
		t.Fatalf("move failed: %+v", res)
	}
	if len(s.Files["a:0"]) != 1 || len(s.Files["a:dir-a"]) != 2 || len(s.Files["b:0"]) != 2 {
		t.Fatal("move/account isolation mismatch")
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestWopanCopyFilePreservesSource(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	s.Files["a:0"] = append(s.Files["a:0"], wopanfixture.File{ID: "target", Name: "目标", Type: 0})
	file := mutationRef("media-a", "0", false, "0")
	target := mutationRef("target", "0", true, "0")
	res := mutationCall(t, s, context.Background(), "copy", []string{file}, target)
	if res.Failed || s.Count(batchPath) != 1 {
		t.Fatalf("copy failed: %+v", res)
	}
	if len(s.Files["a:0"]) != 3 || len(s.Files["a:target"]) != 1 || s.Files["a:target"][0].Name != "测试影片.mkv" {
		t.Fatalf("copy did not preserve source and create target copy: root=%+v target=%+v", s.Files["a:0"], s.Files["a:target"])
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestWopanCopyDirectoryPreservesSourceTree(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	dir := mutationRef("dir-a", "0", true, "0")
	res := mutationCall(t, s, context.Background(), "copy", []string{dir}, rootID)
	if res.Failed || s.Count(batchPath) != 1 {
		t.Fatalf("directory copy failed: %+v", res)
	}
	if len(s.Files["a:0"]) != 3 || len(s.Files["a:dir-a"]) != 1 || len(s.Files["a:dir-a-copy-1"]) != 1 {
		t.Fatalf("copy did not preserve source tree: root=%+v source=%+v copied=%+v", s.Files["a:0"], s.Files["a:dir-a"], s.Files["a:dir-a-copy-1"])
	}
	if s.Files["a:dir-a-copy-1"][0].Name != "01.测试.m4a" {
		t.Fatal("directory copy lost nested file")
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}
func TestWopanDeleteFileAndRecursiveDirectory(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	res := mutationCall(t, s, context.Background(), "delete", []string{mutationRef("media-a", "0", false, "0"), mutationRef("dir-a", "0", true, "0")}, "")
	if res.Failed || len(s.Files["a:0"]) != 0 || s.Count(batchPath) != 3 || len(s.Files["b:0"]) != 2 {
		t.Fatalf("delete failed: %+v", res)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}
func TestWopanMoveDirectoryAndSameParentNoop(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	s.Files["a:0"] = append(s.Files["a:0"], wopanfixture.File{ID: "target", Name: "目标", Type: 0})
	dir := mutationRef("dir-a", "0", true, "0")
	target := mutationRef("target", "0", true, "0")
	for _, c := range []struct {
		ids    []string
		target string
		count  int
	}{
		{[]string{dir}, rootID, 0}, {[]string{dir}, target, 1},
	} {
		res := mutationCall(t, s, context.Background(), "move", c.ids, c.target)
		if res.Failed || s.Count(batchPath) != c.count {
			t.Fatalf("directory move failed: %+v", res)
		}
	}
	if len(s.Files["a:dir-a"]) != 1 || len(s.Files["a:target"]) != 1 {
		t.Fatal("directory children lost")
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}
func TestWopanMutationSelectionValidation(t *testing.T) {
	file := mutationRef("media-a", "0", false, "0")
	dir := mutationRef("dir-a", "0", true, "0")
	for _, c := range []struct {
		name, op string
		ids      []string
		target   string
	}{
		{"empty", "delete", nil, ""}, {"root", "delete", []string{rootID}, ""},
		{"whole-batch", "delete", []string{file, rootID}, ""},
		{"invalid", "delete", []string{"broken"}, ""},
		{"stale", "delete", []string{file, mutationRef("gone", "0", false, "0")}, ""},
		{"wrong-type", "delete", []string{mutationRef("media-a", "0", true, "0")}, ""},
		{"self", "move", []string{dir}, dir},
		{"descendant", "move", []string{dir}, mutationRef("child", "dir-a", true, "0", "dir-a")},
		{"self-copy", "copy", []string{dir}, dir},
		{"descendant-copy", "copy", []string{dir}, mutationRef("child", "dir-a", true, "0", "dir-a")},
		{"file-target", "move", []string{dir}, file},
		{"file-copy-target", "copy", []string{dir}, file},
		{"stale-target", "move", []string{file}, mutationRef("gone", "0", true, "0")},
		{"stale-copy-target", "copy", []string{file}, mutationRef("gone", "0", true, "0")},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := wopanfixture.New()
			defer s.Close()
			res := mutationCall(t, s, context.Background(), c.op, c.ids, c.target)
			if !res.Failed || s.Count(batchPath) != 0 {
				t.Fatalf("invalid selection wrote: %+v", res)
			}
		})
	}
}
func TestWopanMutationErrorsDoNotReplayUnknownWrites(t *testing.T) {
	for _, c := range []struct{ name, code, reply string }{
		{"system-error", "9999", "{}"}, {"refused", "", `{"success":false,"failMessage":"denied"}`},
		{"pending", "", `{"success":true,"finish":false,"taskId":"pending-copy"}`},
		{"unknown", "", "{}"}, {"invalid", "", `"bad-receipt"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := wopanfixture.New()
			defer s.Close()
			s.SetBatchReply(c.code, c.reply)
			res := mutationCall(t, s, context.Background(), "delete", []string{mutationRef("media-a", "0", false, "0")}, "")
			if !res.Failed || s.Count(batchPath) != 1 || len(s.Files["a:0"]) != 2 || strings.Contains(res.Message, wopanfixture.TokenA) {
				t.Fatalf("write error lost/replayed: %+v requests=%d", res, s.Count(batchPath))
			}
			if c.name == "pending" && !strings.Contains(res.Message, "pending-copy") {
				t.Fatalf("pending task id missing from error: %+v", res)
			}
		})
	}
}

func TestWopanCopyPendingReceiptDoesNotReplay(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	s.SetBatchReply("", `{"success":true,"finish":false,"taskId":"pending-copy"}`)
	file := mutationRef("media-a", "0", false, "0")
	target := mutationRef("dir-a", "0", true, "0")
	res := mutationCall(t, s, context.Background(), "copy", []string{file}, target)
	if !res.Failed || s.Count(batchPath) != 1 {
		t.Fatalf("pending copy was not rejected exactly once: %+v requests=%d", res, s.Count(batchPath))
	}
	if !strings.Contains(res.Message, "pending-copy") {
		t.Fatalf("pending copy task id missing from error: %+v", res)
	}
	if len(s.Files["a:0"]) != 2 || len(s.Files["a:dir-a"]) != 1 {
		t.Fatalf("pending copy changed remote state: root=%+v target=%+v", s.Files["a:0"], s.Files["a:dir-a"])
	}
}

func TestWopanMutationCancellation(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := mutationCall(t, s, ctx, "delete", []string{mutationRef("media-a", "0", false, "0")}, "")
	if !res.Failed || s.Count(batchPath) != 0 {
		t.Fatal("cancelled mutation sent")
	}
}

func TestWopanMoveMixedSelection(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	s.Files["a:0"] = append(s.Files["a:0"], wopanfixture.File{ID: "target", Name: "目标", Type: 0})
	res := mutationCall(t, s, context.Background(), "move", []string{mutationRef("media-a", "0", false, "0"), mutationRef("dir-a", "0", true, "0")}, mutationRef("target", "0", true, "0"))
	if res.Failed || s.Count(batchPath) != 1 || len(s.Files["a:target"]) != 2 {
		t.Fatalf("mixed move failed: %+v", res)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestWopanMutationReadsEachParentOnce(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	s.Files["a:0"] = []wopanfixture.File{{ID: "first", Name: "first", Type: 1}}
	for i := 0; i < 499; i++ {
		s.Files["a:0"] = append(s.Files["a:0"], wopanfixture.File{ID: fmt.Sprintf("filler-%d", i), Name: "filler", Type: 1})
	}
	s.Files["a:0"] = append(s.Files["a:0"], wopanfixture.File{ID: "last", Name: "last", Type: 1})
	s.Files["a:other"] = []wopanfixture.File{{ID: "other-file", Name: "other", Type: 1}}
	ids := []string{mutationRef("first", "0", false, "0"), mutationRef("last", "0", false, "0"), mutationRef("other-file", "other", false, "0", "other")}
	res := mutationCall(t, s, context.Background(), "delete", ids, "")
	if res.Failed || s.Count("QueryAllFiles") != 3 {
		t.Fatalf("result=%+v listings=%d", res, s.Count("QueryAllFiles"))
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestWopanMutationMissingAcrossPagesDoesNotWrite(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	for i := 0; i < 500; i++ {
		s.Files["a:0"] = append(s.Files["a:0"], wopanfixture.File{ID: fmt.Sprintf("filler-%d", i), Name: "filler", Type: 1})
	}
	ids := []string{mutationRef("media-a", "0", false, "0"), mutationRef("missing", "0", false, "0")}
	res := mutationCall(t, s, context.Background(), "delete", ids, "")
	if !res.Failed || s.Count("QueryAllFiles") != 2 || s.Count(batchPath) != 0 {
		t.Fatalf("result=%+v listings=%d writes=%d", res, s.Count("QueryAllFiles"), s.Count(batchPath))
	}
}

func TestWopanMutationRefreshesBetweenOperations(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	file := mutationRef("media-a", "0", false, "0")
	first := mutationCall(t, s, context.Background(), "move", []string{file}, rootID)
	if first.Failed || s.Count("QueryAllFiles") != 1 {
		t.Fatalf("first result=%+v listings=%d", first, s.Count("QueryAllFiles"))
	}
	s.Files["a:0"] = s.Files["a:0"][:1]
	second := mutationCall(t, s, context.Background(), "move", []string{file}, rootID)
	if !second.Failed || s.Count("QueryAllFiles") != 2 || s.Count(batchPath) != 0 {
		t.Fatalf("second result=%+v listings=%d writes=%d", second, s.Count("QueryAllFiles"), s.Count(batchPath))
	}
}
