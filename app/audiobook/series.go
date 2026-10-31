package audiobook

import (
	"regexp"
	"strconv"
	"strings"
)

var audiobookSeriesSequenceSuffix = regexp.MustCompile(`^(.*?)\s+#([0-9]+(?:\.[0-9]+)?)\s*$`)

func normalizeAudiobookSeries(name string, index float64) (string, float64) {
	name = strings.TrimSpace(name)
	match := audiobookSeriesSequenceSuffix.FindStringSubmatch(name)
	if len(match) != 3 {
		return name, index
	}
	sequence, err := strconv.ParseFloat(match[2], 64)
	if err != nil {
		return name, index
	}
	if index == 0 {
		index = sequence
	}
	return strings.TrimSpace(match[1]), index
}
