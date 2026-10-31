package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

func TestAudiobookEventNotification(t *testing.T) {
	for _, name := range []string{"added", "renamed", "deleted", "updated", "missing_book", "disabled", "outside", "unchanged", "failed", "empty", "replay", "batch"} {
		t.Run(name, func(t *testing.T) {
			f, paths, root, _ := audiobookCloudFixture(t)
			var messages []string
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Error(err)
				}
				messages = append(messages, r.Form.Get("text"))
				_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
			}))
			defer h.Close()
			old := telegramAPIBaseURL
			telegramAPIBaseURL = h.URL
			defer func() { telegramAPIBaseURL = old }()
			f.config.InteractionTelegramEnabled = true
			f.config.InteractionTelegramBotToken = "fixture"
			f.config.InteractionTelegramNotifyChats = "1"
			// JSON keeps this regression executable against the unmodified baseline.
			b, _ := json.Marshal(map[string]any{"interaction_notify_audiobook": name != "disabled"})
			if err := json.Unmarshal(b, &f.config); err != nil {
				t.Fatal(err)
			}
			pending := []core.CloudIndexEvent{{EventID: 101, EventType: 24, FileID: 30, ParentID: 20, FileName: "renamed.mp3", FileCategory: 1}}
			run := audiobook.ScanRun{ID: "fixture", FilesSeen: 1, BooksSeen: 1}
			switch name {
			case "added", "disabled", "replay":
				pending[0] = core.CloudIndexEvent{EventID: 101, EventType: 2, FileID: 31, ParentID: 20, FileName: "02.mp3", FileCategory: 1, Pickcode: "p31", SHA1: "def", Size: 2}
				run.AddedTracks = 1
			case "batch":
				pending = nil
				for i := int64(0); i < 3000; i++ {
					pending = append(pending, core.CloudIndexEvent{EventID: 1000 + i, EventType: 2, FileID: 1000 + i, ParentID: 20, FileName: fmt.Sprintf("%04d.mp3", i), FileCategory: 1, Pickcode: "fixture", SHA1: "fixture", Size: 1})
				}
				run.AddedTracks = 3000
			case "renamed":
				run.RenamedTracks = 1
			case "deleted":
				pending[0].EventType = 22
				run.MissingTracks = 1
			case "updated":
				run.UpdatedTracks = 1
			case "missing_book":
				pending[0].EventType = 22
				run.MissingBooks = 1
			case "outside":
				pending[0].ParentID = 999
				pending[0].FileID = 999
				pending[0].EventType = 2
			case "unchanged":
				run.UnchangedTracks = 1
			case "empty":
				pending = nil
			}
			if err := core.AppendCloudIndexEvents(paths, root.RootPath, pending); err != nil {
				t.Fatal(err)
			}
			calls := 0
			catalog := func(context.Context, *audiobook.Store, core.Paths, int64, string, []core.CloudIndexEntry) (audiobook.ScanRun, error) {
				calls++
				if name == "failed" {
					return run, errors.New("fixture catalog failure")
				}
				return run, nil
			}
			_, err := f.syncAudiobookCloudUsing(context.Background(), nil, false, nil, catalog)
			if (err != nil) != (name == "failed") {
				t.Fatal(err)
			}
			want := 1
			if name == "disabled" || name == "outside" || name == "unchanged" || name == "failed" || name == "empty" {
				want = 0
			}
			if len(messages) != want {
				t.Fatalf("notifications=%d want=%d catalog_calls=%d", len(messages), want, calls)
			}
			if want == 1 && (!strings.Contains(messages[0], "有声书") || !strings.Contains(messages[0], "/Books") || strings.Contains(messages[0], "STRM")) {
				t.Fatal(messages)
			}
			if name == "replay" {
				if _, err = f.syncAudiobookCloudUsing(context.Background(), nil, false, nil, catalog); err != nil {
					t.Fatal(err)
				}
				if len(messages) != 1 || calls != 1 {
					t.Fatal("duplicate notification/catalog", len(messages), calls)
				}
			}
			t.Logf("notification_HTTP=%d catalog_calls=%d metadata_HTTP=0", len(messages), calls)
		})
	}
}

func TestAudiobookNotifyConfigPersistence(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		payload := f.InteractionConfig("")
		b, _ := json.Marshal(map[string]any{"audiobook": enabled})
		if err = json.Unmarshal(b, &payload.Notify); err != nil {
			t.Fatal(err)
		}
		if _, err = f.SaveInteractionConfig(payload); err != nil {
			t.Fatal(err)
		}
		again, err := New(f.paths.ConfigDir)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(again.InteractionConfig("").Notify)
		var values map[string]any
		_ = json.Unmarshal(out, &values)
		if values["audiobook"] != enabled {
			t.Fatalf("saved=%s want=%t", out, enabled)
		}
	}
}
