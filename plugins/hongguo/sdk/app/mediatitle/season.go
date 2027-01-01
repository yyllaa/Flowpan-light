package mediatitle

import (
	"regexp"
	"strings"
)

var chineseSeasonSuffix = regexp.MustCompile(`[\s\p{Zs}]*[（(\[【]?第[\s\p{Zs}]*([0-9０-９]{1,3}|[零〇一二两兩三四五六七八九十百]{1,6})[\s\p{Zs}]*季[）)\]】]?[\s\p{Zs}]*$`)

// SplitChineseSeason extracts a season suffix from a title or directory name.
func SplitChineseSeason(title string) (name string, season int, ok bool) {
	match := chineseSeasonSuffix.FindStringSubmatchIndex(title)
	if match == nil {
		return title, 0, false
	}
	season = parseMarkerNumber(title[match[2]:match[3]])
	if season < 1 || season > 999 {
		return title, 0, false
	}
	return strings.TrimRight(title[:match[0]], " \t-_.—–"), season, true
}
