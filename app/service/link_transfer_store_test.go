package service

import (
	"testing"

	"flowpan/app/core"
)

func TestClearCompletedLinkTransferTasksKeepsRunning(t *testing.T) {
	paths := core.Paths{ConfigDir: t.TempDir()}
	for _, status := range []string{
		linkTransferStatusSuccess,
		linkTransferStatusFailed,
		linkTransferStatusSkipped,
		linkTransferStatusRunning,
	} {
		if _, err := createLinkTransferTask(paths, LinkTransferTask{
			Type:      "share_115",
			RawLink:   "https://115.com/s/" + status,
			DedupeKey: "key-" + status,
			Status:    status,
		}); err != nil {
			t.Fatal(err)
		}
	}

	deleted, err := clearCompletedLinkTransferTasks(paths)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 3 {
		t.Fatalf("deleted = %d, want 3", deleted)
	}
	page, err := listLinkTransferTasks(paths, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Tasks) != 1 || page.Tasks[0].Status != linkTransferStatusRunning {
		t.Fatalf("remaining tasks = %+v total=%d", page.Tasks, page.Total)
	}
}
