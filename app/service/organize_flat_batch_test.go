package service

import (
	"context"
	"fmt"
	"testing"

	"flowpan/app/p115"
)

func TestFlatOrganizeEpisodesSharePreparationWithoutBindingSourceDir(t *testing.T) {
	items := []p115.Entry{}
	for i := 1; i <= 30; i++ {
		name := fmt.Sprintf("short.S01E%02d.mkv", i)
		items = append(items, p115.Entry{ID: int64(i), ParentID: 1, Name: name, Path: "/pending/" + name})
	}
	items = append(items, p115.Entry{ID: 31, ParentID: 1, Name: "movie.mp4", Path: "/pending/movie.mp4"})
	dir := p115.Entry{ID: 50, ParentID: 1, Name: "series", Path: "/pending/series", IsDir: true}
	items = append(items, p115.Entry{ID: 51, ParentID: 50, Name: "episode.mkv", Path: "/pending/series/episode.mkv"})
	groups := groupP115OrganizeWorkItems(items, "/pending", append(items, dir))
	if len(groups) != 2 || len(groups[0].Items) != 31 || groups[0].SourceDir.ID != 0 || groups[1].SourceDir.ID != 50 {
		t.Fatalf("unexpected source groups: %+v", groups)
	}
}

func TestFlatOrganizeBatchIdentityIsolation(t *testing.T) {
	makeItem := func(id, parent int64, kind, tmdb string, season, episode int) organizePreparedItem {
		return organizePreparedItem{item: p115.Entry{ID: id}, plan: organizePlan{TargetParentID: parent, Info: organizeRecognizedMedia{Type: kind, TMDBID: tmdb, Video: organizeVideoInfo{SeasonNum: season, EpisodeNum: episode}}}}
	}
	base := makeItem(1, 100, "tv", "123", 1, 1)
	if preparedOrganizeBatchKey(base) != preparedOrganizeBatchKey(makeItem(2, 100, "tv", "123", 1, 2)) {
		t.Fatal("same series and season must batch")
	}
	for _, item := range []organizePreparedItem{
		makeItem(2, 100, "tv", "456", 1, 2),
		makeItem(2, 100, "tv", "123", 2, 2),
		makeItem(2, 101, "tv", "123", 1, 2),
		makeItem(2, 100, "movie", "123", 1, 2),
		makeItem(2, 100, "tv", "", 1, 2),
		makeItem(2, 100, "tv", "123", 1, 0),
	} {
		if preparedOrganizeBatchKey(base) == preparedOrganizeBatchKey(item) {
			t.Fatalf("different identity merged: %+v", item)
		}
	}
	for _, kind := range []string{"movie", "tv"} {
		if preparedOrganizeBatchKey(makeItem(1, 100, kind, "", 1, 1)) == preparedOrganizeBatchKey(makeItem(2, 100, kind, "", 1, 2)) {
			t.Fatal("movies and unidentified files must stay independent")
		}
	}
}

func TestFlatOrganizeBatchKeepsDuplicateAndExistingTargetsSeparate(t *testing.T) {
	group := []organizePreparedItem{}
	for i, name := range []string{"episode01.mkv", "episode01.mkv", "episode02.mkv", "episode03.mkv"} {
		group = append(group, organizePreparedItem{item: p115.Entry{ID: int64(i + 1)}, plan: organizePlan{TargetParentID: 100, TargetName: name}})
	}
	runtime := organizeRuntime{entryCache: map[int64]map[string]p115.Entry{100: {"episode02.mkv": {ID: 99}}}}
	f := &Flowpan{}
	batch, separate := f.splitPreparedOrganizeBatch(context.Background(), group, runtime)
	if len(batch) != 1 || batch[0].item.ID != 4 || len(separate) != 3 {
		t.Fatalf("conflicts entered batch: batch=%+v separate=%+v", batch, separate)
	}
}
