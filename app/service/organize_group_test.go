package service

import (
	"testing"

	"flowpan/app/p115"
)

func TestOrganizeMediaGroupKey(t *testing.T) {
	tests := []struct {
		name       string
		itemPath   string
		sourcePath string
		fallback   string
		want       string
	}{
		{
			name:       "tv season folder groups by series folder",
			itemPath:   "/待整理/电视剧集/78部电视剧/爱情公寓/Season 1/爱情公寓 - S01E01.mp4",
			sourcePath: "/待整理",
			fallback:   "爱情公寓 - S01E01.mp4",
			want:       "待整理/电视剧集/78部电视剧/爱情公寓",
		},
		{
			name:       "tv series folder groups by series folder",
			itemPath:   "/待整理/电视剧集/78部电视剧/爱情公寓/爱情公寓 - S01E02.mp4",
			sourcePath: "/待整理",
			fallback:   "爱情公寓 - S01E02.mp4",
			want:       "待整理/电视剧集/78部电视剧/爱情公寓",
		},
		{
			name:       "flat source files stay independent",
			itemPath:   "/待整理/盗墓笔记.mp4",
			sourcePath: "/待整理",
			fallback:   "盗墓笔记.mp4",
			want:       "盗墓笔记.mp4",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := organizeMediaGroupKey(tt.itemPath, tt.sourcePath, tt.fallback); got != tt.want {
				t.Fatalf("group key mismatch: got %q want %q", got, tt.want)
			}
		})
	}
}

func TestGroupP115OrganizeWorkItemsBindsSourceDir(t *testing.T) {
	sourcePath := "/待整理"
	seriesDir := p115.Entry{ID: 10, ParentID: 1, Name: "爱情公寓", Path: "/待整理/爱情公寓", IsDir: true}
	seasonDir := p115.Entry{ID: 11, ParentID: 10, Name: "Season 1", Path: "/待整理/爱情公寓/Season 1", IsDir: true}
	episode := p115.Entry{
		ID:       101,
		ParentID: 11,
		Name:     "爱情公寓 - S01E01.mp4",
		Path:     "/待整理/爱情公寓/Season 1/爱情公寓 - S01E01.mp4",
	}
	flat := p115.Entry{ID: 102, ParentID: 1, Name: "电影.mp4", Path: "/待整理/电影.mp4"}

	groups := groupP115OrganizeWorkItems([]p115.Entry{episode, flat}, sourcePath, []p115.Entry{seriesDir, seasonDir, episode, flat})
	if len(groups) != 2 {
		t.Fatalf("groups=%d, want 2", len(groups))
	}
	if groups[0].SourceDir.ID != seriesDir.ID {
		t.Fatalf("episode group source dir id=%d, want %d", groups[0].SourceDir.ID, seriesDir.ID)
	}
	if groups[1].SourceDir.ID != 0 {
		t.Fatalf("flat file should not bind source dir, got %d", groups[1].SourceDir.ID)
	}
}
