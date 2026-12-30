package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	if res.Failed || len(s.Files["a:0"]) != 0 || s.Count(batchPath) != 4 || len(s.Files["b:0"]) != 2 {
		t.Fatalf("delete failed: %+v", res)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestWopanDirectoryDeleteChecksAcceptedTaskWithoutReplay(t *testing.T) {
	const before = `{"files":[{"id":"dir-a","name":"影视","type":0}],"hasNext":false}`
	const after = `{"files":[{"id":"dir-b","name":"影视","type":0}],"hasNext":false}`
	const rejected = `{"meta":{"code":"5056","message":"nonempty"}}`
	const pending = `{"meta":{"code":"200"},"result":{"finish":false,"taskId":"task-d"}}`
	for _, tc := range []struct {
		name, response string
		reads          []string
		failed         bool
	}{
		{"native", `{"meta":{"code":"200"},"result":{"success":true,"finish":true}}`, []string{before}, false},
		{"delayed", `{"meta":{"code":"200"},"result":{"success":true,"finish":false,"taskId":1234567891234567890}}`, []string{before, before, after}, false},
		{"pending-flag", `{"meta":{"code":"200"},"result":{"success":false,"finish":false,"taskId":"task-a"}}`, []string{before, after}, false},
		{"second-page", `{"meta":{"code":"200"},"result":{"finish":false,"taskId":"task-b"}}`, []string{before, `{"files":[{"id":"other","type":1}],"hasNext":true}`, before, after}, false},
		{"incomplete", `{"meta":{"code":"200"},"result":{"success":true,"finish":false,"taskId":"task-c"}}`, []string{before, `{}`}, true},
		{"pending-wrong-parent", pending, []string{before, `{"parentDirectoryId":"other","files":[]}`}, true},
		{"pending-duplicate-page", pending, []string{before, `{"files":[{"id":"dir-b","type":0}],"hasNext":true}`, after}, true},
		{"pending-read-rejected", pending, []string{before, `{"RSP":{"RSP_CODE":"5056"}}`}, true},
		{"fallback-wrong-parent", rejected, []string{before, `{"files":[{"id":"external","parentDirectoryId":"other","type":1}]}`}, true},
		{"fallback-other-space", rejected, []string{before, `{"files":[{"id":"external","spaceType":1,"type":1}]}`}, true},
		{"fallback-sibling", rejected, []string{`{"files":[{"id":"dir-a","type":0},{"id":"outside","type":1}]}`, `{"files":[{"id":"outside","type":1}]}`}, true},
		{"sync-protected", `{"meta":{"code":"5057","message":"sync protected"}}`, []string{before}, true},
		{"failed", `{"meta":{"code":"200"},"result":{"success":false,"finish":false,"failMessage":"denied"}}`, []string{before}, true},
		{"unknown", `{"meta":{"code":"200"},"result":{}}`, []string{before}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads, writes := 0, 0
			client := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				var body string
				switch r.URL.Path {
				case batchPath:
					var input struct {
						TaskType                          string
						SourceDirectoryIds, SourceFileIds []string
					}
					if json.NewDecoder(r.Body).Decode(&input) != nil || input.TaskType != "DELETE" || len(input.SourceDirectoryIds) != 1 || input.SourceDirectoryIds[0] != "dir-a" || len(input.SourceFileIds) != 0 {
						t.Fatalf("unexpected delete scope: %+v", input)
					}
					writes++
					body = tc.response
				case "/wohome/dispatcher":
					var input struct{ Header struct{ Key string } }
					if json.NewDecoder(r.Body).Decode(&input) != nil || input.Header.Key != "QueryAllFiles" || reads >= len(tc.reads) {
						t.Fatalf("unexpected read %d: %+v", reads, input)
					}
					body = tc.reads[reads]
					if !strings.HasPrefix(body, `{"RSP":`) {
						body = `{"RSP":{"RSP_CODE":"0000","DATA":` + body + `}}`
					}
					reads++
				default:
					t.Fatalf("unexpected path %s", r.URL.Path)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
			call := &pluginapi.StorageCall{Account: "fixture", Credentials: creds, Operation: "delete",
				Params: pluginapi.StorageParams{IDs: []string{mutationRef("dir-a", "0", true, "0")}}}
			got, err := execute(t.Context(), call, client)
			if err != nil || got.Failed != tc.failed || writes != 1 || reads != len(tc.reads) {
				t.Fatalf("reads=%d writes=%d got=%+v err=%v", reads, writes, got, err)
			}
		})
	}
}

func TestWopanDeleteStopsAtAncestorInNestedListing(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	s.Files["a:dir-a"] = []wopanfixture.File{{ID: "child", Type: 0}}
	s.Files["a:child"] = []wopanfixture.File{{ID: "grandchild", Type: 0}}
	s.Files["a:grandchild"] = []wopanfixture.File{{ID: "dir-a", Type: 0}}
	res := mutationCall(t, s, t.Context(), "delete", []string{mutationRef("dir-a", "0", true, "0")}, "")
	if !res.Failed || s.Count(batchPath) != 3 || !strings.Contains(res.Message, "无效文件") {
		t.Fatalf("ancestor accepted or write replayed: %+v writes=%d", res, s.Count(batchPath))
	}
}

func TestWopanDeleteStopsOnPendingBatch(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	children := make([]wopanfixture.File, 1001)
	for i := range children {
		children[i] = wopanfixture.File{ID: fmt.Sprintf("file-%d", i), Type: 1}
	}
	s.Files["a:dir-a"] = children
	client := s.Client()
	transport := client.Transport
	client.Transport = auditErrorTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == batchPath {
			if s.Count(batchPath) > 0 && s.Count("QueryAllFiles") != 4 {
				t.Fatalf("expected parent and all three pages before fallback, got %d reads", s.Count("QueryAllFiles"))
			}
			if s.Count(batchPath) == 2 {
				s.SetBatchReply("", `{"success":true,"finish":false,"taskId":"pending-second"}`)
			}
		}
		return transport.RoundTrip(req)
	})
	creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
	call := &pluginapi.StorageCall{Account: "fixture", Operation: "delete", Credentials: creds,
		Params: pluginapi.StorageParams{IDs: []string{mutationRef("dir-a", "0", true, "0")}}}
	result, err := execute(t.Context(), call, client)
	if err != nil || !result.Failed || !strings.Contains(result.Message, "pending-second") || s.Count(batchPath) != 3 {
		t.Fatalf("result=%+v err=%v writes=%d", result, err, s.Count(batchPath))
	}
	left := s.Files["a:dir-a"]
	if len(left) != 501 || left[0].ID != "file-500" || len(s.Files["a:0"]) != 2 {
		t.Fatalf("unexpected remaining files=%d or parent deleted", len(left))
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestWopanDeleteManyLongFileIDs(t *testing.T) {
	s := wopanfixture.New()
	defer s.Close()
	var ids []string
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("%d-%s", i, strings.Repeat("x", 2000))
		s.Files["a:0"] = append(s.Files["a:0"], wopanfixture.File{ID: id, Type: 1})
		ids = append(ids, mutationRef(id, "0", false, "0"))
	}
	result := mutationCall(t, s, t.Context(), "delete", ids, "")
	if result.Failed || len(s.Files["a:0"]) != 2 || s.Count(batchPath) != 2 {
		t.Fatalf("result=%+v writes=%d", result, s.Count(batchPath))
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
		{"conflicting-parent", "delete", []string{file, mutationRef("media-a", "dir-a", false, "0", "dir-a")}, ""},
		{"conflicting-type", "delete", []string{file, mutationRef("media-a", "0", true, "0")}, ""},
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
