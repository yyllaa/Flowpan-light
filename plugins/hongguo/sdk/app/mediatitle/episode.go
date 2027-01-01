package mediatitle

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type EpisodeMarker struct {
	Season, First, Last int
	// Start and End are byte offsets in the original string.
	Start, End int
	Episodes   []int
	Kind       string
	HasSeason  bool
	Invalid    bool
}

type SeasonMarker struct {
	First, Last int
	Start, End  int
	Kind        string
	Invalid     bool
}

const (
	markerStart   = `(^|[^\p{Latin}\p{Nd}])`
	markerEnd     = `($|[^\p{Latin}\p{Nd}])`
	seasonWord    = `(?:s|seasons?)[ ._-]*`
	episodeWord   = `(?:e|ep|episode)[ ._-]*`
	rangeDash     = `\s*[-~～至到–—]\s*`
	eastNumber    = `[0-9０-９零〇一二两兩三四五六七八九十百千]{1,6}`
	seasonDigits  = `[0-9０-９]{1,3}`
	episodeDigits = `[0-9０-９]{1,4}`
)

var (
	episodeContinuation   = `(?:e[ ._]*` + episodeDigits + `|` + rangeDash + `(?:` + seasonWord + seasonDigits + `[ ._]*` + episodeWord + `|(?:` + episodeWord + `)?)` + episodeDigits + `)`
	seasonEpisodePattern  = regexp.MustCompile(`(?i)` + markerStart + seasonWord + `(` + seasonDigits + `)[ ._-]*` + episodeWord + `(` + episodeDigits + `)((?:` + episodeContinuation + `)*)` + markerEnd)
	crossEpisodePattern   = regexp.MustCompile(`(?i)` + markerStart + `([0-9]{1,2})x(` + episodeDigits + `)((?:` + episodeContinuation + `)*)` + markerEnd)
	episodeOnlyPattern    = regexp.MustCompile(`(?i)` + markerStart + episodeWord + `(` + episodeDigits + `)((?:` + episodeContinuation + `)*)` + markerEnd)
	chineseEpisodePattern = regexp.MustCompile(`第\s*(` + eastNumber + `)(?:\s*[集话話]?\s*` + rangeDash + `第?\s*(` + eastNumber + `))?\s*[集话話]`)
	chineseEpisodeFollow  = regexp.MustCompile(`^` + rangeDash + `第?\s*(` + eastNumber + `)\s*[集话話]`)
	continuationPattern   = regexp.MustCompile(`(?i)^(?:e[ ._]*(` + episodeDigits + `)|` + rangeDash + `(?:` + seasonWord + `(` + seasonDigits + `)[ ._]*` + episodeWord + `|(?:` + episodeWord + `)?)(` + episodeDigits + `))`)
	seasonPattern         = regexp.MustCompile(`(?i)` + markerStart + seasonWord + `(` + seasonDigits + `)(?:` + rangeDash + `(?:` + seasonWord + `)?(` + seasonDigits + `))?` + markerEnd)
	bareEpisodePattern    = regexp.MustCompile(`^` + episodeDigits + `$`)
	chineseSeasonPattern  = regexp.MustCompile(`第\s*(` + eastNumber + `)(?:\s*季?\s*` + rangeDash + `第?\s*(` + eastNumber + `))?\s*季`)
	chineseSeasonFollow   = regexp.MustCompile(`^` + rangeDash + `第?\s*(` + eastNumber + `)\s*季`)
)

// ParseBareEpisodeNumber is for callers that have already established a season.
func ParseBareEpisodeNumber(value string) (int, bool) {
	if !bareEpisodePattern.MatchString(value) {
		return 0, false
	}
	return parseMarkerNumber(value), true
}

// ParseEpisodeMarker gives explicit seasons priority over standalone episode
// markers. Ranges are expanded. Adjacent E markers retain only listed episodes.
func ParseEpisodeMarker(value string) (EpisodeMarker, bool) {
	for _, candidate := range []struct {
		pattern   *regexp.Regexp
		kind      string
		hasSeason bool
	}{
		{seasonEpisodePattern, "season_episode", true},
		{crossEpisodePattern, "cross_episode", true},
		{episodeOnlyPattern, "episode", false},
	} {
		match := candidate.pattern.FindStringSubmatchIndex(value)
		if match == nil {
			continue
		}
		marker := EpisodeMarker{Start: match[3], End: match[len(match)-2], Kind: candidate.kind, HasSeason: candidate.hasSeason}
		firstGroup := 2
		if candidate.hasSeason {
			marker.Season = parseMarkerNumber(markerGroup(value, match, 2))
			firstGroup++
		}
		first := parseMarkerNumber(markerGroup(value, match, firstGroup))
		marker.First, marker.Last = first, first
		marker.Episodes = []int{first}
		tail := markerGroup(value, match, firstGroup+1)
		for tail != "" {
			part := continuationPattern.FindStringSubmatchIndex(tail)
			if part == nil {
				marker.Invalid = true
				break
			}
			if chained := markerGroup(tail, part, 1); chained != "" {
				next := parseMarkerNumber(chained)
				if next <= marker.Last {
					marker.Invalid = true
					break
				}
				marker.Last = next
				marker.Episodes = append(marker.Episodes, next)
			} else {
				season := markerGroup(tail, part, 2)
				if season != "" && (!marker.HasSeason || parseMarkerNumber(season) != marker.Season) {
					marker.Invalid = true
					break
				}
				marker.extendRange(parseMarkerNumber(markerGroup(tail, part, 3)))
			}
			tail = tail[part[1]:]
		}
		return marker, true
	}
	if match := chineseEpisodePattern.FindStringSubmatchIndex(value); match != nil {
		first := parseMarkerNumber(markerGroup(value, match, 1))
		marker := EpisodeMarker{Start: match[0], End: match[1], Kind: "chinese_episode", First: first, Last: first, Episodes: []int{first}}
		end := markerGroup(value, match, 2)
		if end == "" {
			if follow := chineseEpisodeFollow.FindStringSubmatchIndex(value[marker.End:]); follow != nil {
				end = markerGroup(value[marker.End:], follow, 1)
				marker.End += follow[1]
			}
		}
		if end != "" {
			marker.extendRange(parseMarkerNumber(end))
		}
		marker.Invalid = marker.Invalid || first < 0 || first > 9999
		return marker, true
	}
	return EpisodeMarker{}, false
}

func (m *EpisodeMarker) extendRange(end int) {
	if end < m.Last || end > 9999 {
		m.Invalid = true
		return
	}
	m.Episodes = slices.Grow(m.Episodes, end-m.Last)
	for n := m.Last + 1; n <= end; n++ {
		m.Episodes = append(m.Episodes, n)
	}
	m.Last = end
}

func ParseSeasonMarker(value string) (SeasonMarker, bool) {
	if match := seasonPattern.FindStringSubmatchIndex(value); match != nil {
		return newSeasonMarker(match[3], match[len(match)-2], markerGroup(value, match, 2), markerGroup(value, match, 3)), true
	}
	if match := chineseSeasonPattern.FindStringSubmatchIndex(value); match != nil {
		end := markerGroup(value, match, 2)
		markerEnd := match[1]
		if end == "" {
			if follow := chineseSeasonFollow.FindStringSubmatchIndex(value[markerEnd:]); follow != nil {
				end = markerGroup(value[markerEnd:], follow, 1)
				markerEnd += follow[1]
			}
		}
		marker := newSeasonMarker(match[0], markerEnd, markerGroup(value, match, 1), end)
		return marker, true
	}
	return SeasonMarker{}, false
}

func newSeasonMarker(start, end int, first, last string) SeasonMarker {
	marker := SeasonMarker{Start: start, End: end, Kind: "season", First: parseMarkerNumber(first)}
	marker.Last = marker.First
	if last != "" {
		marker.Last = parseMarkerNumber(last)
	}
	marker.Invalid = marker.First < 0 || marker.Last < marker.First || marker.Last > 999
	return marker
}

func markerGroup(value string, indices []int, group int) string {
	start, end := indices[group*2], indices[group*2+1]
	if start < 0 {
		return ""
	}
	return value[start:end]
}

func parseMarkerNumber(value string) int {
	value = strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return r - '０' + '0'
		}
		return r
	}, value)
	if number, err := strconv.Atoi(value); err == nil {
		return number
	}
	digits := map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '兩': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	total, digit, lastUnit := 0, 0, 10000
	for _, r := range value {
		if number, ok := digits[r]; ok {
			digit = digit*10 + number
			continue
		}
		unit := map[rune]int{'十': 10, '百': 100, '千': 1000}[r]
		if unit == 0 || unit >= lastUnit || digit > 9 {
			return -1
		}
		total += max(1, digit) * unit
		digit, lastUnit = 0, unit
	}
	return total + digit
}
