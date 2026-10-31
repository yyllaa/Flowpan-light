package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type organizeRecognizedMedia struct {
	Video          organizeVideoInfo `json:"video_info"`
	TMDB           organizeTMDBInfo  `json:"tmdb_info"`
	Type           string            `json:"type"`
	Title          string            `json:"title"`
	Year           string            `json:"year"`
	TMDBID         string            `json:"tmdb_id"`
	Category       string            `json:"category,omitempty"`
	CategoryCID    int64             `json:"category_cid,omitempty"`
	DirName        string            `json:"dir_name"`
	FileName       string            `json:"file_name"`
	SeasonDirName  string            `json:"season_dir_name,omitempty"`
	EpisodeName    string            `json:"episode_name,omitempty"`
	EpisodeTMDBID  string            `json:"episode_tmdb_id,omitempty"`
	EpisodeAirDate string            `json:"episode_air_date,omitempty"`
}

type organizePlan struct {
	Info             organizeRecognizedMedia
	TargetBaseID     int64
	TargetBasePath   string
	TargetParentID   int64
	TargetParentPath string
	TargetName       string
	TargetPath       string
	RenameTo         string
	Existing         p115.Entry
	TidyDecision     organizeTidyDecision
}

type organizeDirCacheEntry struct {
	ID   int64
	Path string
}

type organizeRuntime struct {
	cfg                 OrganizeConfigPayload
	paths               core.Paths
	logf                func(string, ...any)
	mediaExts           map[string]bool
	sidecarExts         map[string]bool
	categoryRules       organizeCategoryRuleSet
	tidyRules           []organizeNamedTidyRule
	tmdb                *organizeTMDBClient
	ai                  *organizeAIClient
	aiCfg               AIConfigPayload
	aiCircuit           *organizeAICircuit
	dirCache            map[string]organizeDirCacheEntry
	entryCache          map[int64]map[string]p115.Entry
	tmdbGroupCache      map[string]organizeTMDBInfo
	tmdbGroupFailures   map[string]int
	recognitionFailures map[string]error
	aiGroupCache        map[string]organizeAIResult
	aiGroupFailures     map[string]int
	tmdbGroupLogged     map[string]bool
	aiGroupLogged       map[string]bool
}

type organizeAICircuit struct {
	mu          sync.Mutex
	failures    int
	lastMessage string
}

type organizeAIForceStopError struct {
	Failures int
	Reason   string
}

func (e *organizeAIForceStopError) Error() string {
	reason := strings.TrimSpace(e.Reason)
	if reason == "" {
		reason = "AI 连接失败"
	}
	return fmt.Sprintf("强制 AI 模式已停止：AI 连续失败 %d 次，原因：%s", e.Failures, reason)
}

const organizeAIMaxConsecutiveFailures = 5
const organizeRecognitionMaxAttempts = 4
const organizeAIGroupMaxFailures = organizeRecognitionMaxAttempts
const organizeTMDBGroupMaxFailures = organizeRecognitionMaxAttempts

var organizeSubtitleSuffixPattern = regexp.MustCompile(`(?i)([._ -](?:zh[-_ ]?cn|zh[-_ ]?hans|zh[-_ ]?hant|zh[-_ ]?tw|zh[-_ ]?hk|chs|cht|chi|zho|zh|sc|tc|cn|eng|en|jpn|ja|jp|kor|ko|kr|fra|fre|fr|deu|ger|de|spa|es|por|pt|rus|ru|ita|it|tha|th|vie|vi|ind|id|may|ms|ara|ar|hin|hi|forced|sdh|cc|default|commentary|dub|full|bilingual|gb|big5|utf8|utf-8|简体|繁体|简中|繁中|中字|英字|中英|双语|特效|中文|英文|国语|粤语|日语|韩语|英语))+$`)

func newOrganizeRuntime(cfg OrganizeConfigPayload) (organizeRuntime, error) {
	categoryRules, err := parseOrganizeCategoryRules(cfg.CategoryRules)
	if err != nil {
		return organizeRuntime{}, err
	}
	tidyRules, err := parseOrganizeTidyRules(cfg.TidyRules)
	if err != nil {
		return organizeRuntime{}, err
	}
	aiCfg := organizeAIConfigFromPayload(cfg)
	ai := newOrganizeAIClient(cfg)
	var aiCircuit *organizeAICircuit
	if len(aiCfg.providers()) > 0 {
		aiCircuit = &organizeAICircuit{}
	}
	return organizeRuntime{
		cfg:                 cfg,
		mediaExts:           parseExtSet(cfg.MediaExts),
		sidecarExts:         parseExtSet(cfg.SidecarExts),
		categoryRules:       categoryRules,
		tidyRules:           tidyRules,
		tmdb:                newOrganizeTMDBClient(cfg),
		ai:                  ai,
		aiCfg:               aiCfg,
		aiCircuit:           aiCircuit,
		dirCache:            map[string]organizeDirCacheEntry{},
		entryCache:          map[int64]map[string]p115.Entry{},
		tmdbGroupCache:      map[string]organizeTMDBInfo{},
		tmdbGroupFailures:   map[string]int{},
		recognitionFailures: map[string]error{},
		aiGroupCache:        map[string]organizeAIResult{},
		aiGroupFailures:     map[string]int{},
		tmdbGroupLogged:     map[string]bool{},
		aiGroupLogged:       map[string]bool{},
	}, nil
}

func (rt organizeRuntime) isMediaFile(name string) bool {
	return rt.mediaExts[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]
}

func (rt organizeRuntime) isSidecarFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return subtitleExts[ext] && rt.sidecarExts[strings.TrimPrefix(ext, ".")]
}

func (rt organizeRuntime) isKnownAdMediaFile(name string) bool {
	if !rt.isMediaFile(name) {
		return false
	}
	base := strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name)))
	if base == "" {
		return false
	}
	compact := strings.ToLower(strings.NewReplacer(" ", "", "　", "", "【", "", "】", "", "[", "", "]", "").Replace(base))
	if strings.Contains(compact, "ddhdtv.com") {
		return true
	}
	return strings.Contains(compact, "更多") && strings.Contains(compact, "下载请访问")
}

func (rt organizeRuntime) organizeAIModel() string {
	cfg := rt.effectiveAIConfig()
	for _, provider := range cfg.providers() {
		if strings.TrimSpace(provider.Model) != "" {
			return strings.TrimSpace(provider.Model)
		}
	}
	if rt.ai != nil && strings.TrimSpace(rt.ai.model) != "" {
		return strings.TrimSpace(rt.ai.model)
	}
	return "ai"
}

func (rt organizeRuntime) effectiveAIConfig() AIConfigPayload {
	cfg := normalizeAIConfig(rt.aiCfg)
	if len(cfg.providers()) > 0 || rt.ai == nil {
		return cfg
	}
	return normalizeAIConfig(AIConfigPayload{
		Primary: AIProviderConfig{
			Name:                   "主 AI",
			BaseURL:                rt.ai.baseURL,
			Model:                  rt.ai.model,
			APIKey:                 rt.ai.apiKey,
			WireAPI:                rt.ai.wireAPI,
			ReasoningEffort:        rt.ai.reasoningEffort,
			DisableResponseStorage: rt.ai.disableResponseStorage,
		},
	})
}

func (rt organizeRuntime) shouldSkipSmallVideo(item p115.Entry) bool {
	minSize := organizeMinVideoSizeBytes(rt.cfg.MinVideoSizeMB)
	return minSize > 0 && item.Size > 0 && item.Size < minSize
}

func (rt organizeRuntime) recognize(ctx context.Context, item p115.Entry) (organizeRecognizedMedia, error) {
	if item.IsDir {
		return organizeRecognizedMedia{}, errors.New("目录不直接整理，请整理目录内媒体文件")
	}
	if !rt.isMediaFile(item.Name) {
		return organizeRecognizedMedia{}, errors.New("未命中媒体后缀")
	}
	recognitionPath := rt.itemRecognitionPath(item)
	video := newOrganizeVideoInfo(recognitionPath, item.Size, rt.cfg)
	aiStatus := strings.TrimSpace(rt.cfg.GPTStatus)
	if aiStatus == "force_use" {
		video = rt.applyAI(ctx, video, recognitionPath)
		if err := rt.aiForceStopError(); err != nil {
			return organizeRecognizedMedia{}, err
		}
	}
	var tmdbInfo organizeTMDBInfo
	var tmdbErr error
	originalTMDBGroupKey := organizeTMDBGroupRuntimeKey(video)
	if failures := rt.tmdbFailedGroupCount(originalTMDBGroupKey); failures >= organizeTMDBGroupMaxFailures {
		return organizeRecognizedMedia{}, fmt.Errorf("TMDB 同组连续失败 %d 次，已跳过重复请求", failures)
	}
	if cached, ok := rt.cachedTMDBGroup(video); ok {
		tmdbInfo = cached
		rt.clearTMDBFailedGroup(originalTMDBGroupKey)
		rt.logTMDBGroupHit(video, cached, "pre-hit", recognitionPath)
	} else {
		tmdbInfo, tmdbErr = rt.recognizeTMDB(ctx, video)
	}
	if tmdbErr != nil {
		if cached, ok := rt.cachedTMDBGroup(video); ok {
			tmdbInfo = cached
			tmdbErr = nil
			rt.logTMDBGroupHit(video, cached, "hit", recognitionPath)
		}
	}
	if isOrganizeTMDBRequestError(tmdbErr) {
		return organizeRecognizedMedia{}, tmdbErr
	}
	if tmdbErr != nil && aiStatus == "assist_use" {
		video = rt.applyAI(ctx, video, recognitionPath)
		if failures := rt.tmdbFailedGroupCount(organizeTMDBGroupRuntimeKey(video)); failures >= organizeTMDBGroupMaxFailures {
			return organizeRecognizedMedia{}, fmt.Errorf("TMDB 同组连续失败 %d 次，已跳过重复请求", failures)
		}
		tmdbInfo, tmdbErr = rt.recognizeTMDB(ctx, video)
		if tmdbErr != nil {
			if cached, ok := rt.cachedTMDBGroup(video); ok {
				tmdbInfo = cached
				tmdbErr = nil
				rt.clearTMDBFailedGroup(originalTMDBGroupKey)
				rt.clearTMDBFailedGroup(organizeTMDBGroupRuntimeKey(video))
				rt.logTMDBGroupHit(video, cached, "hit after-ai", recognitionPath)
			}
		}
	}
	if tmdbErr != nil {
		if isOrganizeTMDBRequestError(tmdbErr) {
			return organizeRecognizedMedia{}, tmdbErr
		}
		failures := rt.markTMDBFailedGroup(originalTMDBGroupKey)
		if aiKey := organizeTMDBGroupRuntimeKey(video); aiKey != originalTMDBGroupKey {
			if aiFailures := rt.markTMDBFailedGroup(aiKey); aiFailures > failures {
				failures = aiFailures
			}
		}
		if failures > 0 {
			rt.log("[organize][tmdb] group failed failures=%d threshold=%d input=%s err=%v", failures, organizeTMDBGroupMaxFailures, trimOrganizeAILog(recognitionPath), tmdbErr)
		}
		return organizeRecognizedMedia{}, fmt.Errorf("TMDB 未命中，AI 辅助后仍无法确认：%w", tmdbErr)
	}
	rt.clearTMDBFailedGroup(originalTMDBGroupKey)
	rt.clearTMDBFailedGroup(organizeTMDBGroupRuntimeKey(video))
	rt.rememberTMDBGroup(video, tmdbInfo)
	if tmdbInfo.Type != "" {
		video.Type = tmdbInfo.Type
	}
	if video.Type == "" {
		video.Type = "movie"
	}
	if video.Type == "tv" && video.EpisodeNum <= 0 && !video.EpisodeExplicit {
		return organizeRecognizedMedia{}, errors.New("剧集未识别出集数")
	}
	category := matchOrganizeCategory(rt.categoryRules, organizeRecognizedMedia{
		Video:  video,
		TMDB:   tmdbInfo,
		Type:   video.Type,
		Title:  firstNonEmpty(tmdbInfo.Title, video.title()),
		Year:   firstNonEmpty(tmdbInfo.Year, video.Year),
		TMDBID: firstNonEmpty(tmdbInfo.TMDBID, video.TMDBID),
	})
	media := organizeRecognizedMedia{
		Video:       video,
		TMDB:        tmdbInfo,
		Type:        firstNonEmpty(tmdbInfo.Type, video.Type),
		Title:       firstNonEmpty(tmdbInfo.Title, video.title()),
		Year:        firstNonEmpty(tmdbInfo.Year, video.Year),
		TMDBID:      firstNonEmpty(tmdbInfo.TMDBID, video.TMDBID),
		Category:    category.Category,
		CategoryCID: category.CID,
	}
	if err := rt.renderNames(ctx, &media); err != nil {
		return organizeRecognizedMedia{}, err
	}
	return media, nil
}

func (rt organizeRuntime) itemRecognitionPath(item p115.Entry) string {
	itemPath := strings.ReplaceAll(strings.TrimSpace(item.Path), "\\", "/")
	sourcePath := strings.TrimRight(p115.CleanPath(rt.cfg.SourcePath), "/")
	if itemPath != "" && sourcePath != "" && sourcePath != "/" {
		if itemPath == sourcePath {
			itemPath = item.Name
		} else if strings.HasPrefix(itemPath, sourcePath+"/") {
			itemPath = strings.TrimPrefix(itemPath, sourcePath+"/")
		}
	}
	itemPath = strings.Trim(itemPath, "/")
	if itemPath == "" {
		itemPath = item.Name
	}
	return itemPath
}

func (rt organizeRuntime) applyAI(ctx context.Context, video organizeVideoInfo, recognitionPath string) organizeVideoInfo {
	aiModel := rt.organizeAIModel()
	aiCfg := rt.effectiveAIConfig()
	if len(aiCfg.providers()) == 0 || strings.TrimSpace(video.TMDBID) != "" {
		return video
	}
	aiCacheScope := organizeAIRecognitionCacheScope(aiCfg)
	groupCacheKey, groupRuntimeKey := organizeAIGroupCacheKey(aiCacheScope, video)
	if groupRuntimeKey != "" {
		if failures := rt.aiGroupFailures[groupRuntimeKey]; failures >= organizeAIGroupMaxFailures {
			rt.log("[organize][ai] skip group=failed failures=%d threshold=%d model=%s input=%s", failures, organizeAIGroupMaxFailures, aiModel, trimOrganizeAILog(recognitionPath))
			return video
		}
		if cached, ok := rt.cachedAIGroup(video); ok {
			rt.logAIGroupHit(groupRuntimeKey, aiModel, cached, "memory", recognitionPath)
			return applyOrganizeAIGroupResult(video, cached)
		}
		groupStarted := time.Now()
		if cached, ok, err := getOrganizeAICache(rt.paths, groupCacheKey); err == nil && ok && cached.confidence() >= organizeAIMinConfidence {
			rt.rememberAIGroup(video, cached)
			rt.logAIGroupHit(groupRuntimeKey, aiModel, cached, "disk", recognitionPath, organizeAIDuration(time.Since(groupStarted)))
			return applyOrganizeAIGroupResult(video, cached)
		} else if err != nil {
			rt.log("[organize][ai] cache=group-disk error duration=%s model=%s err=%v input=%s", organizeAIDuration(time.Since(groupStarted)), aiModel, err, trimOrganizeAILog(recognitionPath))
		}
	}
	cacheKey := organizeAICacheKey(aiCacheScope, recognitionPath, video.Size)
	cacheStarted := time.Now()
	if cached, ok, err := getOrganizeAICache(rt.paths, cacheKey); err == nil && ok {
		rt.log("[organize][ai] cache=hit duration=%s model=%s title=%s year=%s type=%s confidence=%.2f input=%s", organizeAIDuration(time.Since(cacheStarted)), aiModel, cached.Name, cached.Year, cached.Type, cached.confidence(), trimOrganizeAILog(recognitionPath))
		return applyOrganizeAIResult(video, cached)
	} else if err != nil {
		rt.log("[organize][ai] cache=error duration=%s model=%s err=%v input=%s", organizeAIDuration(time.Since(cacheStarted)), aiModel, err, trimOrganizeAILog(recognitionPath))
	}
	if failures, open := rt.aiCircuitState(); open {
		rt.log("[organize][ai] skip cache=miss circuit=open failures=%d model=%s input=%s", failures, aiModel, trimOrganizeAILog(recognitionPath))
		return video
	}
	requestInput := recognitionPath
	requestCacheKey := cacheKey
	groupRequest := groupRuntimeKey != ""
	if groupRequest {
		requestInput = organizeAIGroupRequestInput(video, recognitionPath)
		requestCacheKey = groupCacheKey
	}
	rt.log("[organize][ai] request cache=miss group=%t model=%s input=%s", groupRequest, aiModel, trimOrganizeAILog(requestInput))
	requestStarted := time.Now()
	result, info, err := runAIRecognitionWithFallback(ctx, aiCfg, requestInput)
	if err != nil || strings.TrimSpace(result.Name) == "" {
		groupFailures := rt.markAIFailedGroup(groupRuntimeKey)
		if err != nil {
			_, message := friendlyAIError(err)
			failures := rt.recordAIFailure(message)
			rt.log("[organize][ai] failed cache=miss duration=%s failures=%d group_failures=%d provider=%s type=%s err=%v input=%s", organizeAIDuration(time.Since(requestStarted)), failures, groupFailures, info.ProviderName, info.ErrorType, err, trimOrganizeAILog(requestInput))
			if failures >= organizeAIMaxConsecutiveFailures {
				rt.log("[organize][ai] circuit=open failures=%d threshold=%d", failures, organizeAIMaxConsecutiveFailures)
			}
		} else {
			failures := rt.recordAIFailure("AI 未返回有效识别结果")
			rt.log("[organize][ai] ignored empty result cache=miss duration=%s failures=%d group_failures=%d input=%s", organizeAIDuration(time.Since(requestStarted)), failures, groupFailures, trimOrganizeAILog(requestInput))
			if failures >= organizeAIMaxConsecutiveFailures {
				rt.log("[organize][ai] circuit=open failures=%d threshold=%d", failures, organizeAIMaxConsecutiveFailures)
			}
		}
		return video
	}
	if result.confidence() < organizeAIMinConfidence {
		groupFailures := rt.markAIFailedGroup(groupRuntimeKey)
		rt.resetAIFailures()
		rt.log("[organize][ai] ignored low confidence cache=miss duration=%s confidence=%.2f group_failures=%d title=%s reason=%s input=%s", organizeAIDuration(time.Since(requestStarted)), result.confidence(), groupFailures, result.Name, result.Reason, trimOrganizeAILog(requestInput))
		return video
	}
	rt.resetAIFailures()
	rt.clearAIFailedGroup(groupRuntimeKey)
	if info.UsedFallback {
		rt.log("[organize][ai] fallback provider=%s model=%s", info.ProviderName, info.Model)
	}
	rt.log("[organize][ai] ok cache=miss duration=%s title=%s year=%s type=%s season=%s episode=%s tmdb=%s confidence=%.2f reason=%s", organizeAIDuration(time.Since(requestStarted)), result.Name, result.Year, result.Type, intPtrLog(result.Season), intPtrLog(result.Episode), result.TMDBID, result.confidence(), result.Reason)
	if groupRuntimeKey != "" && rt.aiGroupLogged != nil {
		rt.aiGroupLogged[groupRuntimeKey] = true
	}
	if err := saveOrganizeAICache(rt.paths, requestCacheKey, requestInput, aiModel, result); err != nil {
		rt.log("[organize][ai] cache save failed err=%v input=%s", err, trimOrganizeAILog(requestInput))
	}
	rt.rememberAIGroup(video, result)
	if groupRequest {
		return applyOrganizeAIGroupResult(video, result)
	}
	return applyOrganizeAIResult(video, result)
}

func (rt organizeRuntime) cachedAIGroup(video organizeVideoInfo) (organizeAIResult, bool) {
	if len(rt.aiGroupCache) == 0 {
		return organizeAIResult{}, false
	}
	for _, key := range organizeAIGroupKeys(video) {
		if result, ok := rt.aiGroupCache[key]; ok && strings.TrimSpace(result.Name) != "" {
			return result, true
		}
	}
	return organizeAIResult{}, false
}

func (rt organizeRuntime) rememberAIGroup(video organizeVideoInfo, result organizeAIResult) {
	if rt.aiGroupCache == nil || strings.TrimSpace(result.Name) == "" || result.confidence() < organizeAIMinConfidence || !organizeAIResultCanGroup(video, result) {
		return
	}
	for _, key := range organizeAIGroupKeys(video) {
		rt.aiGroupCache[key] = result
	}
}

func (rt organizeRuntime) markAIFailedGroup(key string) int {
	if key == "" {
		return 0
	}
	if rt.aiGroupFailures == nil {
		rt.aiGroupFailures = map[string]int{}
	}
	rt.aiGroupFailures[key]++
	return rt.aiGroupFailures[key]
}

func (rt organizeRuntime) clearAIFailedGroup(key string) {
	if key == "" || rt.aiGroupFailures == nil {
		return
	}
	delete(rt.aiGroupFailures, key)
}

func organizeAIResultCanGroup(video organizeVideoInfo, result organizeAIResult) bool {
	return firstNonEmpty(video.Type, result.Type) == "tv" && video.SeasonNum > 0 && video.EpisodeNum > 0
}

func organizeAIGroupCacheKey(model string, video organizeVideoInfo) (string, string) {
	keys := organizeAIGroupKeys(video)
	if len(keys) == 0 {
		return "", ""
	}
	runtimeKey := strings.Join(keys, "|")
	return organizeAICacheKey(model, "group\x00"+runtimeKey, 0), runtimeKey
}

func organizeAIGroupRequestInput(video organizeVideoInfo, fallback string) string {
	title := firstNonEmpty(video.Name, video.EnName, video.GrandParentName, video.ParentName)
	if strings.TrimSpace(title) == "" {
		return fallback
	}
	var parts []string
	parts = append(parts, "TV series group recognition: "+title)
	if strings.TrimSpace(video.Year) != "" {
		parts = append(parts, "year: "+video.Year)
	}
	if video.SeasonNum > 0 {
		parts = append(parts, "season: "+strconv.Itoa(video.SeasonNum))
	}
	parts = append(parts, "sample: "+fallback)
	return strings.Join(parts, "; ")
}

func organizeAIGroupKeys(video organizeVideoInfo) []string {
	if firstNonEmpty(video.Type, "movie") != "tv" || video.SeasonNum <= 0 || video.EpisodeNum <= 0 {
		return nil
	}
	return organizeTMDBGroupKeys(video)
}

func isGenericOrganizeAIGroupText(value string) bool {
	value = strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(value))), " ")
	if value == "" {
		return true
	}
	return regexp.MustCompile(`^(season|s)\s*\d{1,3}$`).MatchString(value)
}

func (rt organizeRuntime) aiCircuitState() (int, bool) {
	if rt.aiCircuit == nil {
		return 0, false
	}
	rt.aiCircuit.mu.Lock()
	defer rt.aiCircuit.mu.Unlock()
	failures := rt.aiCircuit.failures
	return failures, failures >= organizeAIMaxConsecutiveFailures
}

func (rt organizeRuntime) recordAIFailure(message string) int {
	if rt.aiCircuit == nil {
		return 0
	}
	rt.aiCircuit.mu.Lock()
	defer rt.aiCircuit.mu.Unlock()
	rt.aiCircuit.failures++
	if strings.TrimSpace(message) != "" {
		rt.aiCircuit.lastMessage = strings.TrimSpace(message)
	}
	return rt.aiCircuit.failures
}

func (rt organizeRuntime) resetAIFailures() {
	if rt.aiCircuit != nil {
		rt.aiCircuit.mu.Lock()
		defer rt.aiCircuit.mu.Unlock()
		rt.aiCircuit.failures = 0
		rt.aiCircuit.lastMessage = ""
	}
}

func (rt organizeRuntime) aiForceStopError() error {
	if strings.TrimSpace(rt.cfg.GPTStatus) != "force_use" {
		return nil
	}
	failures, open := rt.aiCircuitState()
	if !open {
		return nil
	}
	reason := ""
	if rt.aiCircuit != nil {
		rt.aiCircuit.mu.Lock()
		reason = rt.aiCircuit.lastMessage
		rt.aiCircuit.mu.Unlock()
	}
	return &organizeAIForceStopError{Failures: failures, Reason: reason}
}

func isOrganizeAIForceStopError(err error) bool {
	var stopErr *organizeAIForceStopError
	return errors.As(err, &stopErr)
}

func applyOrganizeAIResult(video organizeVideoInfo, result organizeAIResult) organizeVideoInfo {
	video.Name = result.Name
	video.Year = firstNonEmpty(result.Year, video.Year)
	video.TMDBID = firstNonEmpty(result.TMDBID, video.TMDBID)
	video.Type = result.Type
	if result.Season != nil && *result.Season > 0 {
		video.SeasonNum = *result.Season
	}
	if result.Episode != nil && *result.Episode > 0 {
		video.EpisodeNum = *result.Episode
	}
	video.buildEpisodeNumFinal()
	return video
}

func applyOrganizeAIGroupResult(video organizeVideoInfo, result organizeAIResult) organizeVideoInfo {
	video.Name = result.Name
	video.Year = firstNonEmpty(result.Year, video.Year)
	video.TMDBID = firstNonEmpty(result.TMDBID, video.TMDBID)
	if video.Type == "tv" && video.SeasonNum > 0 && video.EpisodeNum > 0 {
		video.Type = "tv"
	} else {
		video.Type = result.Type
	}
	video.buildEpisodeNumFinal()
	if video.SeasonEpisode == "" && video.SeasonNum > 0 && video.EpisodeNum > 0 {
		video.SeasonEpisode = "S" + leftPad2(video.SeasonNum) + "E" + leftPad2(video.EpisodeNum)
	}
	return video
}

func (rt organizeRuntime) log(format string, args ...any) {
	if rt.logf != nil {
		rt.logf(format, args...)
	}
}

func (rt organizeRuntime) logTMDBGroupHit(video organizeVideoInfo, info organizeTMDBInfo, source string, recognitionPath string) {
	if rt.logf == nil {
		return
	}
	keys := organizeTMDBGroupKeys(video)
	if len(keys) == 0 {
		rt.log("[organize][tmdb] cache=group %s tmdb=%s title=%s input=%s", source, info.TMDBID, info.Title, trimOrganizeAILog(recognitionPath))
		return
	}
	key := strings.Join(keys, "|")
	if rt.tmdbGroupLogged != nil {
		if rt.tmdbGroupLogged[key] {
			return
		}
		rt.tmdbGroupLogged[key] = true
	}
	rt.log("[organize][tmdb] cache=group %s tmdb=%s title=%s input=%s", source, info.TMDBID, info.Title, trimOrganizeAILog(recognitionPath))
}

func (rt organizeRuntime) logAIGroupHit(groupKey string, model string, result organizeAIResult, source string, recognitionPath string, duration ...string) {
	if rt.logf == nil || groupKey == "" {
		return
	}
	if rt.aiGroupLogged != nil {
		if rt.aiGroupLogged[groupKey] {
			return
		}
		rt.aiGroupLogged[groupKey] = true
	}
	if len(duration) > 0 && duration[0] != "" {
		rt.log("[organize][ai] cache=group %s hit duration=%s model=%s title=%s year=%s type=%s confidence=%.2f input=%s", source, duration[0], model, result.Name, result.Year, result.Type, result.confidence(), trimOrganizeAILog(recognitionPath))
		return
	}
	rt.log("[organize][ai] cache=group %s hit model=%s title=%s year=%s type=%s confidence=%.2f input=%s", source, model, result.Name, result.Year, result.Type, result.confidence(), trimOrganizeAILog(recognitionPath))
}

func (rt organizeRuntime) recognizeTMDB(ctx context.Context, video organizeVideoInfo) (organizeTMDBInfo, error) {
	if rt.tmdb == nil {
		return organizeTMDBInfo{}, errors.New("TMDB 未启用")
	}
	return rt.tmdb.recognize(ctx, video)
}

func (rt organizeRuntime) tmdbFailedGroupCount(key string) int {
	if key == "" || rt.tmdbGroupFailures == nil {
		return 0
	}
	return rt.tmdbGroupFailures[key]
}

func (rt organizeRuntime) markTMDBFailedGroup(key string) int {
	if key == "" {
		return 0
	}
	if rt.tmdbGroupFailures == nil {
		rt.tmdbGroupFailures = map[string]int{}
	}
	rt.tmdbGroupFailures[key]++
	return rt.tmdbGroupFailures[key]
}

func (rt organizeRuntime) clearTMDBFailedGroup(key string) {
	if key == "" || rt.tmdbGroupFailures == nil {
		return
	}
	delete(rt.tmdbGroupFailures, key)
}

func organizeTMDBGroupRuntimeKey(video organizeVideoInfo) string {
	keys := organizeTMDBGroupKeys(video)
	if len(keys) == 0 {
		return ""
	}
	return strings.Join(keys, "|")
}

func (rt organizeRuntime) cachedTMDBGroup(video organizeVideoInfo) (organizeTMDBInfo, bool) {
	if len(rt.tmdbGroupCache) == 0 {
		return organizeTMDBInfo{}, false
	}
	for _, key := range organizeTMDBGroupKeys(video) {
		if info, ok := rt.tmdbGroupCache[key]; ok && strings.TrimSpace(info.TMDBID) != "" {
			if video.TMDBID != "" && strings.TrimSpace(info.TMDBID) != video.TMDBID {
				continue
			}
			return info, true
		}
	}
	return organizeTMDBInfo{}, false
}

func (rt organizeRuntime) rememberTMDBGroup(video organizeVideoInfo, info organizeTMDBInfo) {
	if rt.tmdbGroupCache == nil || strings.TrimSpace(info.TMDBID) == "" || firstNonEmpty(info.Type, video.Type) != "tv" {
		return
	}
	for _, key := range organizeTMDBGroupKeys(video) {
		rt.tmdbGroupCache[key] = info
	}
}

func organizeTMDBGroupKeys(video organizeVideoInfo) []string {
	if firstNonEmpty(video.Type, "movie") != "tv" {
		return nil
	}
	if video.TMDBID != "" {
		return []string{"tmdb\x00" + strings.TrimSpace(video.TMDBID)}
	}
	identity := func(value string) string {
		if !isUsefulOrganizeGroupName(value) {
			return ""
		}
		value = strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(value)
		return strings.Join(strings.Fields(strings.ToLower(value)), " ")
	}
	name, english := identity(video.Name), identity(video.EnName)
	if name == "" && english == "" {
		return nil
	}
	// One composite identity, never OR-match a shared directory or a partial alias.
	// The version also isolates persisted AI group results made with the old keys.
	return []string{strings.Join([]string{"series-v2", name, english, strings.TrimSpace(video.Year)}, "\x00")}
}

func isUsefulOrganizeGroupName(value string) bool {
	key := normalizeOrganizeTMDBGroupKey(value)
	if key == "" || isGenericOrganizeSourceDir(value) || isGenericOrganizeAIGroupText(key) {
		return false
	}
	switch key {
	case "tmdb", "tmdbid", "season", "series", "tv", "movie", "movies", "待整理", "整理失败", "冗余数据", "mkv", "mp4", "avi", "ts", "strm":
		return false
	}
	return true
}

func looksLikeOrganizeSeasonDir(value string) bool {
	key := normalizeOrganizeTMDBGroupKey(value)
	if key == "" {
		return false
	}
	if strings.HasPrefix(key, "season ") || strings.HasPrefix(key, "s ") {
		return true
	}
	return strings.Contains(key, "第 ") && strings.Contains(key, "季")
}

func normalizeOrganizeTMDBGroupKey(value string) string {
	value = stripOrganizeMetadataTags(value)
	value = strings.TrimSuffix(value, path.Ext(value))
	value = cleanOrganizeNameProbe(value)
	value = strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(value)
	value = strings.Join(strings.Fields(strings.ToLower(value)), " ")
	return value
}

func (rt organizeRuntime) renderNames(ctx context.Context, media *organizeRecognizedMedia) error {
	data := media.Video.toMap()
	data["title"] = media.Title
	data["year"] = media.Year
	data["tmdb_id"] = media.TMDBID
	data["first_letter"] = firstOrganizeLetter(media.Title)
	data["category"] = media.Category
	data["season_name"] = media.TMDB.SeasonName
	data["season_year"] = media.TMDB.SeasonYear
	if media.Type == "tv" && rt.tmdb != nil && media.TMDBID != "" && (media.Video.SeasonNum > 0 || media.Video.SeasonExplicit) {
		if season, err := rt.tmdb.season(ctx, media.TMDBID, media.Video.SeasonNum); err == nil {
			data["season_name"] = firstNonEmpty(season.Name, media.TMDB.SeasonName)
			data["season_year"] = firstNonEmpty(season.Year, media.TMDB.SeasonYear)
			if episodeName := season.Episodes[media.Video.EpisodeNum]; episodeName != "" {
				media.EpisodeName = sanitizeCloudName(episodeName)
				data["episode_name"] = media.EpisodeName
			}
			media.EpisodeTMDBID = strings.TrimSpace(season.EpisodeIDs[media.Video.EpisodeNum])
			media.EpisodeAirDate = strings.TrimSpace(season.EpisodeAirDates[media.Video.EpisodeNum])
			if stillPath := strings.TrimSpace(season.EpisodeStills[media.Video.EpisodeNum]); stillPath != "" {
				media.TMDB.EpisodeStillPath = stillPath
			}
		}
	}
	if media.Type == "tv" {
		media.DirName = renderOrganizeTemplate(rt.cfg.TVDirRule, data)
		media.FileName = renderOrganizeTemplate(rt.cfg.TVFileRule, data)
		media.SeasonDirName = renderOrganizeTemplate(rt.cfg.TVSeasonDirRule, data)
		if media.SeasonDirName == "" && (media.Video.SeasonNum > 0 || media.Video.SeasonExplicit) {
			media.SeasonDirName = "Season " + strconv.Itoa(media.Video.SeasonNum)
		}
		if media.FileName == "" || strings.HasPrefix(media.FileName, ".") {
			media.FileName = basicOrganizeTVFileName(*media)
		}
	} else {
		media.DirName = renderOrganizeTemplate(rt.cfg.MovieDirRule, data)
		media.FileName = renderOrganizeTemplate(rt.cfg.MovieFileRule, data)
	}
	if media.DirName == "" {
		return errors.New("整理命名规则未生成目录名")
	}
	if media.FileName == "" {
		media.FileName = sanitizeCloudName(strings.TrimSuffix(media.Video.OriginalName, media.Video.Ext))
	}
	if media.Video.Ext != "" && !strings.HasSuffix(strings.ToLower(media.FileName), strings.ToLower(media.Video.Ext)) {
		media.FileName += media.Video.Ext
	}
	media.DirName = sanitizeCloudName(media.DirName)
	media.FileName = sanitizeCloudName(media.FileName)
	media.SeasonDirName = sanitizeCloudName(media.SeasonDirName)
	return nil
}

func basicOrganizeTVFileName(media organizeRecognizedMedia) string {
	parts := []string{media.Title, media.Year, media.Video.SeasonEpisode, media.Video.ResourcePix}
	var clean []string
	for _, part := range parts {
		part = sanitizeCloudName(part)
		if part != "" {
			clean = append(clean, part)
		}
	}
	return strings.Join(clean, ".")
}

func (rt organizeRuntime) buildPlan(ctx context.Context, client *p115.Client, item p115.Entry) (organizePlan, string) {
	media, err := rt.recognizeWithRetry(ctx, item)
	if err != nil {
		return organizePlan{}, err.Error()
	}
	plan := organizePlan{Info: media, TargetName: media.FileName}
	basePath := rt.cfg.MoviePath
	if media.Type == "tv" {
		basePath = rt.cfg.TVPath
	}
	if media.CategoryCID > 0 {
		plan.TargetBaseID = media.CategoryCID
		plan.TargetBasePath = "cid:" + strconv.FormatInt(media.CategoryCID, 10)
	} else if media.Category != "" {
		plan.TargetBasePath = joinOrganizePath(basePath, media.Category)
	} else {
		plan.TargetBasePath = basePath
	}
	if media.Type == "tv" {
		plan.TargetParentPath = joinOrganizePath(joinOrganizePath(plan.TargetBasePath, media.DirName), firstNonEmpty(media.SeasonDirName, "Season 1"))
	} else {
		plan.TargetParentPath = joinOrganizePath(plan.TargetBasePath, media.DirName)
	}
	plan.TargetPath = joinOrganizePath(plan.TargetParentPath, plan.TargetName)
	if plan.TargetName != item.Name {
		plan.RenameTo = plan.TargetName
	}
	if plan.TargetBaseID > 0 {
		targetParentID, targetPath, err := rt.ensureWebDirUnder(ctx, client, plan.TargetBaseID, plan.TargetBasePath, targetSegmentsAfterBase(plan.TargetParentPath, plan.TargetBasePath))
		if err != nil {
			return organizePlan{}, err.Error()
		}
		plan.TargetParentID = targetParentID
		plan.TargetParentPath = targetPath
		plan.TargetPath = joinOrganizePath(targetPath, plan.TargetName)
	} else {
		targetID, err := rt.ensureWebDirPath(ctx, client, plan.TargetParentPath)
		if err != nil {
			return organizePlan{}, err.Error()
		}
		plan.TargetParentID = targetID
	}
	if existing, ok, err := rt.findByName(ctx, client, plan.TargetParentID, plan.TargetName); err == nil && ok && existing.ID > 0 && existing.ID != item.ID {
		plan.Existing = existing
		existingMedia := media
		existingMedia.Video = newOrganizeVideoInfo(joinOrganizePath(plan.TargetParentPath, existing.Name), existing.Size, rt.cfg)
		existingMedia.Video.Type = media.Type
		existingMedia.Type = media.Type
		plan.TidyDecision = decideOrganizeTidy(rt.tidyRules, existingMedia, media)
	}
	return plan, ""
}

func (rt organizeRuntime) buildStandaloneSubtitlePlan(ctx context.Context, client *p115.Client, item p115.Entry) (organizePlan, string) {
	pseudo, subtitleSuffix, subtitleExt := organizeStandaloneSubtitleRecognitionEntry(item)
	if strings.TrimSpace(pseudo.Name) == "" || subtitleExt == "" {
		return organizePlan{}, "字幕文件名无效"
	}
	plan, skipReason := rt.buildPlan(ctx, client, pseudo)
	if skipReason != "" {
		return plan, skipReason
	}
	targetStem := strings.TrimSuffix(plan.TargetName, path.Ext(plan.TargetName))
	targetName := sanitizeCloudName(targetStem + subtitleSuffix + subtitleExt)
	if targetName == "" {
		return organizePlan{}, "字幕命名规则未生成文件名"
	}
	plan.TargetName = targetName
	plan.TargetPath = joinOrganizePath(plan.TargetParentPath, plan.TargetName)
	plan.RenameTo = ""
	if plan.TargetName != item.Name {
		plan.RenameTo = plan.TargetName
	}
	plan.Existing = p115.Entry{}
	if existing, ok, err := rt.findByName(ctx, client, plan.TargetParentID, plan.TargetName); err == nil && ok && existing.ID > 0 && existing.ID != item.ID {
		plan.Existing = existing
	}
	return plan, ""
}

func organizeStandaloneSubtitleRecognitionEntry(item p115.Entry) (p115.Entry, string, string) {
	subtitleExt := path.Ext(item.Name)
	if subtitleExt == "" {
		return p115.Entry{}, "", ""
	}
	stem := strings.TrimSuffix(item.Name, subtitleExt)
	recognitionStem, subtitleSuffix := splitStandaloneSubtitleStem(stem)
	if strings.TrimSpace(recognitionStem) == "" {
		recognitionStem = stem
		subtitleSuffix = ""
	}
	pseudo := item
	pseudo.Name = recognitionStem + ".mkv"
	if strings.TrimSpace(item.Path) != "" {
		dir := path.Dir(strings.ReplaceAll(item.Path, "\\", "/"))
		if dir == "." || dir == "/" {
			pseudo.Path = pseudo.Name
		} else {
			pseudo.Path = joinOrganizePath(dir, pseudo.Name)
		}
	} else {
		pseudo.Path = pseudo.Name
	}
	return pseudo, subtitleSuffix, subtitleExt
}

func splitStandaloneSubtitleStem(stem string) (string, string) {
	stem = strings.TrimSpace(stem)
	if stem == "" {
		return "", ""
	}
	loc := organizeSubtitleSuffixPattern.FindStringIndex(stem)
	if len(loc) != 2 || loc[1] != len(stem) || loc[0] <= 0 {
		return stem, ""
	}
	base := strings.TrimRight(stem[:loc[0]], "._- ")
	if base == "" {
		return stem, ""
	}
	return base, stem[len(base):]
}

func (f *Flowpan) refineOrganizeTidyDecision(plan *organizePlan, rt organizeRuntime) {
	if plan == nil || plan.Existing.ID <= 0 {
		return
	}
	existingMedia := plan.Info
	existingMedia.Video = newOrganizeVideoInfo(joinOrganizePath(plan.TargetParentPath, plan.Existing.Name), plan.Existing.Size, rt.cfg)
	hasLog := false
	if entry, ok, err := getOrganizeLogByFileID(f.paths, plan.Existing.ID); err == nil && ok {
		hasLog = true
		var loggedVideo organizeVideoInfo
		if json.Unmarshal([]byte(entry.VideoInfo), &loggedVideo) == nil && strings.TrimSpace(loggedVideo.OriginalName) != "" {
			if loggedVideo.Size == 0 {
				loggedVideo.Size = entry.Size
			}
			existingMedia.Video = loggedVideo
		}
	} else if err != nil {
		f.log("[organize][115] tidy log lookup failed file=%d err=%v", plan.Existing.ID, err)
	}
	existingMedia.Video.Type = plan.Info.Type
	existingMedia.Type = plan.Info.Type
	existingMedia.Category = plan.Info.Category
	existingMedia.TMDB = plan.Info.TMDB
	existingMedia.TMDBID = plan.Info.TMDBID
	plan.TidyDecision = decideOrganizeTidy(rt.tidyRules, existingMedia, plan.Info)
	if !hasLog {
		switch normalizeOrganizeTidyNoRecordAction(rt.cfg.TidyNoRecordAction) {
		case "skip":
			plan.TidyDecision.Action = "skip"
			plan.TidyDecision.Reason = "旧文件没有历史整理记录，按配置跳过"
		default:
			plan.TidyDecision.Action = "replace"
			plan.TidyDecision.Reason = "旧文件没有历史整理记录，按配置替换"
		}
	}
}

func (rt organizeRuntime) ensureWebDirPath(ctx context.Context, client *p115.Client, targetPath string) (int64, error) {
	targetPath = p115.CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return 0, nil
	}
	id, _, err := rt.ensureWebDirUnder(ctx, client, 0, "", strings.Split(strings.Trim(targetPath, "/"), "/"))
	return id, err
}

func (rt organizeRuntime) ensureConfiguredWebDirPath(ctx context.Context, client *p115.Client, targetPath string) (int64, error) {
	targetPath = p115.CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return 0, nil
	}
	if targetID := rt.configuredDirCID(targetPath); targetID > 0 {
		rt.rememberDir(targetPath, targetID, targetPath)
		return targetID, nil
	}
	return rt.ensureWebDirPath(ctx, client, targetPath)
}

func (rt organizeRuntime) configuredDirCID(targetPath string) int64 {
	targetPath = p115.CleanPath(targetPath)
	for _, item := range []struct {
		path string
		cid  string
	}{
		{rt.cfg.SourcePath, rt.cfg.SourceCID},
		{rt.cfg.ExistingPath, rt.cfg.ExistingCID},
		{rt.cfg.FailedPath, rt.cfg.FailedCID},
		{rt.cfg.RedundantPath, rt.cfg.RedundantCID},
	} {
		if p115.CleanPath(item.path) == targetPath {
			return organizeConfigCID(item.cid)
		}
	}
	return 0
}

func (rt organizeRuntime) ensureWebDirUnder(ctx context.Context, client *p115.Client, parentID int64, displayBase string, segments []string) (int64, string, error) {
	currentID := parentID
	currentPath := strings.TrimRight(displayBase, "/")
	for _, segment := range segments {
		segment = sanitizeCloudName(segment)
		if segment == "" {
			continue
		}
		nextPath := joinOrganizePath(currentPath, segment)
		if cached, ok := rt.cachedDir(nextPath); ok {
			currentID = cached.ID
			currentPath = cached.Path
			continue
		}
		existing, ok, err := rt.findOrganizeDir(ctx, client, currentID, segment)
		if err == nil && ok && existing.IsDir {
			segment = existing.Name
			currentID = existing.ID
			currentPath = nextPath
			rt.rememberDir(nextPath, currentID, currentPath)
			continue
		}
		created, err := client.WebMkdir(ctx, currentID, segment)
		if err != nil {
			return 0, "", err
		}
		created.ParentID = currentID
		created.Name = segment
		created.IsDir = true
		rt.rememberEntry(currentID, created)
		currentID = created.ID
		currentPath = nextPath
		rt.rememberDir(nextPath, currentID, currentPath)
		if rt.entryCache != nil {
			rt.entryCache[currentID] = map[string]p115.Entry{}
		}
	}
	return currentID, currentPath, nil
}

func (rt organizeRuntime) findOrganizeDir(ctx context.Context, client *p115.Client, parentID int64, wanted string) (p115.Entry, bool, error) {
	if existing, ok, err := rt.findByName(ctx, client, parentID, wanted); err != nil || ok {
		return existing, ok, err
	}
	if season := organizeSeasonNumber(wanted); season >= 0 {
		if entries, cached := rt.entryCache[parentID]; cached {
			for _, item := range entries {
				if item.IsDir && organizeSeasonNumber(item.Name) == season {
					return item, true, nil
				}
			}
		}
		items, err := client.WebListAll(ctx, parentID)
		if err != nil {
			return p115.Entry{}, false, err
		}
		for _, item := range items {
			if item.IsDir && organizeSeasonNumber(item.Name) == season {
				return item, true, nil
			}
		}
	}
	return p115.Entry{}, false, nil
}

func organizeSeasonNumber(value string) int {
	value = strings.TrimSpace(strings.ToLower(value))
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`^season\s*0*(\d{1,3})$`),
		regexp.MustCompile(`^s\s*0*(\d{1,3})$`),
		regexp.MustCompile(`^第\s*([0-9]{1,3})\s*季$`),
	}
	for _, pattern := range patterns {
		if match := pattern.FindStringSubmatch(value); len(match) == 2 {
			return atoiDefault(match[1], -1)
		}
	}
	return -1
}

func (rt organizeRuntime) cachedDir(path string) (organizeDirCacheEntry, bool) {
	if rt.dirCache == nil {
		return organizeDirCacheEntry{}, false
	}
	entry, ok := rt.dirCache[path]
	return entry, ok
}

func (rt organizeRuntime) rememberDir(key string, id int64, displayPath string) {
	if rt.dirCache == nil || key == "" {
		return
	}
	rt.dirCache[key] = organizeDirCacheEntry{ID: id, Path: displayPath}
}

func (rt organizeRuntime) findByName(ctx context.Context, client *p115.Client, parentID int64, name string) (p115.Entry, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return p115.Entry{}, false, nil
	}
	if rt.entryCache == nil {
		entry, err := client.FindByName(ctx, parentID, name, false, "")
		return entry, err == nil && entry.ID > 0, err
	}
	entries, ok := rt.entryCache[parentID]
	if !ok {
		items, err := client.WebListAll(ctx, parentID)
		if err != nil {
			return p115.Entry{}, false, err
		}
		entries = make(map[string]p115.Entry, len(items))
		for _, item := range items {
			entries[item.Name] = item
		}
		rt.entryCache[parentID] = entries
	}
	entry, ok := entries[name]
	return entry, ok, nil
}

func (rt organizeRuntime) rememberEntry(parentID int64, entry p115.Entry) {
	if rt.entryCache == nil || strings.TrimSpace(entry.Name) == "" {
		return
	}
	entries := rt.entryCache[parentID]
	if entries == nil {
		entries = map[string]p115.Entry{}
		rt.entryCache[parentID] = entries
	}
	entry.ParentID = parentID
	entries[entry.Name] = entry
}

func (rt organizeRuntime) forgetEntry(parentID int64, name string) {
	if rt.entryCache == nil {
		return
	}
	if entries := rt.entryCache[parentID]; entries != nil {
		delete(entries, name)
	}
}

func targetSegmentsAfterBase(targetPath string, basePath string) []string {
	if isOrganizeVirtualCIDPath(basePath) {
		targetPath = strings.TrimPrefix(strings.TrimSpace(targetPath), "/")
		basePath = strings.TrimPrefix(strings.TrimSpace(basePath), "/")
	}
	targetPath = strings.Trim(strings.TrimPrefix(targetPath, basePath), "/")
	if targetPath == "" {
		return nil
	}
	return strings.Split(targetPath, "/")
}

func parseExtSet(value string) map[string]bool {
	result := map[string]bool{}
	for _, ext := range regexp.MustCompile(`[,\s，、;；]+`).Split(value, -1) {
		ext = strings.ToLower(strings.Trim(strings.TrimSpace(ext), "."))
		if ext != "" {
			result[ext] = true
		}
	}
	return result
}

func (m organizeRecognizedMedia) jsonString() string {
	data, _ := json.Marshal(m)
	return string(data)
}

func leftPad2(value int) string {
	if value < 10 {
		return "0" + strconv.Itoa(value)
	}
	return strconv.Itoa(value)
}

func atoiDefault(value string, fallback int) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func joinOrganizePath(parentPath string, name string) string {
	parentPath = strings.TrimSpace(parentPath)
	parentPath = p115.CleanPath(parentPath)
	name = strings.Trim(strings.TrimSpace(name), "/")
	if isOrganizeVirtualCIDPath(parentPath) {
		parentPath = strings.TrimPrefix(parentPath, "/")
		if name == "" {
			return parentPath
		}
		return strings.TrimRight(parentPath, "/") + "/" + name
	}
	if parentPath == "/" {
		return "/" + name
	}
	return p115.CleanPath(parentPath + "/" + name)
}

func isOrganizeVirtualCIDPath(value string) bool {
	value = strings.TrimPrefix(strings.TrimSpace(value), "/")
	return strings.HasPrefix(value, "cid:")
}
