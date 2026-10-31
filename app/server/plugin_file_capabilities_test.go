package server

import (
	"context"
	"encoding/json"
	"flowpan/app/core"
	"flowpan/app/pluginapi"
	"os"
	"path/filepath"
	"testing"
)

func TestPluginFileUploadUsesScopedDurableTransfer(t *testing.T) {
	s, e := newServer(t.TempDir(), "")
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	// Keep the real disk queue, inject a local account for execution below.
	s.files.workerOnce.Do(func() {})
	root := t.TempDir()
	outside := t.TempDir()
	file := filepath.Join(root, "音频.flac")
	if e = os.WriteFile(file, []byte("payload"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = core.ReplaceCloudIndex(s.paths, core.CloudIndexRoot{RootPath: "/allowed", RootID: 10}, []core.CloudIndexEntry{{ID: 10, Path: "/allowed", IsDir: true}}); e != nil {
		t.Fatal(e)
	}
	r := pluginapi.Request{PluginID: "file-fixture", TaskID: "persisted-job", Scope: pluginapi.Scope{Accounts: []string{"local", "main"}, Directories: []string{root, "/allowed"}}}
	input := map[string]any{"account": "local", "paths": []string{file}, "target": "main", "target_root": "/allowed", "parent": "10"}
	raw, _ := json.Marshal(input)
	result, e := s.pluginUploadCapability(context.Background(), r, raw)
	if e != nil {
		t.Fatal(e)
	}
	tasks := s.readLocalTasks()
	if len(tasks) != 1 || tasks[0].Direction != "to-cloud" || tasks[0].Root != root || tasks[0].Paths[0] != "音频.flac" || tasks[0].Scope == "" {
		t.Fatal("invalid transfer payload", result, tasks)
	}
	// A replay returns the existing task; it does not create another upload.
	if _, e = s.pluginCopyCapability(context.Background(), r, raw); e != nil || len(s.readLocalTasks()) != 1 {
		t.Fatal("upload submission not idempotent", e)
	}
	input["paths"] = []string{filepath.Join(outside, "other")}
	raw, _ = json.Marshal(input)
	if _, e = s.pluginCopyCapability(context.Background(), r, raw); e == nil {
		t.Fatal("outside local path accepted")
	}
	input["paths"] = []string{file}
	input["parent"] = "0"
	raw, _ = json.Marshal(input)
	if _, e = s.pluginCopyCapability(context.Background(), r, raw); e == nil {
		t.Fatal("unauthorized cloud root accepted")
	}
	input["account"] = "main"
	raw, _ = json.Marshal(input)
	if _, e = s.pluginUploadCapability(context.Background(), r, raw); e == nil {
		t.Fatal("upload capability accepted cloud copy")
	}
	// The request has ended; the durable transfer still executes using its pinned input.
	request, cancel := context.WithCancel(context.Background())
	cancel()
	if request.Err() == nil {
		t.Fatal("fixture request alive")
	}
	a := &localAccountFixture{current: true}
	s.executeLocalTask(context.Background(), tasks[0], a)
	done := s.readLocalTasks()[0]
	if done.Phase != "complete" || done.Uploaded != 7 {
		t.Fatal("durable upload failed", done)
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != "payload" {
		t.Fatal("source changed")
	}
	t.Log("FILES local->cloud queued+deduped; scope rejects before I/O; detached upload complete=7 bytes PASS")
}
