package p115

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFSSearchWithBaseURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/open/ufile/search"; r.URL.Path != want {
			t.Fatalf("path=%q want=%q", r.URL.Path, want)
		}
		if got := r.URL.Query().Get("search_value"); got != "盗墓笔记" {
			t.Fatalf("search_value=%q", got)
		}
		if got := r.URL.Query().Get("aid"); got != "1" {
			t.Fatalf("aid=%q", got)
		}
		_, _ = w.Write([]byte(`{"state":true,"data":{"list":[]}}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true

	if _, err := client.fsSearchWithBaseURL(context.Background(), "盗墓笔记", server.URL); err != nil {
		t.Fatal(err)
	}
}

func TestFSMoveCheckConflictWithBaseURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/files/move_check_conflict"; r.URL.Path != want {
			t.Fatalf("path=%q want=%q", r.URL.Path, want)
		}
		if got := r.FormValue("move_fids[0]"); got != "101" {
			t.Fatalf("move_fids[0]=%q", got)
		}
		if got := r.FormValue("move_fids[1]"); got != "102" {
			t.Fatalf("move_fids[1]=%q", got)
		}
		if got := r.FormValue("pid"); got != "88" {
			t.Fatalf("pid=%q", got)
		}
		_, _ = w.Write([]byte(`{"state":true}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true

	if _, err := client.fsMoveCheckConflictWithBaseURL(context.Background(), []int64{101, 102}, 88, server.URL); err != nil {
		t.Fatal(err)
	}
}

func TestToolClearEmptyFolder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/"; r.URL.Path != want {
			t.Fatalf("path=%q want=%q", r.URL.Path, want)
		}
		if got := r.URL.Query().Get("ct"); got != "tool" {
			t.Fatalf("ct=%q", got)
		}
		if got := r.URL.Query().Get("ac"); got != "clear_empty_folder" {
			t.Fatalf("ac=%q", got)
		}
		_, _ = w.Write([]byte(`{"state":true}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true

	if _, err := client.toolClearEmptyFolderWithBaseURL(context.Background(), server.URL); err != nil {
		t.Fatal(err)
	}
}
