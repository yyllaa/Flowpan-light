package service

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type organizeCategoryRuleSet struct {
	Movie []organizeNamedCategoryRule
	TV    []organizeNamedCategoryRule
}

type organizeNamedCategoryRule struct {
	Name string
	Rule map[string]any
}

type organizeCategoryMatch struct {
	Category string
	CID      int64
	CIDText  string
}

var organizeCountryLanguageFallback = map[string]map[string]bool{
	"CN": {"ZH": true, "CN": true, "BO": true, "ZA": true},
	"TW": {"ZH": true, "CN": true, "BO": true, "ZA": true},
	"HK": {"ZH": true, "CN": true, "BO": true, "ZA": true},
	"JP": {"JA": true, "JP": true, "JPN": true},
	"KR": {"KO": true, "KR": true, "KOR": true},
	"KP": {"KO": true, "KP": true},
	"TH": {"TH": true},
	"IN": {"HI": true, "TA": true, "TE": true, "ML": true, "BN": true, "MR": true},
	"SG": {"ZH": true, "EN": true, "MS": true, "TA": true},
}

var organizeGenreIDNameMap = map[string][]string{
	"16":    {"16", "动画", "ANIMATION"},
	"99":    {"99", "纪录", "纪录片", "DOCUMENTARY"},
	"10762": {"10762", "儿童", "KIDS"},
	"10764": {"10764", "真人秀", "REALITY"},
	"10767": {"10767", "脱口秀", "TALK"},
}

var (
	organizeAnimationHintPattern = regexp.MustCompile(`(?i)(动画|动漫|国漫|日番|日漫|番剧|anime|animation|animated|bangumi|baha|at-?x|crunchyroll|\bani\b)`)
	organizeChineseOriginHint    = regexp.MustCompile(`(?i)(国漫|国产|华语|大陆|内地|中国|港剧|台剧|港片|台片|\bCN\b|\bCHN\b)`)
	organizeJapaneseOriginHint   = regexp.MustCompile(`(?i)(日番|日漫|日本|日剧|\bJP\b|\bJPN\b)`)
	organizeKoreanOriginHint     = regexp.MustCompile(`(?i)(韩剧|韩国|\bKR\b|\bKOR\b|\bKP\b)`)
	organizeWesternOriginHint    = regexp.MustCompile(`(?i)(欧美|美剧|英剧|美国|英国|\bUS\b|\bUSA\b|\bUK\b|\bGB\b|\bFR\b|\bDE\b|\bES\b|\bIT\b|\bNL\b|\bPT\b|\bRU\b)`)
	organizeJapaneseScriptHint   = regexp.MustCompile(`[\p{Hiragana}\p{Katakana}]`)
	organizeKoreanScriptHint     = regexp.MustCompile(`\p{Hangul}`)
)

func parseOrganizeCategoryRules(text string) (organizeCategoryRuleSet, error) {
	var rules organizeCategoryRuleSet
	if strings.TrimSpace(text) == "" {
		return rules, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return rules, err
	}
	doc := root.Content
	if len(doc) == 0 || doc[0].Kind != yaml.MappingNode {
		return rules, nil
	}
	for i := 0; i+1 < len(doc[0].Content); i += 2 {
		key := strings.TrimSpace(doc[0].Content[i].Value)
		switch key {
		case "movie":
			rules.Movie = parseOrganizeCategorySection(doc[0].Content[i+1])
		case "tv":
			rules.TV = parseOrganizeCategorySection(doc[0].Content[i+1])
		}
	}
	return rules, nil
}

func validateOrganizeCategoryRulesStructure(text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return fmt.Errorf("invalid category rules: %w", err)
	}
	doc := root.Content
	if len(doc) == 0 {
		return nil
	}
	if doc[0].Kind != yaml.MappingNode {
		return fmt.Errorf("invalid category rules: root must be a mapping")
	}
	for i := 0; i+1 < len(doc[0].Content); i += 2 {
		key := strings.TrimSpace(doc[0].Content[i].Value)
		value := doc[0].Content[i+1]
		if key != "movie" && key != "tv" {
			return fmt.Errorf("invalid category rules: unexpected top-level key %q", key)
		}
		if value == nil || value.Kind != yaml.MappingNode {
			return fmt.Errorf("invalid category rules: %s must be a mapping", key)
		}
		for j := 0; j+1 < len(value.Content); j += 2 {
			name := strings.TrimSpace(value.Content[j].Value)
			rule := value.Content[j+1]
			if name == "" {
				return fmt.Errorf("invalid category rules: empty category name")
			}
			if rule == nil || rule.Kind != yaml.MappingNode {
				return fmt.Errorf("invalid category rules: %s.%s must be a mapping", key, name)
			}
		}
	}
	return nil
}

func protectOrganizeCategoryCIDLoss(current string, next string) error {
	current115 := countOrganizeCategoryCIDKeys(current)
	next115 := countOrganizeCategoryCIDKeys(next)
	if current115 > 0 && next115 < current115 {
		return fmt.Errorf("category rules dropped cid115 entries: %d -> %d", current115, next115)
	}
	return nil
}

func countOrganizeCategoryCIDKeys(text string) int {
	count := 0
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		key, _, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "cid", "cid115", "cid_115":
			count++
		}
	}
	return count
}

func parseOrganizeCategorySection(node *yaml.Node) []organizeNamedCategoryRule {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	var result []organizeNamedCategoryRule
	for i := 0; i+1 < len(node.Content); i += 2 {
		name := strings.TrimSpace(node.Content[i].Value)
		rule := map[string]any{}
		_ = node.Content[i+1].Decode(&rule)
		result = append(result, organizeNamedCategoryRule{Name: name, Rule: rule})
	}
	return result
}

func matchOrganizeCategory(rules organizeCategoryRuleSet, media organizeRecognizedMedia) organizeCategoryMatch {
	return matchOrganizeCategoryForProvider(rules, media, "115")
}

func matchOrganizeCategoryForProvider(rules organizeCategoryRuleSet, media organizeRecognizedMedia, provider string) organizeCategoryMatch {
	source := rules.Movie
	if media.Type == "tv" {
		source = rules.TV
	}
	for _, item := range source {
		if organizeCategoryRuleMatches(item.Rule, media) {
			cidText := firstOrganizeCIDForProvider(item.Rule, provider)
			cid, _ := strconv.ParseInt(cidText, 10, 64)
			return organizeCategoryMatch{Category: item.Name, CID: cid, CIDText: cidText}
		}
	}
	return organizeCategoryMatch{}
}

func organizeCategoryRuleMatches(rule map[string]any, media organizeRecognizedMedia) bool {
	return organizeCategoryRuleMatchesDepth(rule, media, 0)
}

func organizeCategoryRuleMatchesDepth(rule map[string]any, media organizeRecognizedMedia, depth int) bool {
	if len(rule) == 0 {
		return true
	}
	tmdb := media.TMDB
	for field, rawValue := range rule {
		field = strings.TrimSpace(field)
		if isOrganizeCategoryMetadataField(field) || strings.TrimSpace(anyToString(rawValue)) == "" {
			continue
		}
		switch strings.ToLower(field) {
		case "any", "or":
			if !matchAnyOrganizeCategoryRule(rawValue, media, depth+1) {
				return false
			}
			continue
		case "name_regex":
			re, err := regexp.Compile("(?i)" + anyToString(rawValue))
			if err != nil || !matchOrganizeNameRegex(re, media) {
				return false
			}
			continue
		case "year":
			if !matchOrganizeYearRule(anyToString(rawValue), firstNonEmpty(tmdb.Year, media.Year, media.Video.Year)) {
				return false
			}
			continue
		case "genre_ids":
			if !matchOrganizeGenreRule(rawValue, tmdb.GenreIDs, media) {
				return false
			}
			continue
		}
		values := tmdbValuesForOrganizeField(field, tmdb)
		if len(values) == 0 {
			if (field == "origin_country" || field == "production_countries") && organizeCountryFallbackMatches(splitOrganizeValues(rawValue), media) {
				continue
			}
			return false
		}
		if !intersectsStringSet(splitOrganizeValues(rawValue), values) {
			if field == "origin_country" && organizeCountryFallbackMatches(splitOrganizeValues(rawValue), media) {
				continue
			}
			return false
		}
	}
	return true
}

func matchAnyOrganizeCategoryRule(value any, media organizeRecognizedMedia, depth int) bool {
	if depth > 4 {
		return false
	}
	for _, rule := range organizeRuleList(value) {
		if organizeCategoryRuleMatchesDepth(rule, media, depth) {
			return true
		}
	}
	return false
}

func organizeRuleList(value any) []map[string]any {
	switch typed := value.(type) {
	case []any:
		result := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if rule, ok := item.(map[string]any); ok {
				result = append(result, rule)
			}
		}
		return result
	case []map[string]any:
		return typed
	case map[string]any:
		return []map[string]any{typed}
	default:
		return nil
	}
}

func matchOrganizeNameRegex(re *regexp.Regexp, media organizeRecognizedMedia) bool {
	candidates := []string{
		media.TMDB.Title,
		media.TMDB.EnTitle,
		media.Title,
		media.Video.Name,
		media.Video.EnName,
		media.Video.OriginalName,
		media.Video.FormatName,
	}
	candidates = append(candidates, media.Video.NameAliases...)
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) != "" && re.MatchString(candidate) {
			return true
		}
	}
	return false
}

func isOrganizeCIDField(field string) bool {
	switch strings.ToLower(field) {
	case "cid", "cid115", "cid_115", "cid139", "cid_139", "cid123", "cid_123":
		return true
	}
	return false
}

func isOrganizeCategoryMetadataField(field string) bool {
	field = strings.ToLower(strings.TrimSpace(field))
	if isOrganizeCIDField(field) {
		return true
	}
	switch field {
	case "path", "path115", "path_115", "path139", "path_139", "path123", "path_123":
		return true
	}
	return false
}

func firstOrganizeCIDForProvider(rule map[string]any, provider string) string {
	keys := []string{"cid115", "cid_115", "cid"}
	for _, key := range keys {
		if value := strings.TrimSpace(anyToString(rule[key])); value != "" {
			return value
		}
	}
	return ""
}

func matchOrganizeYearRule(rule string, year string) bool {
	rule = strings.TrimSpace(rule)
	year = strings.TrimSpace(year)
	if rule == "" || year == "" {
		return false
	}
	if strings.Contains(rule, "-") {
		parts := strings.SplitN(rule, "-", 2)
		start, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
		end, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		value, _ := strconv.Atoi(year)
		return start <= value && value <= end
	}
	for _, value := range strings.Split(rule, ",") {
		if strings.TrimSpace(value) == year {
			return true
		}
	}
	return false
}

func matchOrganizeGenreRule(rule any, genreIDs []string, media organizeRecognizedMedia) bool {
	expected := map[string]bool{}
	for _, value := range splitOrganizeValues(rule) {
		expected[value] = true
		for _, mapped := range organizeGenreIDNameMap[value] {
			expected[strings.ToUpper(mapped)] = true
		}
	}
	for _, id := range genreIDs {
		if expected[strings.ToUpper(strings.TrimSpace(id))] {
			return true
		}
		for _, mapped := range organizeGenreIDNameMap[strings.TrimSpace(id)] {
			if expected[strings.ToUpper(mapped)] {
				return true
			}
		}
	}
	if len(genreIDs) == 0 && expected["16"] && organizeMediaLooksAnimated(media) {
		return true
	}
	return false
}

func tmdbValuesForOrganizeField(field string, tmdb organizeTMDBInfo) []string {
	switch field {
	case "origin_country":
		return uniqueStrings(append(upperList(tmdb.OriginCountry), upperList(tmdb.ProductionCountries)...))
	case "production_countries":
		return uniqueStrings(append(upperList(tmdb.ProductionCountries), upperList(tmdb.OriginCountry)...))
	case "original_language":
		return upperList([]string{tmdb.OriginalLanguage})
	case "type":
		return upperList([]string{tmdb.Type})
	}
	return upperList(tmdb.Extra[field])
}

func organizeLanguageFallbackMatches(configValues []string, tmdb organizeTMDBInfo) bool {
	language := strings.ToUpper(strings.TrimSpace(tmdb.OriginalLanguage))
	if language == "" {
		return false
	}
	for _, country := range configValues {
		if organizeCountryLanguageFallback[country][language] {
			return true
		}
	}
	return false
}

func organizeCountryFallbackMatches(configValues []string, media organizeRecognizedMedia) bool {
	if organizeLanguageFallbackMatches(configValues, media.TMDB) {
		return true
	}
	text := organizeCategoryCandidateText(media)
	if text == "" {
		return false
	}
	for _, country := range configValues {
		switch country {
		case "CN", "TW", "HK":
			if organizeChineseOriginHint.MatchString(text) {
				return true
			}
		case "JP":
			if organizeJapaneseOriginHint.MatchString(text) || organizeJapaneseScriptHint.MatchString(text) {
				return true
			}
		case "KR", "KP":
			if organizeKoreanOriginHint.MatchString(text) || organizeKoreanScriptHint.MatchString(text) {
				return true
			}
		case "US", "FR", "GB", "DE", "ES", "IT", "NL", "PT", "RU", "UK":
			if organizeWesternOriginHint.MatchString(text) {
				return true
			}
		}
	}
	return false
}

func organizeMediaLooksAnimated(media organizeRecognizedMedia) bool {
	if len(media.TMDB.GenreIDs) > 0 {
		return matchOrganizeGenreRule("16", media.TMDB.GenreIDs, organizeRecognizedMedia{})
	}
	return organizeAnimationHintPattern.MatchString(organizeCategoryCandidateText(media))
}

func organizeCategoryCandidateText(media organizeRecognizedMedia) string {
	values := []string{
		media.Title,
		media.TMDB.Title,
		media.TMDB.EnTitle,
		media.TMDB.Overview,
		media.Video.Name,
		media.Video.EnName,
		media.Video.OriginalName,
		media.Video.FormatName,
		media.Video.ParentName,
		media.Video.GrandParentName,
	}
	values = append(values, media.Video.NameAliases...)
	return strings.Join(values, " ")
}

func splitOrganizeValues(value any) []string {
	var raw []string
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			raw = append(raw, anyToString(item))
		}
	case []string:
		raw = append(raw, typed...)
	default:
		raw = strings.Split(anyToString(value), ",")
	}
	var result []string
	for _, item := range raw {
		item = strings.ToUpper(strings.TrimSpace(item))
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

func intersectsStringSet(expected []string, actual []string) bool {
	set := map[string]bool{}
	for _, value := range expected {
		set[strings.ToUpper(strings.TrimSpace(value))] = true
	}
	for _, value := range actual {
		if set[strings.ToUpper(strings.TrimSpace(value))] {
			return true
		}
	}
	return false
}

func upperList(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToUpper(strings.TrimSpace(value))
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func anyToString(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return strings.TrimSpace(strings.Trim(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(toJSONish(typed)), "\n", ","), " ", ""), "[]"))
	}
}

func toJSONish(value any) string {
	switch typed := value.(type) {
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, toJSONish(item))
		}
		return strings.Join(parts, ",")
	default:
		return fmt.Sprint(value)
	}
}
