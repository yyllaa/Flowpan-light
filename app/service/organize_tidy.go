package service

import (
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type organizeTidyRule struct {
	Mode          string              `yaml:"mode"`
	MediaType     string              `yaml:"media_type"`
	Category      string              `yaml:"category"`
	Scope         string              `yaml:"scope"`
	PriorityLevel []map[string]string `yaml:"priority_level"`
}

type organizeNamedTidyRule struct {
	Name string
	Rule organizeTidyRule
}

type organizeTidyDecision struct {
	Mode          string
	Action        string
	RuleName      string
	Priority      int
	ExistingScore int
	NewScore      int
	Reason        string
	ExistingRule  organizeMatchedTidyRule
	NewRule       organizeMatchedTidyRule
}

type organizeMatchedTidyRule struct {
	RuleName string
	Mode     string
	Scope    string
	Priority int
	Matched  bool
}

func parseOrganizeTidyRules(text string) ([]organizeNamedTidyRule, error) {
	var rules []organizeNamedTidyRule
	if strings.TrimSpace(text) == "" {
		return rules, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return nil, err
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return rules, nil
	}
	for i := 0; i+1 < len(root.Content[0].Content); i += 2 {
		var rule organizeTidyRule
		if err := root.Content[0].Content[i+1].Decode(&rule); err != nil {
			return nil, err
		}
		rules = append(rules, organizeNamedTidyRule{
			Name: strings.TrimSpace(root.Content[0].Content[i].Value),
			Rule: rule,
		})
	}
	return rules, nil
}

func decideOrganizeTidy(rules []organizeNamedTidyRule, existing organizeRecognizedMedia, next organizeRecognizedMedia) organizeTidyDecision {
	newRule := matchOrganizeTidyRule(rules, next)
	oldRule := matchOrganizeTidyRule(rules, existing)
	newScore := organizeTidyQualityScore(next)
	oldScore := organizeTidyQualityScore(existing)
	mode := newRule.Mode
	if mode == "" {
		mode = "skip"
	}
	decision := organizeTidyDecision{
		Mode:          mode,
		Action:        mode,
		RuleName:      newRule.RuleName,
		Priority:      newRule.Priority,
		ExistingScore: oldScore,
		NewScore:      newScore,
		ExistingRule:  oldRule,
		NewRule:       newRule,
	}
	switch mode {
	case "coexist":
		decision.Action = "coexist"
		decision.Reason = "共存策略"
	case "skip":
		decision.Action = "skip"
		decision.Reason = "跳过策略"
	case "replace":
		switch {
		case newRule.Priority > oldRule.Priority:
			decision.Action = "replace"
			decision.Reason = organizeTidyCompareReason(existing, next, "优先级更高")
		case newRule.Priority < oldRule.Priority:
			decision.Action = "skip"
			decision.Reason = organizeTidyCompareReason(existing, next, "优先级更低")
		case newScore > oldScore:
			decision.Action = "replace"
			decision.Reason = organizeTidyCompareReason(existing, next, "质量更高")
		case newScore < oldScore:
			decision.Action = "skip"
			decision.Reason = organizeTidyCompareReason(existing, next, "质量更低")
		case organizeTidySizeMeaningfullyLarger(next.Video.Size, existing.Video.Size):
			decision.Action = "replace"
			decision.Reason = organizeTidyCompareReason(existing, next, "同级体积更大")
		default:
			decision.Action = "skip"
			decision.Reason = organizeTidyCompareReason(existing, next, "同级无明显提升")
		}
	case "max_size":
		if next.Video.Size >= existing.Video.Size {
			decision.Action = "replace"
			decision.Reason = organizeTidyCompareReason(existing, next, "体积更大")
		} else {
			decision.Action = "skip"
			decision.Reason = organizeTidyCompareReason(existing, next, "体积更小")
		}
	case "min_size":
		if next.Video.Size <= existing.Video.Size {
			decision.Action = "replace"
			decision.Reason = organizeTidyCompareReason(existing, next, "体积更小")
		} else {
			decision.Action = "skip"
			decision.Reason = organizeTidyCompareReason(existing, next, "体积更大")
		}
	case "latest":
		decision.Action = "replace"
		decision.Reason = organizeTidyCompareReason(existing, next, "最新入库")
	default:
		decision.Action = "skip"
		decision.Reason = "未知策略"
	}
	return decision
}

func organizeTidyQualityScore(media organizeRecognizedMedia) int {
	video := media.Video
	score := 0
	switch strings.ToLower(strings.TrimSpace(video.ResourcePix)) {
	case "2160p", "4k":
		score += 400
	case "1080p":
		score += 300
	case "720p":
		score += 200
	}
	switch strings.ToUpper(strings.TrimSpace(video.ResourceSource)) {
	case "REMUX":
		score += 90
	case "BLURAY":
		score += 80
	case "WEB-DL":
		score += 60
	case "WEBRIP":
		score += 50
	case "HDTV":
		score += 30
	}
	effect := strings.ToUpper(video.ResourceEffect)
	if strings.Contains(effect, "DV") {
		score += 40
	}
	if strings.Contains(effect, "HDR") {
		score += 30
	}
	if strings.Contains(effect, "IMAX") {
		score += 10
	}
	codec := strings.ToUpper(firstNonEmpty(video.VideoEncode, video.ResourceType))
	switch codec {
	case "AV1":
		score += 22
	case "X265", "H265", "HEVC":
		score += 20
	case "X264", "H264", "AVC":
		score += 10
	}
	audio := strings.ToUpper(video.AudioEncode)
	if strings.Contains(audio, "TRUEHD") || strings.Contains(audio, "DTS-HD") {
		score += 12
	} else if strings.Contains(audio, "DDP") || strings.Contains(audio, "EAC3") {
		score += 8
	} else if strings.Contains(audio, "AAC") {
		score += 3
	}
	return score
}

func organizeTidySizeMeaningfullyLarger(nextSize int64, existingSize int64) bool {
	if nextSize <= 0 || existingSize <= 0 || nextSize <= existingSize {
		return false
	}
	const minDelta = int64(512 * 1024 * 1024)
	if nextSize-existingSize < minDelta {
		return false
	}
	return float64(nextSize)/float64(existingSize) >= 1.05
}

func organizeTidyCompareReason(existing organizeRecognizedMedia, next organizeRecognizedMedia, suffix string) string {
	reason := "新 " + organizeTidySummary(next) + " > 旧 " + organizeTidySummary(existing)
	if strings.TrimSpace(suffix) != "" {
		reason += "（" + strings.TrimSpace(suffix) + "）"
	}
	return reason
}

func organizeTidySummary(media organizeRecognizedMedia) string {
	video := media.Video
	parts := []string{
		video.ResourceEffect,
		video.ResourceSource,
		video.ResourcePix,
		firstNonEmpty(video.VideoEncode, video.ResourceType),
		video.AudioEncode,
	}
	var clean []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			clean = append(clean, part)
		}
	}
	if len(clean) == 0 {
		return "未知版本"
	}
	return strings.Join(clean, " ")
}

func matchOrganizeTidyRule(rules []organizeNamedTidyRule, media organizeRecognizedMedia) organizeMatchedTidyRule {
	best := organizeMatchedTidyRule{Priority: -1}
	for _, named := range rules {
		name := named.Name
		rule := named.Rule
		mode := strings.ToLower(strings.TrimSpace(rule.Mode))
		if mode == "" {
			continue
		}
		if !tidyMediaTypeMatches(rule.MediaType, media.Type) {
			continue
		}
		if !tidyCategoryMatches(rule.Category, media.Category) {
			continue
		}
		if len(rule.PriorityLevel) == 0 {
			if best.Priority < 0 {
				best = organizeMatchedTidyRule{RuleName: name, Mode: mode, Scope: firstNonEmpty(rule.Scope, "all"), Priority: 0, Matched: true}
			}
			continue
		}
		values := media.tidyValues()
		for index, level := range rule.PriorityLevel {
			if !tidyLevelMatches(level, values) {
				continue
			}
			priority := len(rule.PriorityLevel) - index
			if priority > best.Priority {
				best = organizeMatchedTidyRule{
					RuleName: name,
					Mode:     mode,
					Scope:    firstNonEmpty(rule.Scope, "all"),
					Priority: priority,
					Matched:  true,
				}
			}
			break
		}
	}
	return best
}

func tidyMediaTypeMatches(rule string, mediaType string) bool {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return true
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	for _, item := range strings.Split(rule, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == mediaType {
			return true
		}
	}
	return false
}

func tidyCategoryMatches(rule string, category string) bool {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return true
	}
	for _, item := range strings.Split(rule, ",") {
		if strings.TrimSpace(item) == category {
			return true
		}
	}
	return false
}

func tidyLevelMatches(level map[string]string, values map[string]string) bool {
	for rawKey, rawExpected := range level {
		key := strings.TrimSpace(rawKey)
		expectedRaw := strings.TrimSpace(rawExpected)
		negativeKey := strings.HasPrefix(key, "!")
		if negativeKey {
			key = strings.TrimPrefix(key, "!")
		}
		actual := strings.ToUpper(strings.TrimSpace(values[key]))
		expectedValues := splitExpectedTidyValues(expectedRaw)
		if actual == "" {
			if negativeKey || allExpectedNegative(expectedValues) {
				continue
			}
			return false
		}
		matched := false
		for _, expected := range expectedValues {
			neg := strings.HasPrefix(expected, "!")
			expected = strings.TrimPrefix(expected, "!")
			contains := expected != "" && strings.Contains(actual, expected)
			if neg {
				if contains {
					return false
				}
				matched = true
				continue
			}
			if contains {
				matched = true
			}
		}
		if negativeKey {
			if matched {
				return false
			}
			continue
		}
		if !matched {
			return false
		}
	}
	return true
}

func splitExpectedTidyValues(value string) []string {
	var result []string
	for _, part := range strings.Split(value, ",") {
		part = strings.ToUpper(strings.TrimSpace(part))
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

func allExpectedNegative(values []string) bool {
	if len(values) == 0 {
		return false
	}
	for _, value := range values {
		if !strings.HasPrefix(value, "!") {
			return false
		}
	}
	return true
}

func (m organizeRecognizedMedia) tidyValues() map[string]string {
	return map[string]string{
		"type":             m.Type,
		"category":         m.Category,
		"resource_pix":     m.Video.ResourcePix,
		"resource_version": m.Video.ResourceVersion,
		"resource_source":  m.Video.ResourceSource,
		"resource_type":    m.Video.ResourceType,
		"resource_effect":  m.Video.ResourceEffect,
		"resource_team":    m.Video.ResourceTeam,
		"video_encode":     m.Video.VideoEncode,
		"audio_encode":     m.Video.AudioEncode,
		"fps":              m.Video.FPS,
		"season_num":       strconv.Itoa(m.Video.SeasonNum),
		"episode_num":      strconv.Itoa(m.Video.EpisodeNum),
		"season_episode":   m.Video.SeasonEpisode,
	}
}
