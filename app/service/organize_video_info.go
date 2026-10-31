package service

import (
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	pinyin "github.com/mozillazg/go-pinyin"
)

type organizeVideoInfo struct {
	OriginalName     string   `json:"original_name"`
	Ext              string   `json:"ext"`
	Name             string   `json:"name"`
	EnName           string   `json:"en_name"`
	NameAliases      []string `json:"name_aliases,omitempty"`
	Year             string   `json:"year"`
	TMDBID           string   `json:"tmdb_id"`
	Type             string   `json:"type"`
	SeasonNum        int      `json:"season_num,omitempty"`
	EpisodeNum       int      `json:"episode_num,omitempty"`
	SeasonEpisode    string   `json:"season_episode,omitempty"`
	SeasonExplicit   bool     `json:"-"`
	EpisodeExplicit  bool     `json:"-"`
	DiscNum          int      `json:"disc_num,omitempty"`
	ResourcePix      string   `json:"resource_pix,omitempty"`
	ResourceVersion  string   `json:"resource_version,omitempty"`
	ResourceSource   string   `json:"resource_source,omitempty"`
	ResourceType     string   `json:"resource_type,omitempty"`
	ResourceEffect   string   `json:"resource_effect,omitempty"`
	ResourceTeam     string   `json:"resource_team,omitempty"`
	VideoEncode      string   `json:"video_encode,omitempty"`
	AudioEncode      string   `json:"audio_encode,omitempty"`
	FPS              string   `json:"fps,omitempty"`
	SeasonName       string   `json:"season_name,omitempty"`
	SeasonYear       string   `json:"season_year,omitempty"`
	CustomRegexMatch string   `json:"custom_regex_match,omitempty"`
	FormatName       string   `json:"format_name"`
	ParentName       string   `json:"parent_name,omitempty"`
	GrandParentName  string   `json:"grand_parent_name,omitempty"`
	Size             int64    `json:"size,omitempty"`
}

type organizeReplacementRule struct {
	Old string
	New string
}

var (
	organizeZeroWidthPattern      = regexp.MustCompile(`[\x{200B}-\x{200D}\x{FEFF}]`)
	organizeMetadataTagPattern    = regexp.MustCompile(`(?i)\[(?:tmdb|douban|imdb|tvdb)[^\]]*\]`)
	organizeChineseNameYear       = regexp.MustCompile(`([\p{Han}]+.*?)\s*[\.\(\s]*(\d{4})`)
	organizeMixedNameYear         = regexp.MustCompile(`([\p{Han}]+.*?)\s*[\.\-]\s*([A-Za-z][A-Za-z.\s:'\-]+?)\s*[\.\(\s]*((?:19|20)\d{2})`)
	organizeEnglishNameYear       = regexp.MustCompile(`([A-Za-z][A-Za-z.\s:'\-]+?)\s*[\.\(\s]*((?:19|20)\d{2})`)
	organizeParenChineseNameYear  = regexp.MustCompile(`([\p{Han}].+?)\s*\((\d{4})\)`)
	organizeParenEnglishNameYear  = regexp.MustCompile(`([A-Za-z][A-Za-z.\s:'\-]+?)\s*\(((?:19|20)\d{2})\)`)
	organizeYearAny               = regexp.MustCompile(`(19|20)\d{2}`)
	organizeYearOnly              = regexp.MustCompile(`^\s*(?:19|20)\d{2}\s*$`)
	organizeTMDBIDPattern         = regexp.MustCompile(`(?i)(?:tmdb_?id[-=]|tmdb[-=])(\d+)`)
	organizeSeasonTextPattern     = regexp.MustCompile(`(?i)Season\s*(\d{1,3})`)
	organizeSeasonEpisodePattern  = regexp.MustCompile(`(?i)S(\d{1,3})E(?:P)?(\d{1,3})`)
	organizeSeasonOnlyPattern     = regexp.MustCompile(`(?i)(?:^|\.)S(\d{1,3})(?:\.|$)`)
	organizeEpisodeOnlyPattern    = regexp.MustCompile(`(?i)(?:^|\.)(?:E|EP|episode)(\d{1,3})(?:\.|$)`)
	organizeEpisodeWordPattern    = regexp.MustCompile(`(?i)episode(?:\s*|\.)(\d{1,3})`)
	organizeChineseSeasonPattern  = regexp.MustCompile(`第([一二三四五六七八九十百零\d]{1,3})季`)
	organizeChineseEpisodePattern = regexp.MustCompile(`第([一二三四五六七八九十百零\d]{1,5})[集话話]`)
	organizeFPSPattern            = regexp.MustCompile(`(?i)\d+(?:FPS|帧)`)
	organizeDiscPattern           = regexp.MustCompile(`(?i)(?:DISC|CD)(\d+)`)
	organizePixPattern            = regexp.MustCompile(`(?i)(2160p|1080p|720p|4k|8k)`)
	organizePixTokenPattern       = regexp.MustCompile(`(?i)(?:^|[._\s-])([a-z0-9]+)(?:$|[._\s-])`)
	organizeSourcePattern         = regexp.MustCompile(`(?i)(Blu[-.]?Ray|WEB[-.]?DL|WEB[-.]?Rip|HDTV|REMUX|BDRip|BRRip)`)
	organizeCodecPattern          = regexp.MustCompile(`(?i)(x26[45]|h26[45]|HEVC|AVC|VP9|AV1)`)
	organizeAudioPattern          = regexp.MustCompile(`(?i)(DTS(?:[-.]HD)?|LPCM|DDP|DD|EAC3|AC3|AAC|FLAC)(?:[.\s-]?(\d\.\d))?`)
	organizeTeamPattern           = regexp.MustCompile(`-([A-Za-z0-9][A-Za-z0-9._-]{1,32})$`)
	organizeQualityTrashPattern   = regexp.MustCompile(`(?i)(?:第[一二三四五六七八九十百千万\d]+[集话話]|第[一二三四五六七八九十百千万\d]+季|S\d{1,3}E\d{1,3}|EP?\d{1,3}|\d{3,4}[ip]|4k|8k|16k|Blu-?Ray|WEB-?DL|WEB-?RIP|HDTV|DVD|BD|UHD|REMUX|ENCODE|IMAX|Criterion\.Collection|CC|3D|REPACK|重置版|DC|导演剪辑版|Extended|HQ|高码)`)
	organizeSuffixPattern         = regexp.MustCompile(`(?i)\.(mp4|mkv|avi|mov|wmv|flv|ts|iso|rmvb|m4v|strm)$`)
	organizeChineseAliasPattern   = regexp.MustCompile(`[\p{Han}]+`)
	organizeTitleBracketPattern   = regexp.MustCompile(`[\[【({（][^\]】)}）]{1,80}[\]】)}）]`)
	organizeTitleTagKeyword       = regexp.MustCompile(`(?i)(发布|www\.|\.com|字幕|特效|双语|简繁|简中|繁中|中字|英字|国英|国语|国配|粤语|日语|韩语|英语|中英|内封|内嵌|外挂|音轨|多音|配音|声道|全\d+集|杜比|DDP|DTS|AAC|AC3|EAC3|Atmos|DoVi|Dolby|HDR|HDR10|SDR|HEVC|H\.?265|x265|x264|WEB[- .]?DL|Blu[- .]?Ray|REMUX|2160p|1080p|720p|4K|8K)`)
)

func newOrganizeVideoInfo(filePath string, size int64, cfg OrganizeConfigPayload) organizeVideoInfo {
	filePath = strings.ReplaceAll(strings.TrimSpace(filePath), "\\", "/")
	rawTMDBID := extractOrganizeTMDBID(filePath)
	name := stripOrganizeMetadataTags(path.Base(filePath))
	parent := stripOrganizeMetadataTags(path.Base(path.Dir(filePath)))
	grandParent := stripOrganizeMetadataTags(path.Base(path.Dir(path.Dir(filePath))))
	info := organizeVideoInfo{
		OriginalName:    name,
		Ext:             path.Ext(name),
		ParentName:      parent,
		GrandParentName: grandParent,
		Size:            size,
	}
	info.formatFilename(name, parseOrganizeReplacementRules(cfg.CustomWords))
	info.buildName()
	info.buildNameAliases()
	info.buildYear()
	info.buildTMDBID()
	if rawTMDBID != "" {
		info.TMDBID = rawTMDBID
	}
	info.buildSeasonEpisodeInfo()
	info.buildFPS()
	info.buildResourceInfo()
	info.buildDiscNum()
	info.buildEpisodeNumFinal()
	info.preferParentSeriesTitle()
	info.buildCustomMatch(cfg.CustomRegex)
	if info.Type == "" {
		if info.SeasonNum > 0 || info.EpisodeNum > 0 || info.SeasonExplicit || info.EpisodeExplicit {
			info.Type = "tv"
		} else {
			info.Type = "movie"
		}
	}
	return info
}

func stripOrganizeMetadataTags(value string) string {
	value = organizeMetadataTagPattern.ReplaceAllString(value, "")
	return strings.TrimSpace(value)
}

func (v *organizeVideoInfo) formatFilename(filename string, replacements []organizeReplacementRule) {
	filename = organizeZeroWidthPattern.ReplaceAllString(filename, "")
	for _, rule := range replacements {
		if strings.TrimSpace(rule.Old) == "" {
			continue
		}
		if re, err := regexp.Compile(rule.Old); err == nil {
			filename = re.ReplaceAllString(filename, rule.New)
		} else {
			filename = strings.ReplaceAll(filename, rule.Old, rule.New)
		}
	}
	filename = regexp.MustCompile(`[-_ ]+`).ReplaceAllString(filename, ".")
	filename = regexp.MustCompile(`\.+`).ReplaceAllString(filename, ".")
	filename = regexp.MustCompile(`([：:])\.`).ReplaceAllString(filename, "$1")
	filename = strings.Trim(filename, ".")
	filename = reformatOrganizeSeasonYear(filename)
	v.FormatName = filename
}

func reformatOrganizeSeasonYear(filename string) string {
	re := regexp.MustCompile(`(?i)(.*?)(S\d+\.?E(?:P)?\d+|E(?:P)?\d+)\.(\d{4})\.(.*)`)
	match := re.FindStringSubmatch(filename)
	if len(match) != 5 {
		return filename
	}
	return strings.TrimRight(match[1], ".") + "." + match[2] + "." + match[3] + "." + match[4]
}

func (v *organizeVideoInfo) buildName() {
	cleanTitle := func(source string) string {
		source = organizeSuffixPattern.ReplaceAllString(source, "")
		source = organizeSeasonOnlyPattern.ReplaceAllString(source, ".")
		return cleanOrganizeNameProbe(source)
	}
	cleanFormat := cleanTitle(v.FormatName)
	cleanParent := cleanTitle(v.ParentName)
	cleanGrandParent := cleanTitle(v.GrandParentName)
	for _, source := range []string{cleanFormat, cleanParent, cleanGrandParent, v.FormatName} {
		v.buildParenNameYear(source)
		v.buildMixedNameYear(source)
		v.buildChineseNameYear(source)
		v.buildEnglishNameYear(source)
		v.buildLeadingChineseName(source)
		v.buildEnglishName(source)
	}
	v.Name = strings.Trim(v.Name, ". ")
	v.EnName = strings.Join(strings.Fields(regexp.MustCompile(`(?i)[.：:]|S\d+E\d+|E\d+|EP\d+`).ReplaceAllString(v.EnName, " ")), " ")
}

func cleanOrganizeNameProbe(name string) string {
	if name == "" {
		return ""
	}
	name = cleanOrganizeTitleTags(name)
	name = organizeQualityTrashPattern.ReplaceAllString(name, "")
	name = regexp.MustCompile(`\.+`).ReplaceAllString(name, ".")
	return strings.Trim(name, ". ")
}

func cleanOrganizeTitleTags(name string) string {
	name = organizeTitleBracketPattern.ReplaceAllStringFunc(name, func(tag string) string {
		inner := strings.TrimSpace(strings.Trim(tag, "[]【】(){}（）"))
		if organizeYearOnly.MatchString(inner) {
			return tag
		}
		if organizeTitleTagKeyword.MatchString(inner) {
			return "."
		}
		return "." + inner + "."
	})
	name = regexp.MustCompile(`\.+`).ReplaceAllString(name, ".")
	return strings.Trim(name, ". -_")
}

func (v *organizeVideoInfo) buildMixedNameYear(name string) {
	if v.Name != "" && v.EnName != "" && v.Year != "" {
		return
	}
	match := organizeMixedNameYear.FindStringSubmatch(name)
	if len(match) == 4 {
		if v.Name == "" {
			v.Name = strings.TrimSpace(match[1])
		}
		if v.EnName == "" {
			v.EnName = strings.TrimSpace(match[2])
		}
		if v.Year == "" {
			v.Year = match[3]
		}
	}
}

func (v *organizeVideoInfo) buildChineseNameYear(name string) {
	match := organizeChineseNameYear.FindStringSubmatch(name)
	if len(match) == 3 {
		if v.Name == "" {
			v.Name = strings.TrimSpace(match[1])
		}
		if v.Year == "" {
			v.Year = match[2]
		}
	}
}

func (v *organizeVideoInfo) buildEnglishNameYear(name string) {
	match := organizeEnglishNameYear.FindStringSubmatch(name)
	if len(match) == 3 {
		if v.EnName == "" {
			v.EnName = strings.TrimSpace(match[1])
		}
		if v.Year == "" {
			v.Year = match[2]
		}
	}
}

func (v *organizeVideoInfo) buildParenNameYear(name string) {
	if match := organizeParenChineseNameYear.FindStringSubmatch(name); len(match) == 3 {
		if v.Name == "" {
			v.Name = strings.TrimSpace(match[1])
		}
		if v.Year == "" {
			v.Year = match[2]
		}
	}
	if match := organizeParenEnglishNameYear.FindStringSubmatch(name); len(match) == 3 {
		if v.EnName == "" {
			v.EnName = strings.TrimSpace(match[1])
		}
		if v.Year == "" {
			v.Year = match[2]
		}
	}
}

func (v *organizeVideoInfo) buildLeadingChineseName(name string) {
	if v.Name != "" || v.EnName != "" {
		return
	}
	match := regexp.MustCompile(`^[\p{Han}]+`).FindString(name)
	if match != "" && !strings.Contains(match, "整理") && !strings.Contains(match, "刮削") {
		v.Name = match
	}
}

func (v *organizeVideoInfo) buildEnglishName(name string) {
	if v.EnName != "" {
		return
	}
	normalized := organizeSuffixPattern.ReplaceAllString(strings.ReplaceAll(name, "_", "."), "")
	parts := strings.Split(normalized, ".")
	var title []string
	blacklist := map[string]bool{"WEB": true, "DL": true, "RIP": true, "BLURAY": true, "BD": true, "UHD": true, "HDTV": true, "REMUX": true, "ENCODE": true, "AMZN": true, "NF": true, "DSNP": true, "HMAX": true, "ATVP": true, "GAGAOOLALA": true}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		upper := strings.ToUpper(part)
		if blacklist[upper] {
			break
		}
		if organizeYearAny.MatchString(part) || findOrganizePix(part) != "" || organizeSeasonEpisodePattern.MatchString(part) || organizeSourcePattern.MatchString(part) || organizeCodecPattern.MatchString(part) {
			break
		}
		if strings.ContainsAny(upper, "[]{}()") || strings.ContainsFunc(part, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			break
		}
		if regexp.MustCompile(`^[A-Za-z][A-Za-z'-]*$`).MatchString(part) {
			title = append(title, part)
			continue
		}
		break
	}
	if len(title) > 0 {
		v.EnName = strings.Join(title, " ")
	}
}

func (v *organizeVideoInfo) buildNameAliases() {
	v.NameAliases = organizeChineseAliasPattern.FindAllString(v.FormatName, -1)
}

func (v *organizeVideoInfo) buildYear() {
	if v.Year != "" {
		return
	}
	for _, source := range []string{v.OriginalName, v.FormatName, v.ParentName, v.GrandParentName} {
		if match := organizeYearAny.FindString(source); match != "" {
			v.Year = match
			return
		}
	}
}

func (v *organizeVideoInfo) buildTMDBID() {
	for _, source := range []string{v.FormatName, v.ParentName, v.GrandParentName} {
		if id := extractOrganizeTMDBID(source); id != "" {
			v.TMDBID = id
			return
		}
	}
}

func extractOrganizeTMDBID(value string) string {
	if match := organizeTMDBIDPattern.FindStringSubmatch(value); len(match) == 2 {
		return strings.TrimSpace(match[1])
	}
	return ""
}

func (v *organizeVideoInfo) buildSeasonEpisodeInfo() {
	for _, source := range []string{v.FormatName, v.ParentName} {
		if match := organizeSeasonTextPattern.FindStringSubmatch(source); len(match) == 2 && !v.SeasonExplicit {
			v.SeasonNum = atoiDefault(match[1], 0)
			v.SeasonExplicit = true
		}
		if match := organizeSeasonEpisodePattern.FindStringSubmatch(source); len(match) == 3 {
			if !v.SeasonExplicit {
				v.SeasonNum = atoiDefault(match[1], 0)
				v.SeasonExplicit = true
			}
			if !v.EpisodeExplicit {
				v.EpisodeNum = atoiDefault(match[2], 0)
				v.EpisodeExplicit = true
			}
		}
		if match := organizeSeasonOnlyPattern.FindStringSubmatch(source); len(match) == 2 && !v.SeasonExplicit {
			v.SeasonNum = atoiDefault(match[1], 0)
			v.SeasonExplicit = true
		}
		if match := organizeEpisodeWordPattern.FindStringSubmatch(source); len(match) == 2 && !v.EpisodeExplicit {
			v.EpisodeNum = atoiDefault(match[1], 0)
			v.EpisodeExplicit = true
		}
		if match := organizeEpisodeOnlyPattern.FindStringSubmatch(source); len(match) == 2 && !v.EpisodeExplicit {
			v.EpisodeNum = atoiDefault(match[1], 0)
			v.EpisodeExplicit = true
		}
		if match := organizeChineseSeasonPattern.FindStringSubmatch(source); len(match) == 2 && !v.SeasonExplicit {
			v.SeasonNum = chineseNumberToInt(match[1])
			v.SeasonExplicit = true
		}
		if match := organizeChineseEpisodePattern.FindStringSubmatch(source); len(match) == 2 && !v.EpisodeExplicit {
			v.EpisodeNum = chineseNumberToInt(match[1])
			v.EpisodeExplicit = true
		}
	}
	if !v.EpisodeExplicit {
		v.buildPlainEpisodeNumber()
	}
}

func (v *organizeVideoInfo) buildPlainEpisodeNumber() {
	source := v.FormatName
	if year := organizeYearAny.FindStringIndex(source); len(year) == 2 {
		source = source[year[1]:]
	}
	cleaned := cleanOrganizeNameProbe(source)
	cleaned = strings.Trim(cleaned, ". ")
	if regexp.MustCompile(`^\d{1,4}$`).MatchString(cleaned) {
		v.EpisodeNum, _ = strconv.Atoi(cleaned)
		v.EpisodeExplicit = true
	}
}

func (v *organizeVideoInfo) buildEpisodeNumFinal() {
	if v.EpisodeExplicit && v.SeasonNum == 0 && !v.SeasonExplicit {
		v.SeasonNum = 1
	}
	if (v.SeasonNum > 0 || v.SeasonExplicit) && v.EpisodeExplicit {
		v.SeasonEpisode = "S" + leftPad2(v.SeasonNum) + "E" + leftPad2(v.EpisodeNum)
	}
}

func (v *organizeVideoInfo) preferParentSeriesTitle() {
	if !v.EpisodeExplicit || v.ParentName == "" {
		return
	}
	if isGenericOrganizeSourceDir(v.ParentName) {
		v.preferFilenameBilingualTitle()
		v.Type = "tv"
		v.buildEpisodeNumFinal()
		return
	}
	parent := v.ParentName
	if looksLikeOrganizeSeasonDir(parent) && strings.TrimSpace(v.GrandParentName) != "" {
		parent = v.GrandParentName
	}
	parent = cleanOrganizeNameProbe(parent)
	parent = regexp.MustCompile(`\(\d{4}\).*$`).ReplaceAllString(parent, "")
	parent = strings.TrimSpace(strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(parent))
	if title := firstOrganizeParentChineseTitle(parent); title != "" {
		v.Name = title
	}
	if v.EnName == "" {
		if match := regexp.MustCompile(`([A-Za-z][A-Za-z\s:\-]+)$`).FindStringSubmatch(parent); len(match) == 2 {
			v.EnName = strings.TrimSpace(match[1])
		}
	}
	v.Type = "tv"
	v.buildEpisodeNumFinal()
}

func (v *organizeVideoInfo) preferFilenameBilingualTitle() {
	seasonIndex := organizeSeasonEpisodePattern.FindStringIndex(v.FormatName)
	if len(seasonIndex) != 2 || seasonIndex[0] <= 0 {
		return
	}
	prefix := strings.TrimRight(v.FormatName[:seasonIndex[0]], ". _-")
	match := regexp.MustCompile(`^([\p{Han}]+)[._ -]+([A-Za-z][A-Za-z .'-]*)$`).FindStringSubmatch(prefix)
	if len(match) != 3 {
		return
	}
	english := strings.Join(strings.Fields(strings.NewReplacer(".", " ", "_", " ").Replace(match[2])), " ")
	if english == "" {
		return
	}
	v.Name = strings.TrimSpace(match[1])
	v.EnName = english
}

func isGenericOrganizeSourceDir(value string) bool {
	key := normalizeOrganizeTMDBGroupKey(value)
	switch key {
	case "整理", "待整理", "下载", "轉存", "转存", "媒体", "影视", "电影", "电视剧", "电视剧集", "tv", "movie", "movies":
		return true
	}
	return strings.Contains(key, "整理") || strings.Contains(key, "下载") || strings.Contains(key, "转存")
}

func firstOrganizeParentChineseTitle(parent string) string {
	for _, pattern := range []string{`《([^》]{1,80})》`, `「([^」]{1,80})」`, `『([^』]{1,80})』`} {
		if match := regexp.MustCompile(pattern).FindStringSubmatch(parent); len(match) == 2 {
			title := strings.TrimSpace(match[1])
			if title != "" && !isGenericOrganizeParentText(title) {
				return title
			}
		}
	}
	for _, match := range organizeChineseAliasPattern.FindAllString(parent, -1) {
		match = strings.TrimSpace(match)
		if match == "" || isGenericOrganizeParentText(match) {
			continue
		}
		return match
	}
	return ""
}

func isGenericOrganizeParentText(value string) bool {
	switch value {
	case "\u642c\u8fd0", "\u642c\u904b", "\u56fd\u4ea7", "\u570b\u7522", "\u56fd\u4ea7\u52a8\u6f2b", "\u570b\u7522\u52d5\u6f2b", "\u52a8\u6f2b", "\u52d5\u6f2b":
		return true
	}
	switch value {
	case "高清剧集网发布", "高清剧集网", "发布", "国语配音", "中文字幕", "国语", "配音", "中字", "字幕":
		return true
	}
	return strings.Contains(value, "发布") || strings.Contains(value, "字幕") || strings.Contains(value, "配音")
}

func (v *organizeVideoInfo) buildFPS() {
	v.FPS = organizeFPSPattern.FindString(v.FormatName)
}

func (v *organizeVideoInfo) buildDiscNum() {
	if match := organizeDiscPattern.FindStringSubmatch(v.FormatName); len(match) == 2 {
		v.DiscNum = atoiDefault(match[1], 0)
	}
}

func (v *organizeVideoInfo) buildResourceInfo() {
	source := v.FormatName
	if match := organizeAudioPattern.FindStringSubmatch(source); len(match) >= 2 {
		v.AudioEncode = strings.ToUpper(match[1])
		if len(match) >= 3 && strings.TrimSpace(match[2]) != "" {
			v.AudioEncode += "." + match[2]
		}
	}
	if match := findOrganizePix(source); match != "" {
		v.ResourcePix = normalizeOrganizePix(match)
	}
	if match := organizeSourcePattern.FindString(source); match != "" {
		v.ResourceSource = normalizeOrganizeSource(match)
	}
	if match := organizeCodecPattern.FindString(source); match != "" {
		v.ResourceType = normalizeOrganizeCodec(match)
		v.VideoEncode = v.ResourceType
	}
	var effects []string
	for _, rule := range []struct {
		pattern string
		name    string
	}{
		{`(?i)(?:\.|^)(DV|DoVi|Dolby\.Vision)(?:\.|$)`, "DV"},
		{`(?i)(?:\.|^)(HDR|HDR10|HDR10\+|HDR10Plus|HLG)(?:\.|$)`, "HDR"},
		{`(?i)(?:\.|^)IMAX(?:\.|$)`, "IMAX"},
		{`(?i)Criterion\.Collection|(?:\.|^)CC(?:\.|$)`, "CC"},
		{`(?i)(?:\.|^)3D(?:\.|$)`, "3D"},
		{`(?i)REPACK|重置版`, "REPACK"},
		{`(?i)(?:\.|^)DC(?:\.|$)|导演剪辑版`, "DC"},
		{`(?i)Extended`, "Extended"},
		{`(?i)(?:\.|^)HQ(?:\.|$)|高码`, "HQ"},
		{`(?i)2K\.REMASTERED`, "2K.REMASTERED"},
	} {
		if regexp.MustCompile(rule.pattern).MatchString(source) {
			effects = append(effects, rule.name)
		}
	}
	v.ResourceEffect = strings.Join(uniqueStrings(effects), ".")
	if match := organizeTeamPattern.FindStringSubmatch(strings.TrimSuffix(source, v.Ext)); len(match) == 2 {
		v.ResourceTeam = strings.Trim(match[1], ".-_ ")
	}
}

func (v *organizeVideoInfo) buildCustomMatch(pattern string) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || v.FormatName == "" {
		return
	}
	if re, err := regexp.Compile("(?i)" + pattern); err == nil {
		v.CustomRegexMatch = re.FindString(v.FormatName)
	}
}

func (v organizeVideoInfo) title() string {
	if strings.TrimSpace(v.Name) != "" {
		return strings.TrimSpace(v.Name)
	}
	return strings.TrimSpace(v.EnName)
}

func (v organizeVideoInfo) toMap() map[string]any {
	season := 0
	seasonPadded := ""
	if v.SeasonNum > 0 || v.SeasonExplicit {
		season = v.SeasonNum
		seasonPadded = leftPad2(v.SeasonNum)
	}
	part := ""
	if v.DiscNum > 0 {
		part = "CD" + strconv.Itoa(v.DiscNum)
	}
	payload := map[string]any{
		"title":              v.title(),
		"year":               v.Year,
		"tmdb_id":            v.TMDBID,
		"first_letter":       firstOrganizeLetter(v.title()),
		"resource_pix":       v.ResourcePix,
		"resource_type":      v.ResourceType,
		"resource_source":    v.ResourceSource,
		"resource_effect":    v.ResourceEffect,
		"resource_team":      v.ResourceTeam,
		"resource_version":   v.ResourceVersion,
		"video_encode":       v.VideoEncode,
		"audio_encode":       v.AudioEncode,
		"fps":                v.FPS,
		"season_num":         v.SeasonNum,
		"episode_num":        v.EpisodeNum,
		"season_episode":     v.SeasonEpisode,
		"disc_num":           v.DiscNum,
		"custom_regex_match": v.CustomRegexMatch,
		"ext":                strings.TrimPrefix(v.Ext, "."),
		"fileExt":            v.Ext,
		"file_ext":           v.Ext,
		"videoFormat":        v.ResourcePix,
		"video_format":       v.ResourcePix,
		"season":             season,
		"season_padded":      seasonPadded,
		"episode":            v.EpisodeNum,
		"part":               part,
	}
	return payload
}

func (v organizeVideoInfo) jsonString() string {
	data, _ := json.Marshal(v)
	return string(data)
}

func parseOrganizeReplacementRules(text string) []organizeReplacementRule {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var jsonRules []struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := json.Unmarshal([]byte(text), &jsonRules); err == nil {
		rules := make([]organizeReplacementRule, 0, len(jsonRules))
		for _, item := range jsonRules {
			rules = append(rules, organizeReplacementRule{Old: item.Old, New: item.New})
		}
		return rules
	}
	var rules []organizeReplacementRule
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=>", 2)
		if len(parts) != 2 {
			parts = strings.SplitN(line, "=", 2)
		}
		if len(parts) == 2 {
			rules = append(rules, organizeReplacementRule{Old: strings.TrimSpace(parts[0]), New: strings.TrimSpace(parts[1])})
		}
	}
	return rules
}

func normalizeOrganizePix(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "4k" {
		return "2160p"
	}
	return value
}

func findOrganizePix(source string) string {
	if match := organizePixPattern.FindString(source); match != "" {
		return match
	}
	for _, match := range organizePixTokenPattern.FindAllStringSubmatch(source, -1) {
		if len(match) < 2 {
			continue
		}
		ocr := strings.NewReplacer("o", "0", "i", "1", "l", "1").Replace(strings.ToLower(match[1]))
		switch ocr {
		case "2160p", "1080p", "720p":
			return ocr
		}
	}
	return ""
}

func normalizeOrganizeSource(value string) string {
	value = strings.ToLower(strings.NewReplacer("-", "", ".", "").Replace(value))
	switch value {
	case "bluray":
		return "BluRay"
	case "webdl":
		return "WEB-DL"
	case "webrip":
		return "WEBRip"
	case "bdrip":
		return "BDRip"
	case "brrip":
		return "BRRip"
	case "remux":
		return "REMUX"
	case "hdtv":
		return "HDTV"
	}
	return value
}

func normalizeOrganizeCodec(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	switch value {
	case "X264", "H264", "AVC":
		return "x264"
	case "X265", "H265", "HEVC":
		return "x265"
	case "AV1":
		return "AV1"
	case "VP9":
		return "VP9"
	}
	return value
}

func firstOrganizeLetter(value string) string {
	value = strings.TrimLeft(value, "?？!！:： ")
	for _, r := range value {
		if unicode.Is(unicode.Han, r) {
			args := pinyin.NewArgs()
			args.Style = pinyin.FirstLetter
			letters := pinyin.Pinyin(string(r), args)
			if len(letters) > 0 && len(letters[0]) > 0 && letters[0][0] != "" {
				return strings.ToUpper(letters[0][0])
			}
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "X"
}

func chineseNumberToInt(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if n, err := strconv.Atoi(value); err == nil {
		return n
	}
	mapper := map[rune]int{'零': 0, '一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	total := 0
	current := 0
	for _, r := range value {
		switch r {
		case '百':
			if current == 0 {
				current = 1
			}
			total += current * 100
			current = 0
		case '十':
			if current == 0 {
				current = 1
			}
			total += current * 10
			current = 0
		default:
			current = mapper[r]
		}
	}
	return total + current
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	var result []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}
