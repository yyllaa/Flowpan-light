package mediatitle

import (
	"slices"
	"testing"
)

func TestEpisodeMarker(t *testing.T) {
	for _, test := range []struct {
		input, text string
		season      int
		episodes    []int
		invalid     bool
	}{
		{"吞噬星空.S01E1000.1080p", "S01E1000", 1, []int{1000}, false},
		{"此剧S０２E０４E０６.mkv", "S０２E０４E０６", 2, []int{4, 6}, false},
		{"Show S01E01-E04 2160p", "S01E01-E04", 1, []int{1, 2, 3, 4}, false},
		{"Show S01E01-S02E04", "S01E01-S02E04", 1, []int{1}, true},
		{"Show S00E00", "S00E00", 0, []int{0}, false},
		{"Show [1920x1080].2x10.mkv", "2x10", 2, []int{10}, false},
		{"Show.S01E02-1080p.mkv", "S01E02", 1, []int{2}, false},
		{"第2季第十一至十三集", "第十一至十三集", 0, []int{11, 12, 13}, false},
		{"动画 EP03", "EP03", 0, []int{3}, false},
	} {
		t.Run(test.input, func(t *testing.T) {
			got, ok := ParseEpisodeMarker(test.input)
			if !ok || test.input[got.Start:got.End] != test.text || got.Season != test.season ||
				got.Invalid != test.invalid || !slices.Equal(got.Episodes, test.episodes) {
				t.Fatalf("marker %+v (%t), want %q season %d episodes %v invalid %t", got, ok, test.text, test.season, test.episodes, test.invalid)
			}
		})
	}
	if got, ok := ParseEpisodeMarker("Show.[1920x1080].x264"); ok {
		t.Fatalf("resolution parsed as an episode: %+v", got)
	}
}

func TestSeasonMarker(t *testing.T) {
	for _, test := range []struct {
		input, text string
		first, last int
	}{
		{"Show Season 2 Complete", "Season 2", 2, 2},
		{"剧名S01-S04", "S01-S04", 1, 4},
		{"剧名第一至第三季", "第一至第三季", 1, 3},
		{"剧名第一季-第三季", "第一季-第三季", 1, 3},
	} {
		got, ok := ParseSeasonMarker(test.input)
		if !ok || got.Invalid || test.input[got.Start:got.End] != test.text || got.First != test.first || got.Last != test.last {
			t.Errorf("season marker for %q = %+v (%t)", test.input, got, ok)
		}
	}
}
