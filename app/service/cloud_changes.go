package service

// Shared metadata change interpretation. Output operations stay in each consumer.
import (
	"flowpan/app/core"
	"flowpan/app/p115"
	"sort"
	"strconv"
	"strings"
)

func coalescePendingCloudIndexEvents(events []core.CloudIndexEvent) []pendingIncrementalEvent {
	if len(events) == 0 {
		return nil
	}
	merged := make([]pendingIncrementalEvent, 0, len(events))
	byFileID := map[int64]int{}
	for _, event := range events {
		if event.FileID <= 0 {
			merged = append(merged, pendingIncrementalEvent{Event: event, EventIDs: []int64{event.EventID}})
			continue
		}
		if index, ok := byFileID[event.FileID]; ok {
			if newerIncrementalEvent(event, merged[index].Event) {
				merged[index].Event = event
			}
			merged[index].EventIDs = append(merged[index].EventIDs, event.EventID)
			continue
		}
		byFileID[event.FileID] = len(merged)
		merged = append(merged, pendingIncrementalEvent{Event: event, EventIDs: []int64{event.EventID}})
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].Event.EventID < merged[j].Event.EventID
	})
	return merged
}

func newerIncrementalEvent(candidate core.CloudIndexEvent, current core.CloudIndexEvent) bool {
	if candidate.EventID > 0 || current.EventID > 0 {
		return candidate.EventID > current.EventID
	}
	return candidate.UpdateTime > current.UpdateTime
}

func collectIncrementalParentBursts(events []pendingIncrementalEvent, threshold int) []parentBurst {
	if threshold <= 1 {
		threshold = 1
	}
	groups := map[int64][]int64{}
	order := []int64{}
	for _, pending := range events {
		parentID := pending.Event.ParentID
		if parentID <= 0 {
			continue
		}
		if _, ok := groups[parentID]; !ok {
			order = append(order, parentID)
		}
		groups[parentID] = append(groups[parentID], pending.EventIDs...)
	}
	var bursts []parentBurst
	for _, parentID := range order {
		if len(groups[parentID]) < threshold {
			continue
		}
		bursts = append(bursts, parentBurst{ParentID: parentID, EventIDs: groups[parentID]})
	}
	return bursts
}

func allEventIDsCompleted(eventIDs []int64, completed map[int64]bool) bool {
	for _, id := range eventIDs {
		if !completed[id] {
			return false
		}
	}
	return true
}

func shouldSkipIncrementalEvent(event p115.LifeEvent, syncedDirs map[string]bool) bool {
	if event.FileCategory != 0 {
		return false
	}
	if event.Type != 17 && event.Type != 18 && event.Type != 20 && event.Type != 22 {
		return false
	}
	dirKey := incrementalEventDirKey(event)
	if dirKey == "" {
		return false
	}
	return syncedDirs[dirKey]
}

func markIncrementalEventDirs(event p115.LifeEvent, syncedDirs map[string]bool) {
	dirKey := incrementalEventDirKey(event)
	if dirKey != "" {
		syncedDirs[dirKey] = true
	}
}

func incrementalEventDirKey(event p115.LifeEvent) string {
	if event.FileCategory != 0 || strings.TrimSpace(event.FileName) == "" || event.ParentID <= 0 {
		return ""
	}
	return strconv.FormatInt(event.ParentID, 10) + "\x00" + strings.TrimSpace(event.FileName)
}

func cloudIndexEntryFromP115(entry p115.Entry) core.CloudIndexEntry {
	return core.CloudIndexEntry{
		ID:         entry.ID,
		ParentID:   entry.ParentID,
		Path:       entry.Path,
		Name:       entry.Name,
		IsDir:      entry.IsDir,
		Pickcode:   entry.Pickcode,
		Size:       entry.Size,
		SHA1:       entry.SHA1,
		UpdateTime: entry.UpdateTime,
	}
}

func entryFromEvent(event p115.LifeEvent, parentEntry core.CloudIndexEntry, oldEntry *core.CloudIndexEntry) (p115.Entry, bool) {
	if !parentEntry.IsDir || strings.TrimSpace(event.FileName) == "" || event.FileID == 0 {
		return p115.Entry{}, false
	}
	pickcode := strings.TrimSpace(event.Pickcode)
	sha1 := strings.TrimSpace(event.SHA1)
	size := event.Size
	mtime := event.UpdateTime
	if oldEntry != nil {
		if mtime <= 0 {
			mtime = oldEntry.UpdateTime
		}
		if pickcode == "" {
			pickcode = oldEntry.Pickcode
		}
		if sha1 == "" {
			sha1 = oldEntry.SHA1
		}
		if size <= 0 {
			size = oldEntry.Size
		}
	}
	isDir := event.FileCategory == 0
	switch event.Type {
	case 1, 2, 5, 6, 23, 24:
		isDir = false
	case 17, 18, 20:
		isDir = true
	}
	return p115.Entry{
		ID:         event.FileID,
		ParentID:   event.ParentID,
		Path:       joinCloudPath(parentEntry.Path, event.FileName),
		Name:       event.FileName,
		IsDir:      isDir,
		Pickcode:   pickcode,
		Size:       size,
		SHA1:       sha1,
		UpdateTime: mtime,
	}, true
}

func cloudIndexEventFromLife(root string, e p115.LifeEvent) core.CloudIndexEvent {
	return core.CloudIndexEvent{RootPath: root, EventID: e.ID, EventType: e.Type, EventName: e.EventName, FileID: e.FileID, ParentID: e.ParentID, FileName: e.FileName, Pickcode: e.Pickcode, SHA1: e.SHA1, Size: e.Size, UpdateTime: e.UpdateTime, FileCategory: e.FileCategory}
}
func lifeEventFromCloudIndex(e core.CloudIndexEvent) p115.LifeEvent {
	return p115.LifeEvent{ID: e.EventID, Type: e.EventType, EventName: e.EventName, FileID: e.FileID, ParentID: e.ParentID, FileName: e.FileName, Pickcode: e.Pickcode, SHA1: e.SHA1, Size: e.Size, UpdateTime: e.UpdateTime, FileCategory: e.FileCategory}
}
func transformCloudIndexSubtree(entries []core.CloudIndexEntry, old core.CloudIndexEntry, next p115.Entry) []core.CloudIndexEntry {
	out := make([]core.CloudIndexEntry, 0, len(entries))
	for _, item := range entries {
		item.Path = rewritePathPrefix(item.Path, old.Path, next.Path)
		if item.ID == old.ID {
			item.ParentID = next.ParentID
			item.Name = next.Name
			if next.UpdateTime > 0 {
				item.UpdateTime = next.UpdateTime
			}
		}
		out = append(out, item)
	}
	return out
}
