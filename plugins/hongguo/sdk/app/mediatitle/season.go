package mediatitle

import (
	"regexp"
	"strconv"
	"strings"
)

var chineseSeasonSuffix = regexp.MustCompile(`[\s\p{Zs}]*[（(\[【]?第[\s\p{Zs}]*([0-9０-９]{1,3}|[零〇一二两兩三四五六七八九十百]{1,6})[\s\p{Zs}]*季[）)\]】]?[\s\p{Zs}]*$`)

// SplitChineseSeason extracts a season suffix from a title or directory name.
func SplitChineseSeason(title string) (name string, season int, ok bool) {
	match := chineseSeasonSuffix.FindStringSubmatchIndex(title)
	if match == nil {
		return title, 0, false
	}
	numeral := strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return r - '０' + '0'
		}
		return r
	}, title[match[2]:match[3]])
	season, err := strconv.Atoi(numeral)
	if err != nil {
		digits := map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '兩': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
		if !strings.ContainsAny(numeral, "十百") {
			for _, r := range numeral {
				season = season*10 + digits[r]
			}
		} else {
			digit, lastUnit := 0, 1000
			for _, r := range numeral {
				unit := 0
				switch r {
				case '百':
					unit = 100
				case '十':
					unit = 10
				default:
					digit = digits[r]
				}
				if unit == 0 {
					continue
				}
				if unit >= lastUnit {
					return title, 0, false
				}
				season += max(1, digit) * unit
				digit, lastUnit = 0, unit
			}
			season += digit
		}
	}
	if season < 1 || season > 999 {
		return title, 0, false
	}
	return strings.TrimRight(title[:match[0]], " \t-_.—–"), season, true
}
