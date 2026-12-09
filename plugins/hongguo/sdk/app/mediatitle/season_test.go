package mediatitle

import "testing"

func TestSplitChineseSeason(t *testing.T) {
	for _, tc := range []struct {
		input, name string
		season      int
		ok          bool
	}{
		{"全球死考：刚下刑场你让我去考试第四季", "全球死考：刚下刑场你让我去考试", 4, true},
		{"第一季", "", 1, true},
		{"剧名 第 １２ 季", "剧名", 12, true},
		{"剧名（第二十三季）", "剧名", 23, true},
		{"剧名 第两百零一季", "剧名", 201, true},
		{"剧名第零季", "剧名第零季", 0, false},
		{"第四季的故事", "第四季的故事", 0, false},
	} {
		name, season, ok := SplitChineseSeason(tc.input)
		if name != tc.name || season != tc.season || ok != tc.ok {
			t.Errorf("SplitChineseSeason(%q) = %q, %d, %t", tc.input, name, season, ok)
		}
	}
}
