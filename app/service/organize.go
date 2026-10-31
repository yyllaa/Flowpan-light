package service

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const (
	organizeSourceCacheTTL       = 6 * time.Hour
	organizeRedundantScanTimeout = 90 * time.Second
)

type organizeSourceCacheEntry struct {
	entry     p115.Entry
	expiresAt time.Time
}

var (
	organizeSourceCacheMu sync.Mutex
	organizeSourceCache   = map[string]organizeSourceCacheEntry{}
)

type organizePreparedItem struct {
	item           p115.Entry
	plan           organizePlan
	runItem        OrganizeRunItem
	originalName   string
	sourceParentID int64
	terminal       bool
}

type organizeMoveOptions struct {
	DeferFailedMove bool
	RecognitionName string
	PreDeletedIDs   map[int64]bool
}

type p115OrganizeWorkGroup struct {
	Key       string
	Items     []p115.Entry
	SourceDir p115.Entry
}

type OrganizeConfigPayload struct {
	SourcePath string `json:"source_path"`
	SourceCID  string `json:"source_cid"`
	MoviePath  string `json:"movie_path"`
	TVPath     string `json:"tv_path"`

	ExistingPath   string   `json:"existing_path"`
	ExistingCID    string   `json:"existing_cid"`
	FailedPath     string   `json:"failed_path"`
	FailedCID      string   `json:"failed_cid"`
	RedundantPath  string   `json:"redundant_path"`
	RedundantCID   string   `json:"redundant_cid"`
	MediaExts      string   `json:"media_exts"`
	SidecarExts    string   `json:"sidecar_exts"`
	MinVideoSizeMB *float64 `json:"min_video_size_mb"`

	MovieDirRule    string `json:"movie_dir_rule"`
	MovieFileRule   string `json:"movie_file_rule"`
	TVDirRule       string `json:"tv_dir_rule"`
	TVSeasonDirRule string `json:"tv_season_dir_rule"`
	TVFileRule      string `json:"tv_file_rule"`

	CategoryRules      string `json:"category_rules"`
	TidyRules          string `json:"tidy_rules"`
	TidyNoRecordAction string `json:"tidy_no_record_action"`
	CustomWords        string `json:"custom_words"`
	CustomRegex        string `json:"custom_regex"`

	TMDBDomain      string `json:"tmdb_domain"`
	TMDBImageDomain string `json:"tmdb_image_domain"`
	TMDBAPIKey      string `json:"tmdb_api_key"`
	TMDBLanguage    string `json:"tmdb_language"`
	HTTPProxy       string `json:"http_proxy"`

	GPTStatus                    string          `json:"gpt_status"`
	OpenAIBaseURL                string          `json:"openai_base_url"`
	OpenAIModel                  string          `json:"openai_model"`
	OpenAIAPIKey                 string          `json:"openai_api_key"`
	OpenAIWireAPI                string          `json:"openai_wire_api"`
	OpenAIReasoningEffort        string          `json:"openai_reasoning_effort"`
	OpenAIDisableResponseStorage bool            `json:"openai_disable_response_storage"`
	AIConfig                     AIConfigPayload `json:"-"`
}

type OrganizeRunResult struct {
	Scanned   int                   `json:"scanned"`
	Moved     int                   `json:"moved"`
	Skipped   int                   `json:"skipped"`
	Failed    int                   `json:"failed"`
	Deferred  int                   `json:"deferred,omitempty"`
	Redundant int                   `json:"redundant"`
	Items     []OrganizeRunItem     `json:"items"`
	Config    OrganizeConfigPayload `json:"config"`
}

type OrganizeRunItem struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	MediaTitle string `json:"media_title,omitempty"`
	Year       string `json:"year,omitempty"`
	Season     int    `json:"season,omitempty"`
	Episode    int    `json:"episode,omitempty"`
	Category   string `json:"category,omitempty"`
	TargetPath string `json:"target_path"`
	Status     string `json:"status"`
	Message    string `json:"message"`
}

func (f *Flowpan) OrganizeConfig() OrganizeConfigPayload {
	return organizeConfigFromCoreConfig(f.Config())
}

func organizeConfigFromCoreConfig(currentConfig core.Config) OrganizeConfigPayload {
	return OrganizeConfigPayload{
		SourcePath:                   p115.CleanPath(currentConfig.OrganizeSourcePath),
		SourceCID:                    strings.TrimSpace(currentConfig.OrganizeSourceCID),
		MoviePath:                    p115.CleanPath(currentConfig.OrganizeMoviePath),
		TVPath:                       p115.CleanPath(currentConfig.OrganizeTVPath),
		ExistingPath:                 p115.CleanPath(currentConfig.OrganizeExistingPath),
		ExistingCID:                  strings.TrimSpace(currentConfig.OrganizeExistingCID),
		FailedPath:                   p115.CleanPath(currentConfig.OrganizeFailedPath),
		FailedCID:                    strings.TrimSpace(currentConfig.OrganizeFailedCID),
		RedundantPath:                p115.CleanPath(currentConfig.OrganizeRedundantPath),
		RedundantCID:                 strings.TrimSpace(currentConfig.OrganizeRedundantCID),
		MediaExts:                    currentConfig.OrganizeMediaExts,
		SidecarExts:                  currentConfig.OrganizeSidecarExts,
		MinVideoSizeMB:               float64Ptr(normalizeOrganizeMinVideoSizeMB(currentConfig.OrganizeMinVideoSizeMB)),
		MovieDirRule:                 currentConfig.OrganizeMovieDirRule,
		MovieFileRule:                currentConfig.OrganizeMovieFileRule,
		TVDirRule:                    currentConfig.OrganizeTVDirRule,
		TVSeasonDirRule:              currentConfig.OrganizeTVSeasonDirRule,
		TVFileRule:                   currentConfig.OrganizeTVFileRule,
		CategoryRules:                currentConfig.OrganizeCategoryRules,
		TidyRules:                    currentConfig.OrganizeTidyRules,
		TidyNoRecordAction:           normalizeOrganizeTidyNoRecordAction(currentConfig.OrganizeTidyNoRecordAction),
		CustomWords:                  currentConfig.OrganizeCustomWords,
		CustomRegex:                  currentConfig.OrganizeCustomRegex,
		TMDBDomain:                   currentConfig.OrganizeTMDBDomain,
		TMDBImageDomain:              currentConfig.OrganizeTMDBImageDomain,
		TMDBAPIKey:                   currentConfig.OrganizeTMDBAPIKey,
		TMDBLanguage:                 currentConfig.OrganizeTMDBLanguage,
		HTTPProxy:                    currentConfig.HTTPProxy,
		GPTStatus:                    currentConfig.OrganizeGPTStatus,
		OpenAIBaseURL:                currentConfig.OrganizeOpenAIBaseURL,
		OpenAIModel:                  currentConfig.OrganizeOpenAIModel,
		OpenAIAPIKey:                 currentConfig.OrganizeOpenAIAPIKey,
		OpenAIWireAPI:                normalizeOpenAIWireAPI(currentConfig.OrganizeOpenAIWireAPI),
		OpenAIReasoningEffort:        normalizeOpenAIReasoningEffort(currentConfig.OrganizeOpenAIReasoningEffort),
		OpenAIDisableResponseStorage: currentConfig.OrganizeOpenAIDisableResponseStorage,
		AIConfig:                     aiConfigFromCoreConfig(currentConfig),
	}
}

func (f *Flowpan) SaveOrganizeConfig(payload OrganizeConfigPayload) (OrganizeConfigPayload, error) {
	currentConfig := f.Config()
	cfg := mergeOrganizeConfig(organizeConfigFromCoreConfig(currentConfig), payload)
	if strings.TrimSpace(currentConfig.OrganizeFailedPath) == "" && strings.TrimSpace(payload.FailedPath) == "" {
		cfg.FailedPath = "/整理失败"
	}
	if err := protectOrganizeCategoryCIDLoss(currentConfig.OrganizeCategoryRules, cfg.CategoryRules); err != nil {
		return OrganizeConfigPayload{}, err
	}
	if err := validateOrganizeConfig(cfg); err != nil {
		return OrganizeConfigPayload{}, err
	}
	cfg.TidyNoRecordAction = normalizeOrganizeTidyNoRecordAction(cfg.TidyNoRecordAction)
	if err := f.updateConfig(func(current *core.Config) {
		current.OrganizeSourcePath = cfg.SourcePath
		current.OrganizeSourceCID = cfg.SourceCID
		current.OrganizeMoviePath = cfg.MoviePath
		current.OrganizeTVPath = cfg.TVPath
		current.OrganizeExistingPath = cfg.ExistingPath
		current.OrganizeExistingCID = cfg.ExistingCID
		current.OrganizeFailedPath = cfg.FailedPath
		current.OrganizeFailedCID = cfg.FailedCID
		current.OrganizeRedundantPath = cfg.RedundantPath
		current.OrganizeRedundantCID = cfg.RedundantCID
		current.OrganizeMediaExts = cfg.MediaExts
		current.OrganizeSidecarExts = cfg.SidecarExts
		current.OrganizeMinVideoSizeMB = organizeMinVideoSizeMBValue(cfg.MinVideoSizeMB)
		current.OrganizeMovieDirRule = cfg.MovieDirRule
		current.OrganizeMovieFileRule = cfg.MovieFileRule
		current.OrganizeTVDirRule = cfg.TVDirRule
		current.OrganizeTVSeasonDirRule = cfg.TVSeasonDirRule
		current.OrganizeTVFileRule = cfg.TVFileRule
		current.OrganizeCategoryRules = cfg.CategoryRules
		current.OrganizeTidyRules = cfg.TidyRules
		current.OrganizeTidyNoRecordAction = cfg.TidyNoRecordAction
		current.OrganizeCustomWords = cfg.CustomWords
		current.OrganizeCustomRegex = cfg.CustomRegex
		current.OrganizeTMDBDomain = cfg.TMDBDomain
		current.OrganizeTMDBImageDomain = cfg.TMDBImageDomain
		current.OrganizeTMDBAPIKey = cfg.TMDBAPIKey
		current.OrganizeTMDBLanguage = cfg.TMDBLanguage
		current.OrganizeGPTStatus = normalizeAIStatus(cfg.GPTStatus)
	}); err != nil {
		return OrganizeConfigPayload{}, err
	}
	return f.OrganizeConfig(), nil
}

func (f *Flowpan) Run115Organize(ctx context.Context, input OrganizeConfigPayload) (OrganizeRunResult, error) {
	if err := beginOrganizeTask("115"); err != nil {
		return OrganizeRunResult{}, err
	}
	defer endOrganizeTask("115")

	cfg := mergeOrganizeConfig(f.OrganizeConfig(), input)
	if err := validateOrganizeConfig(cfg); err != nil {
		return OrganizeRunResult{}, err
	}
	runtime, err := newOrganizeRuntime(cfg)
	if err != nil {
		return OrganizeRunResult{}, err
	}
	runtime.paths = f.paths
	runtime.logf = f.log
	source, sourceFromCache, err := f.organizeSourceEntry(ctx, cfg.SourcePath, cfg.SourceCID, false)
	if err != nil {
		return OrganizeRunResult{}, err
	}
	items, err := f.organizeSourceItems(ctx, source)
	if err != nil {
		if sourceFromCache {
			f.forgetOrganizeSourceEntry(cfg.SourcePath, source.ID)
			if freshSource, _, freshErr := f.organizeSourceEntry(ctx, cfg.SourcePath, cfg.SourceCID, true); freshErr == nil {
				if freshItems, retryErr := f.organizeSourceItems(ctx, freshSource); retryErr == nil {
					items = freshItems
					err = nil
				}
			}
		}
	}
	if err != nil {
		return OrganizeRunResult{}, err
	}
	workItems := filterOrganizeWorkItems(items, runtime)
	workItems = f.filterPending115OrganizeItems(workItems)
	result := OrganizeRunResult{Scanned: len(workItems), Config: cfg}
	logWriter, logErr := newOrganizeLogWriter(f.paths)
	if logErr != nil {
		f.log("[organize][115] log writer failed err=%v", logErr)
	}
	if logWriter != nil {
		defer func() {
			if err := logWriter.Close(); err != nil {
				f.log("[organize][115] log writer close failed err=%v", err)
			}
		}()
	}
	sidecarIndex := buildOrganizeSidecarIndex(items, runtime)
	groups := groupP115OrganizeWorkItems(workItems, source.Path, items)
	for groupIndex, group := range groups {
		if organizeStopRequested("115") && groupIndex > 0 {
			f.log("[organize][115] stop requested; remaining media groups skipped")
			break
		}
		f.log("[organize][115] group start key=%s items=%d", group.Key, len(group.Items))
		f.run115OrganizeGroup(ctx, group, runtime, logWriter, sidecarIndex, &result)
		f.log("[organize][115] group done key=%s items=%d", group.Key, len(group.Items))
		organizePauseBetweenGroups(ctx, "115", groupIndex, len(groups), f.log)
	}
	if organizeStopRequested("115") {
		f.log("[organize][115] stop requested; redundant cleanup skipped")
	} else {
		redundantCtx, cancelRedundant := context.WithTimeout(ctx, organizeRedundantScanTimeout)
		for _, runItem := range f.moveOrganizeRedundantItems(redundantCtx, source, runtime, logWriter) {
			appendOrganizeRunItem(&result, runItem)
			if runItem.Status == "deferred" {
				f.log("[organize][115] redundant cleanup deferred source=%s timeout=%s", source.Path, organizeRedundantScanTimeout)
			}
		}
		cancelRedundant()
	}
	f.log("[organize][115] done scanned=%d moved=%d skipped=%d failed=%d deferred=%d redundant=%d source=%s", result.Scanned, result.Moved, result.Skipped, result.Failed, result.Deferred, result.Redundant, cfg.SourcePath)
	return result, nil
}

func (f *Flowpan) run115OrganizeGroup(ctx context.Context, group p115OrganizeWorkGroup, runtime organizeRuntime, logWriter *organizeLogWriter, sidecarIndex map[int64][]p115.Entry, result *OrganizeRunResult) {
	options := organizeMoveOptions{DeferFailedMove: group.SourceDir.ID > 0}
	runItems := make([]OrganizeRunItem, 0, len(group.Items))
	batchGroups := map[organizeBatchKey][]organizePreparedItem{}
	deferredItems := make([]p115.Entry, 0)
	var batchOrder []organizeBatchKey
	for _, item := range group.Items {
		if prepared, ok := f.prepareBatchOrganizeItem(ctx, item, runtime, sidecarIndex); ok {
			if prepared.terminal {
				f.saveOrganizeRunLog(logWriter, item, organizePlan{}, prepared.runItem)
				runItems = append(runItems, prepared.runItem)
				continue
			}
			key := preparedOrganizeBatchKey(prepared)
			if _, exists := batchGroups[key]; !exists {
				batchOrder = append(batchOrder, key)
			}
			batchGroups[key] = append(batchGroups[key], prepared)
			continue
		}
		deferredItems = append(deferredItems, item)
	}
	preDelete := make([]int64, 0)
	for _, item := range deferredItems {
		prepared, ok := f.prepareBatchOrganizeItem(ctx, item, runtime, sidecarIndex)
		if ok && !prepared.terminal && prepared.plan.Existing.ID > 0 && prepared.plan.TidyDecision.Action == "replace" {
			preDelete = append(preDelete, prepared.plan.Existing.ID)
		}
	}
	if len(preDelete) > 0 {
		deleted, err := f.deleteOrganizeIDsBatched(ctx, preDelete)
		if err != nil {
			f.log("[organize][115] replace batch delete failed; fallback to per-item safety flow err=%v", err)
			options.PreDeletedIDs = deleted
		} else {
			options.PreDeletedIDs = deleted
		}
	}
	for _, item := range deferredItems {
		runItems = append(runItems, f.moveOrganizeItemWithOptions(ctx, item, runtime, logWriter, sidecarIndex, options))
	}
	for _, key := range batchOrder {
		group := batchGroups[key]
		batchGroup, fallbackGroup := f.splitPreparedOrganizeBatch(ctx, group, runtime)
		if len(fallbackGroup) > 0 && len(batchGroup) > 0 {
			f.log("[organize][115] batch split total=%d batch=%d fallback=%d target=%s", len(group), len(batchGroup), len(fallbackGroup), group[0].plan.TargetParentPath)
		}
		if len(batchGroup) < 2 {
			fallbackGroup = append(fallbackGroup, batchGroup...)
			batchGroup = nil
		}
		runItems = append(runItems, f.movePreparedOrganizeBatch(ctx, batchGroup, runtime, logWriter, sidecarIndex, options)...)
		for _, prepared := range fallbackGroup {
			runItems = append(runItems, f.moveOrganizeItemWithOptions(ctx, prepared.item, runtime, logWriter, sidecarIndex, options))
		}
	}
	if options.DeferFailedMove && ctx.Err() == nil {
		f.moveFailedOrganizeGroupDir(ctx, group, runtime, runItems, logWriter)
	}
	for _, runItem := range runItems {
		appendOrganizeRunItem(result, runItem)
	}
}

func (f *Flowpan) splitPreparedOrganizeBatch(ctx context.Context, group []organizePreparedItem, runtime organizeRuntime) ([]organizePreparedItem, []organizePreparedItem) {
	if len(group) == 0 {
		return nil, nil
	}
	targetCounts := map[string]int{}
	for _, prepared := range group {
		targetCounts[organizePreparedTargetKey(prepared)]++
	}
	batchGroup := make([]organizePreparedItem, 0, len(group))
	fallbackGroup := make([]organizePreparedItem, 0)
	reasonCounts := map[string]int{}
	for _, prepared := range group {
		reason := ""
		if targetCounts[organizePreparedTargetKey(prepared)] > 1 {
			reason = "duplicate-target"
		} else if existing, ok, err := runtime.findByName(ctx, f.client, prepared.plan.TargetParentID, prepared.plan.TargetName); err != nil {
			reason = "target-check-failed"
		} else if ok && existing.ID > 0 && existing.ID != prepared.item.ID {
			reason = "target-conflict"
		}
		if reason != "" {
			reasonCounts[reason]++
			fallbackGroup = append(fallbackGroup, prepared)
			continue
		}
		batchGroup = append(batchGroup, prepared)
	}
	if len(fallbackGroup) > 0 {
		f.log("[organize][115] batch fallback selected count=%d reasons=%v target=%s", len(fallbackGroup), reasonCounts, group[0].plan.TargetParentPath)
	}
	return batchGroup, fallbackGroup
}

// Batch only independently recognized episodes belonging to the same media and season.
// Movies and incomplete identities stay independent even if a custom rule shares a directory.
type organizeBatchKey struct {
	ParentID int64
	TMDBID   string
	Season   int
	FileID   int64
}

func preparedOrganizeBatchKey(prepared organizePreparedItem) organizeBatchKey {
	info := prepared.plan.Info
	key := organizeBatchKey{ParentID: prepared.plan.TargetParentID, TMDBID: strings.TrimSpace(info.TMDBID), Season: info.Video.SeasonNum}
	if info.Type != "tv" || key.TMDBID == "" || key.Season < 0 || info.Video.EpisodeNum <= 0 {
		key.FileID = prepared.item.ID
	}
	return key
}

func organizePreparedTargetKey(prepared organizePreparedItem) string {
	return strconv.FormatInt(prepared.plan.TargetParentID, 10) + "\x00" + prepared.plan.TargetName
}

func appendOrganizeRunItem(result *OrganizeRunResult, runItem OrganizeRunItem) {
	if result == nil {
		return
	}
	result.Items = append(result.Items, runItem)
	switch runItem.Status {
	case "moved":
		result.Moved++
	case "failed", "recognition_pending":
		result.Failed++
	case "deferred":
		result.Deferred++
	case "redundant":
		result.Redundant++
	default:
		result.Skipped++
	}
}

func (f *Flowpan) OrganizeLogsByProvider(provider string, limit int) ([]OrganizeLogEntry, error) {
	logs, err := listOrganizeLogsByProvider(f.paths, provider, limit)
	if err != nil {
		return nil, err
	}
	for index := range logs {
		logs[index].RecognitionActionable = organizeRecognitionLogActionable(logs[index])
	}
	return logs, nil
}

func (f *Flowpan) DeleteOrganizeLog(id int64) error {
	return deleteOrganizeLog(f.paths, id)
}

func (f *Flowpan) organizeSourceEntry(ctx context.Context, sourcePath string, sourceCID string, refresh bool) (p115.Entry, bool, error) {
	sourcePath = p115.CleanPath(sourcePath)
	if sourcePath == "" || sourcePath == "/" {
		return p115.Entry{}, false, errors.New("待整理目录不能为空")
	}
	if sourceID := organizeConfigCID(sourceCID); sourceID > 0 && !refresh {
		source := p115.Entry{ID: sourceID, IsDir: true, Path: sourcePath, Name: strings.Trim(sourcePath, "/")}
		rememberOrganizeSourceEntry(sourcePath, source)
		return source, true, nil
	}
	now := time.Now()
	if !refresh {
		organizeSourceCacheMu.Lock()
		cached, ok := organizeSourceCache[sourcePath]
		if ok && now.Before(cached.expiresAt) && cached.entry.ID > 0 {
			entry := cached.entry
			organizeSourceCacheMu.Unlock()
			return entry, true, nil
		}
		if ok {
			delete(organizeSourceCache, sourcePath)
		}
		organizeSourceCacheMu.Unlock()
	}
	sourceID, err := f.client.WebDirID(ctx, sourcePath)
	if err != nil {
		return p115.Entry{}, false, err
	}
	source := p115.Entry{ID: sourceID, IsDir: true, Path: sourcePath, Name: strings.Trim(sourcePath, "/")}
	rememberOrganizeSourceEntry(sourcePath, source)
	return source, false, nil
}

func rememberOrganizeSourceEntry(sourcePath string, source p115.Entry) {
	sourcePath = p115.CleanPath(sourcePath)
	if sourcePath == "" || sourcePath == "/" || source.ID <= 0 {
		return
	}
	source.IsDir = true
	source.Path = sourcePath
	if strings.TrimSpace(source.Name) == "" {
		source.Name = strings.Trim(sourcePath, "/")
	}
	organizeSourceCacheMu.Lock()
	cached := organizeSourceCache[sourcePath]
	cached.entry = source
	cached.expiresAt = time.Now().Add(organizeSourceCacheTTL)
	organizeSourceCache[sourcePath] = cached
	organizeSourceCacheMu.Unlock()
}

func organizeConfigCID(value string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func (f *Flowpan) organizeSourceEntryWithPickcode(ctx context.Context, source p115.Entry) p115.Entry {
	if source.ID <= 0 || source.Pickcode != "" {
		return source
	}
	info, err := f.client.WebInfoByID(ctx, source.ID)
	if err != nil {
		return source
	}
	source.Name = firstNonEmpty(info.Name, source.Name)
	source.Pickcode = info.Pickcode
	source.ParentID = info.ParentID
	rememberOrganizeSourceEntry(source.Path, source)
	return source
}

func (f *Flowpan) forgetOrganizeSourceEntry(sourcePath string, sourceID int64) {
	sourcePath = p115.CleanPath(sourcePath)
	if sourcePath == "" {
		return
	}
	organizeSourceCacheMu.Lock()
	defer organizeSourceCacheMu.Unlock()
	cached, ok := organizeSourceCache[sourcePath]
	if !ok || sourceID <= 0 || cached.entry.ID == sourceID {
		delete(organizeSourceCache, sourcePath)
	}
}

func (f *Flowpan) organizeSourceItems(ctx context.Context, source p115.Entry) ([]p115.Entry, error) {
	source = f.organizeSourceEntryWithPickcode(ctx, source)
	if source.Pickcode != "" {
		dirs, files, err := f.client.WebDownloadTree(ctx, source)
		if err == nil {
			return append(dirs, files...), nil
		}
		f.log("[organize][115] tree scan failed source=%s err=%v; fallback=recursive-list", source.Path, err)
		return f.organizeSourceItemsByList(ctx, source)
	}
	return f.organizeSourceItemsByList(ctx, source)
}

func (f *Flowpan) organizeSourceItemsByList(ctx context.Context, source p115.Entry) ([]p115.Entry, error) {
	var files []p115.Entry
	stack := []p115.Entry{source}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		children, err := f.client.WebListAll(ctx, current.ID)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			child.Path = joinOrganizePath(current.Path, child.Name)
			if child.ParentID == 0 {
				child.ParentID = current.ID
			}
			if child.IsDir {
				files = append(files, child)
				stack = append(stack, child)
				continue
			}
			files = append(files, child)
		}
	}
	return files, nil
}

func buildOrganizeSidecarIndex(items []p115.Entry, runtime organizeRuntime) map[int64][]p115.Entry {
	index := make(map[int64][]p115.Entry)
	for _, item := range items {
		if item.ParentID <= 0 || item.IsDir || !runtime.isSidecarFile(item.Name) {
			continue
		}
		index[item.ParentID] = append(index[item.ParentID], item)
	}
	return index
}

func filterOrganizeWorkItems(items []p115.Entry, runtime organizeRuntime) []p115.Entry {
	result := make([]p115.Entry, 0, len(items))
	mediaByParent := map[int64][]string{}
	for _, item := range items {
		if item.IsDir {
			continue
		}
		if runtime.isMediaFile(item.Name) && !runtime.isKnownAdMediaFile(item.Name) {
			result = append(result, item)
			mediaByParent[item.ParentID] = append(mediaByParent[item.ParentID], strings.TrimSuffix(item.Name, pathExt(item.Name)))
		}
	}
	for _, item := range items {
		if item.IsDir || !runtime.isSidecarFile(item.Name) || organizeSubtitleMatchesMedia(item.Name, mediaByParent[item.ParentID]) {
			continue
		}
		result = append(result, item)
	}
	return result
}

func organizeSubtitleMatchesMedia(name string, mediaBases []string) bool {
	if len(mediaBases) == 0 {
		return false
	}
	for _, base := range mediaBases {
		if _, ok := organizeSidecarSuffix(base, name); ok {
			return true
		}
	}
	return false
}

func groupP115OrganizeWorkItems(items []p115.Entry, sourcePath string, allItems []p115.Entry) []p115OrganizeWorkGroup {
	dirIndex := buildP115OrganizeDirIndex(allItems)
	groupIndex := map[string]int{}
	groups := make([]p115OrganizeWorkGroup, 0)
	flatIndex := -1
	for _, item := range items {
		// Pool source-root files for preparation, not recognition: each file builds its
		// own plan, then run115OrganizeGroup separates the resolved destinations.
		itemPath := cleanOrganizeGroupPath(item.Path)
		source := cleanOrganizeGroupPath(sourcePath)
		slash := strings.LastIndex(itemPath, "/")
		if !item.IsDir && source != "" && slash >= 0 && itemPath[:slash] == source {
			if flatIndex < 0 {
				flatIndex = len(groups)
				groups = append(groups, p115OrganizeWorkGroup{Key: source + " [flat-files]"})
			}
			groups[flatIndex].Items = append(groups[flatIndex].Items, item)
			continue
		}
		key := organizeMediaGroupKey(item.Path, sourcePath, item.Name)
		index, ok := groupIndex[key]
		if !ok {
			index = len(groups)
			groupIndex[key] = index
			groups = append(groups, p115OrganizeWorkGroup{Key: key, SourceDir: dirIndex[key]})
		}
		groups[index].Items = append(groups[index].Items, item)
	}
	return groups
}

func buildP115OrganizeDirIndex(items []p115.Entry) map[string]p115.Entry {
	index := map[string]p115.Entry{}
	for _, item := range items {
		if !item.IsDir || item.ID <= 0 || strings.TrimSpace(item.Path) == "" {
			continue
		}
		key := cleanOrganizeGroupPath(item.Path)
		if key == "" {
			continue
		}
		index[key] = item
	}
	return index
}

func organizeMediaGroupKey(itemPath string, sourcePath string, fallbackName string) string {
	itemPath = cleanOrganizeGroupPath(itemPath)
	sourcePath = cleanOrganizeGroupPath(sourcePath)
	if itemPath == "" {
		return strings.TrimSpace(fallbackName)
	}
	parent := itemPath
	if slash := strings.LastIndex(parent, "/"); slash >= 0 {
		parent = parent[:slash]
	}
	parent = strings.Trim(parent, "/")
	source := strings.Trim(sourcePath, "/")
	if parent == "" || parent == source {
		return strings.TrimSpace(fallbackName)
	}
	parent = trimOrganizeSeasonGroup(parent)
	if parent == "" || parent == source {
		return strings.TrimSpace(fallbackName)
	}
	return parent
}

func cleanOrganizeGroupPath(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" {
		return ""
	}
	parts := strings.Split(value, "/")
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || part == "." {
			continue
		}
		cleaned = append(cleaned, part)
	}
	return strings.Join(cleaned, "/")
}

func trimOrganizeSeasonGroup(parent string) string {
	parts := strings.Split(strings.Trim(parent, "/"), "/")
	if len(parts) <= 1 {
		return parent
	}
	last := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
	if strings.HasPrefix(last, "season ") || strings.HasPrefix(last, "season") || (strings.HasPrefix(last, "s") && len(last) <= 4) || strings.HasPrefix(last, "第") && strings.Contains(last, "季") {
		return strings.Join(parts[:len(parts)-1], "/")
	}
	return parent
}

func (f *Flowpan) prepareBatchOrganizeItem(ctx context.Context, item p115.Entry, runtime organizeRuntime, sidecarIndex map[int64][]p115.Entry) (organizePreparedItem, bool) {
	if item.ID <= 0 || strings.TrimSpace(item.Name) == "" {
		return organizePreparedItem{}, false
	}
	if item.IsDir || !runtime.isMediaFile(item.Name) || runtime.isKnownAdMediaFile(item.Name) || runtime.shouldSkipSmallVideo(item) {
		return organizePreparedItem{}, false
	}
	if len(sidecarIndex[item.ParentID]) > 0 {
		return organizePreparedItem{}, false
	}
	plan, skipReason := runtime.buildPlan(ctx, f.client, item)
	if skipReason != "" {
		if isOrganizeRecognitionFailure(skipReason) && !strings.HasPrefix(skipReason, organizeRecognitionExhaustedPrefix) {
			return organizePreparedItem{
				item:     item,
				runItem:  newOrganizeRecognitionPendingItem(item.Name, skipReason),
				terminal: true,
			}, true
		}
		return organizePreparedItem{}, false
	}
	if plan.Existing.ID > 0 || (plan.Info.Type != "tv" && plan.Info.Type != "movie") || plan.TargetParentID <= 0 {
		return organizePreparedItem{}, false
	}
	if item.ParentID == plan.TargetParentID && (plan.RenameTo == "" || plan.RenameTo == item.Name) {
		return organizePreparedItem{}, false
	}
	runItem := OrganizeRunItem{
		Name:       item.Name,
		Status:     "skipped",
		Kind:       plan.Info.Type,
		MediaTitle: plan.Info.Title,
		Year:       plan.Info.Year,
		Season:     plan.Info.Video.SeasonNum,
		Episode:    plan.Info.Video.EpisodeNum,
		Category:   plan.Info.Category,
		TargetPath: plan.TargetPath,
	}
	return organizePreparedItem{
		item:           item,
		plan:           plan,
		runItem:        runItem,
		originalName:   item.Name,
		sourceParentID: item.ParentID,
	}, true
}

func (f *Flowpan) movePreparedOrganizeBatch(ctx context.Context, group []organizePreparedItem, runtime organizeRuntime, logWriter *organizeLogWriter, sidecarIndex map[int64][]p115.Entry, options organizeMoveOptions) []OrganizeRunItem {
	if len(group) == 0 {
		return nil
	}
	for _, prepared := range group {
		existing, ok, err := runtime.findByName(ctx, f.client, prepared.plan.TargetParentID, prepared.plan.TargetName)
		if err != nil || (ok && existing.ID > 0 && existing.ID != prepared.item.ID) {
			reason := "target-conflict"
			if err != nil {
				reason = "target-check-failed: " + err.Error()
			}
			return f.movePreparedOrganizeFallback(ctx, group, runtime, logWriter, sidecarIndex, reason, options)
		}
	}

	renames := map[int64]string{}
	for _, prepared := range group {
		if prepared.plan.RenameTo != "" && prepared.plan.RenameTo != prepared.item.Name {
			renames[prepared.item.ID] = prepared.plan.RenameTo
		}
	}
	if len(renames) > 0 {
		if _, err := f.client.WebBatchRename(ctx, renames); err != nil {
			return f.movePreparedOrganizeFallback(ctx, group, runtime, logWriter, sidecarIndex, "batch-rename-failed: "+err.Error(), options)
		}
		f.log("[organize][115] batch renamed count=%d target=%s", len(renames), group[0].plan.TargetParentPath)
		for i := range group {
			if group[i].plan.RenameTo == "" || group[i].plan.RenameTo == group[i].item.Name {
				continue
			}
			runtime.forgetEntry(group[i].item.ParentID, group[i].item.Name)
			group[i].item.Name = group[i].plan.RenameTo
			runtime.rememberEntry(group[i].item.ParentID, group[i].item)
		}
	}

	moveIDs := make([]int64, 0, len(group))
	for _, prepared := range group {
		if prepared.item.ParentID != prepared.plan.TargetParentID {
			moveIDs = append(moveIDs, prepared.item.ID)
		}
	}
	if len(moveIDs) > 0 {
		if _, err := f.client.WebMove(ctx, moveIDs, group[0].plan.TargetParentID); err != nil {
			return f.movePreparedOrganizeFallback(ctx, group, runtime, logWriter, sidecarIndex, "batch-move-failed: "+err.Error(), options)
		}
		f.log("[organize][115] batch moved count=%d target=%s", len(moveIDs), group[0].plan.TargetParentPath)
		for i := range group {
			if group[i].item.ParentID == group[i].plan.TargetParentID {
				continue
			}
			runtime.forgetEntry(group[i].item.ParentID, group[i].item.Name)
			group[i].item.ParentID = group[i].plan.TargetParentID
			runtime.rememberEntry(group[i].plan.TargetParentID, group[i].item)
		}
	}

	result := make([]OrganizeRunItem, 0, len(group))
	movedCount := 0
	renamedCount := 0
	unchangedCount := 0
	for _, prepared := range group {
		runItem := prepared.runItem
		renamed := prepared.plan.RenameTo != "" && prepared.plan.RenameTo != prepared.originalName
		moved := prepared.sourceParentID != prepared.plan.TargetParentID
		if !moved && !renamed {
			runItem.Message = "已在目标目录"
			f.saveOrganizeRunLog(logWriter, prepared.item, prepared.plan, runItem)
			result = append(result, runItem)
			unchangedCount++
			continue
		}
		runItem.Status = "moved"
		switch {
		case moved && renamed:
			runItem.Message = "已重命名并移动"
		case renamed:
			runItem.Message = "已重命名"
		default:
			runItem.Message = "已移动"
		}
		f.saveOrganizeRunLog(logWriter, prepared.item, prepared.plan, runItem)
		if moved {
			movedCount++
		}
		if renamed {
			renamedCount++
		}
		result = append(result, runItem)
	}
	f.log("[organize][115] batch done count=%d moved=%d renamed=%d unchanged=%d target=%s", len(group), movedCount, renamedCount, unchangedCount, group[0].plan.TargetParentPath)
	return result
}

func (f *Flowpan) movePreparedOrganizeFallback(ctx context.Context, group []organizePreparedItem, runtime organizeRuntime, logWriter *organizeLogWriter, sidecarIndex map[int64][]p115.Entry, reason string, options organizeMoveOptions) []OrganizeRunItem {
	f.log("[organize][115] batch fallback count=%d reason=%s", len(group), reason)
	result := make([]OrganizeRunItem, 0, len(group))
	for _, prepared := range group {
		result = append(result, f.moveOrganizeItemWithOptions(ctx, prepared.item, runtime, logWriter, sidecarIndex, options))
	}
	return result
}

func (f *Flowpan) moveOrganizeItemWithOptions(ctx context.Context, item p115.Entry, runtime organizeRuntime, logWriter *organizeLogWriter, sidecarIndex map[int64][]p115.Entry, options organizeMoveOptions) OrganizeRunItem {
	runItem := OrganizeRunItem{Name: item.Name, Status: "skipped"}
	originalName := item.Name
	sourceParentID := item.ParentID
	if item.ID <= 0 || strings.TrimSpace(item.Name) == "" {
		runItem.Message = "缺少文件 ID 或名称"
		return runItem
	}
	if item.IsDir {
		runItem.Message = "非媒体文件"
		return runItem
	}
	if !runtime.isMediaFile(item.Name) {
		if runtime.isSidecarFile(item.Name) {
			return f.moveStandaloneOrganizeSubtitle(ctx, item, runtime, logWriter)
		}
		runItem.Message = "非媒体文件"
		return runItem
	}
	if runtime.isKnownAdMediaFile(item.Name) {
		runItem.Message = "广告小视频，等待冗余清理"
		f.saveOrganizeRunLog(logWriter, item, organizePlan{}, runItem)
		f.log("[organize][115] skip ad media id=%d name=%s size=%d", item.ID, item.Name, item.Size)
		return runItem
	}
	if runtime.shouldSkipSmallVideo(item) {
		minMB := strconv.FormatFloat(organizeMinVideoSizeMBValue(runtime.cfg.MinVideoSizeMB), 'f', -1, 64)
		runItem.Message = "视频小于最小整理大小 " + minMB + "MB"
		f.saveOrganizeRunLog(logWriter, item, organizePlan{}, runItem)
		f.log("[organize][115] skip small video id=%d name=%s size=%d min_mb=%s", item.ID, item.Name, item.Size, minMB)
		return runItem
	}
	recognitionItem := item
	if strings.TrimSpace(options.RecognitionName) != "" {
		recognitionItem.Name = strings.TrimSpace(options.RecognitionName)
		recognitionItem.Path = recognitionItem.Name
	}
	plan, skipReason := runtime.buildPlan(ctx, f.client, recognitionItem)
	if skipReason != "" {
		if isOrganizeRecognitionFailure(skipReason) && !strings.HasPrefix(skipReason, organizeRecognitionExhaustedPrefix) {
			runItem = newOrganizeRecognitionPendingItem(recognitionItem.Name, skipReason)
			logItem := item
			logItem.Name = recognitionItem.Name
			f.saveOrganizeRunLog(logWriter, logItem, plan, runItem)
			return runItem
		}
		runItem.Status = "failed"
		runItem.Message = skipReason
		if ctx.Err() != nil {
			runItem.Message = ctx.Err().Error()
			return runItem
		}
		if !options.DeferFailedMove {
			if targetPath, err := f.moveOrganizeToConfiguredDir(ctx, item, runtime.cfg.FailedPath, "整理失败", runtime); err == nil {
				runItem.TargetPath = targetPath
				runItem.Message += "；已移入整理失败目录"
				targetID, targetErr := runtime.ensureConfiguredWebDirPath(ctx, f.client, runtime.cfg.FailedPath)
				if targetErr == nil {
					failedPlan := organizePlan{TargetName: path.Base(targetPath), TargetParentID: targetID, TargetParentPath: runtime.cfg.FailedPath}
					runItem.Message = appendOrganizeSidecarMessage(runItem.Message, f.moveOrganizeSidecars(ctx, item.ParentID, item, item.Name, failedPlan, runtime, sidecarIndex))
				}

			} else {
				runItem.Message += "；移入整理失败目录失败：" + err.Error()
				f.log("[organize][115] failed-file move failed id=%d name=%s err=%v", item.ID, item.Name, err)
			}
		}
		f.saveOrganizeRunLog(logWriter, item, plan, runItem)
		return runItem
	}
	preDeleted := plan.Existing.ID > 0 && options.PreDeletedIDs[plan.Existing.ID]
	if plan.Existing.ID > 0 && !preDeleted {
		f.refineOrganizeTidyDecision(&plan, runtime)
	}
	runItem.Kind = plan.Info.Type
	runItem.MediaTitle = plan.Info.Title
	runItem.Year = plan.Info.Year
	runItem.Season = plan.Info.Video.SeasonNum
	runItem.Episode = plan.Info.Video.EpisodeNum
	runItem.Category = plan.Info.Category
	runItem.TargetPath = plan.TargetPath
	f.log("[organize][115] plan id=%d name=%s type=%s category=%s target=%s", item.ID, item.Name, plan.Info.Type, plan.Info.Category, plan.TargetPath)

	replaceStaged := false
	replaceOriginalName := ""
	replaceStagedName := ""
	rollbackReplace := func() {
		if !replaceStaged || replaceOriginalName == "" {
			return
		}
		if _, err := f.client.WebRename(ctx, plan.Existing.ID, replaceOriginalName); err != nil {
			f.log("[organize][115] tidy rollback failed old=%d staged=%s original=%s err=%v", plan.Existing.ID, replaceStagedName, replaceOriginalName, err)
			return
		}
		runtime.forgetEntry(plan.TargetParentID, replaceStagedName)
		rolledBack := plan.Existing
		rolledBack.Name = replaceOriginalName
		runtime.rememberEntry(plan.TargetParentID, rolledBack)
		f.log("[organize][115] tidy rollback old=%d original=%s", plan.Existing.ID, replaceOriginalName)
	}

	if plan.Existing.ID > 0 {
		switch plan.TidyDecision.Action {
		case "replace":
			replaceOriginalName = plan.Existing.Name
			replaceStagedName = replaceOrganizeStagedName(plan.Existing.Name, plan.Existing.ID, item.ID)
			if _, err := f.client.WebRename(ctx, plan.Existing.ID, replaceStagedName); err != nil {
				runItem = f.failOrganizeItemWithOptions(ctx, item, plan, runItem, runtime.cfg.FailedPath, "洗版暂存旧文件失败："+err.Error(), runtime, options)
				f.saveOrganizeRunLog(logWriter, item, plan, runItem)
				return runItem
			}
			replaceStaged = true
			runtime.forgetEntry(plan.TargetParentID, replaceOriginalName)
			staged := plan.Existing
			staged.Name = replaceStagedName
			runtime.rememberEntry(plan.TargetParentID, staged)
			f.log("[organize][115] tidy stage old=%d new=%d staged=%s rule=%s reason=%s", plan.Existing.ID, item.ID, replaceStagedName, plan.TidyDecision.RuleName, plan.TidyDecision.Reason)
		case "coexist":
			plan.TargetName = coexistOrganizeName(plan.TargetName, item.ID)
			plan.RenameTo = plan.TargetName
			plan.TargetPath = joinOrganizePath(plan.TargetParentPath, plan.TargetName)
		default:
			runItem.Message = "目标已存在，洗版策略跳过：" + firstNonEmpty(plan.TidyDecision.RuleName, plan.TidyDecision.Mode)
			if plan.TidyDecision.Reason != "" {
				runItem.Message += "，" + plan.TidyDecision.Reason
			}
			if targetPath, err := f.moveOrganizeToConfiguredDir(ctx, item, runtime.cfg.ExistingPath, "已存在", runtime); err == nil {
				runItem.TargetPath = targetPath
				runItem.Message += "；已移入已存在目录"
			} else {
				f.log("[organize][115] existing-file move failed id=%d name=%s err=%v", item.ID, item.Name, err)
			}
			f.saveOrganizeRunLog(logWriter, item, plan, runItem)
			return runItem
		}
	}

	renamed := false
	if plan.RenameTo != "" && plan.RenameTo != item.Name {
		if _, err := f.client.WebRename(ctx, item.ID, plan.RenameTo); err != nil {
			rollbackReplace()
			runItem = f.failOrganizeItemWithOptions(ctx, item, plan, runItem, runtime.cfg.FailedPath, err.Error(), runtime, options)
			f.saveOrganizeRunLog(logWriter, item, plan, runItem)
			f.log("[organize][115] rename failed id=%d name=%s new=%s err=%v", item.ID, item.Name, plan.RenameTo, err)
			return runItem
		}
		renamed = true
		runtime.forgetEntry(item.ParentID, item.Name)
		f.log("[organize][115] renamed id=%d old=%s new=%s", item.ID, item.Name, plan.RenameTo)
		item.Name = plan.RenameTo
		runtime.rememberEntry(item.ParentID, item)
	}

	moved := false
	if item.ParentID != plan.TargetParentID {
		if _, err := f.client.WebMove(ctx, []int64{item.ID}, plan.TargetParentID); err != nil {
			rollbackReplace()
			runItem = f.failOrganizeItemWithOptions(ctx, item, plan, runItem, runtime.cfg.FailedPath, err.Error(), runtime, options)
			f.saveOrganizeRunLog(logWriter, item, plan, runItem)
			f.log("[organize][115] move failed id=%d name=%s target=%s err=%v", item.ID, item.Name, plan.TargetParentPath, err)
			return runItem
		}
		moved = true
		runtime.forgetEntry(item.ParentID, item.Name)
		item.ParentID = plan.TargetParentID
		runtime.rememberEntry(plan.TargetParentID, item)
	}
	sidecarSummary := f.moveOrganizeSidecars(ctx, sourceParentID, item, originalName, plan, runtime, sidecarIndex)

	if !moved && !renamed {
		runItem.Message = "已在目标目录"
		f.saveOrganizeRunLog(logWriter, item, plan, runItem)
		return runItem
	}
	runItem.Status = "moved"
	switch {
	case moved && renamed:
		runItem.Message = "已重命名并移动"
	case renamed:
		runItem.Message = "已重命名"
	default:
		runItem.Message = "已移动"
	}
	runItem.Message = appendOrganizeSidecarMessage(runItem.Message, sidecarSummary)
	if replaceStaged {
		if _, err := f.client.WebDelete(ctx, []int64{plan.Existing.ID}); err != nil {
			runItem.Message += "；旧文件清理失败：" + err.Error()
			f.log("[organize][115] tidy cleanup failed old=%d staged=%s err=%v", plan.Existing.ID, replaceStagedName, err)
		} else {
			runItem.Message += "；洗版替换"
			if plan.TidyDecision.Reason != "" {
				runItem.Message += "：" + plan.TidyDecision.Reason
			}
			runtime.forgetEntry(plan.TargetParentID, replaceStagedName)
			f.log("[organize][115] tidy replace old=%d new=%d target=%s reason=%s", plan.Existing.ID, item.ID, plan.TargetPath, plan.TidyDecision.Reason)
		}
	}
	f.saveOrganizeRunLog(logWriter, item, plan, runItem)
	f.log("[organize][115] done id=%d name=%s target=%s moved=%t renamed=%t", item.ID, item.Name, plan.TargetPath, moved, renamed)
	return runItem
}

const organizeDeleteBatchMax = 50
const organizeDeleteMaxAttempts = 5
const organizeDeleteRetryDelay = 2 * time.Second

func (f *Flowpan) deleteOrganizeIDsBatched(ctx context.Context, ids []int64) (map[int64]bool, error) {
	ids = uniquePositiveInt64(ids)
	deleted := make(map[int64]bool, len(ids))
	if len(ids) == 0 {
		return deleted, nil
	}
	batchCount := (len(ids) + organizeDeleteBatchMax - 1) / organizeDeleteBatchMax
	batchSize := (len(ids) + batchCount - 1) / batchCount
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		var err error
		for attempt := 1; attempt <= organizeDeleteMaxAttempts; attempt++ {
			f.log("[organize][115] replace batch delete start=%d count=%d attempt=%d/%d", start, len(batch), attempt, organizeDeleteMaxAttempts)
			_, err = f.client.WebDelete(ctx, batch)
			if err == nil || p115.IsFileNotFoundError(err) {
				for _, id := range batch {
					deleted[id] = true
				}
				f.log("[organize][115] replace batch delete success start=%d count=%d attempts=%d", start, len(batch), attempt)
				break
			}
			if attempt < organizeDeleteMaxAttempts {
				f.log("[organize][115] replace batch delete retry start=%d count=%d retry_in=2s err=%v", start, len(batch), err)
				select {
				case <-ctx.Done():
					return deleted, ctx.Err()
				case <-time.After(organizeDeleteRetryDelay):
				}
			}
		}
		if err != nil && !p115.IsFileNotFoundError(err) {
			return deleted, err
		}
	}
	return deleted, nil
}

func (f *Flowpan) moveStandaloneOrganizeSubtitle(ctx context.Context, item p115.Entry, runtime organizeRuntime, logWriter *organizeLogWriter) OrganizeRunItem {
	runItem := OrganizeRunItem{Name: item.Name, Status: "skipped", Kind: "subtitle"}
	plan, skipReason := runtime.buildStandaloneSubtitlePlan(ctx, f.client, item)
	if skipReason != "" {
		runItem.Status = "failed"
		runItem.Message = skipReason
		if targetPath, err := f.moveOrganizeToConfiguredDir(ctx, item, runtime.cfg.FailedPath, "整理失败", runtime); err == nil {
			runItem.TargetPath = targetPath
			runItem.Message += "；已移入整理失败目录"
		} else {
			f.log("[organize][115] standalone subtitle failed-file move failed id=%d name=%s err=%v", item.ID, item.Name, err)
		}
		f.saveOrganizeRunLog(logWriter, item, plan, runItem)
		return runItem
	}

	runItem.Kind = plan.Info.Type
	runItem.MediaTitle = plan.Info.Title
	runItem.Year = plan.Info.Year
	runItem.Season = plan.Info.Video.SeasonNum
	runItem.Episode = plan.Info.Video.EpisodeNum
	runItem.Category = plan.Info.Category
	runItem.TargetPath = plan.TargetPath
	f.log("[organize][115] standalone subtitle plan id=%d name=%s type=%s category=%s target=%s", item.ID, item.Name, plan.Info.Type, plan.Info.Category, plan.TargetPath)

	if plan.Existing.ID > 0 {
		runItem.Message = "目标字幕已存在"
		if targetPath, err := f.moveOrganizeToConfiguredDir(ctx, item, runtime.cfg.ExistingPath, "已存在", runtime); err == nil {
			runItem.TargetPath = targetPath
			runItem.Message += "；已移入已存在目录"
		} else {
			f.log("[organize][115] standalone subtitle existing-file move failed id=%d name=%s err=%v", item.ID, item.Name, err)
		}
		f.saveOrganizeRunLog(logWriter, item, plan, runItem)
		return runItem
	}

	renamed := false
	if plan.RenameTo != "" && plan.RenameTo != item.Name {
		if _, err := f.client.WebRename(ctx, item.ID, plan.RenameTo); err != nil {
			runItem = f.failOrganizeItem(ctx, item, plan, runItem, runtime.cfg.FailedPath, "字幕重命名失败："+err.Error(), runtime)
			f.saveOrganizeRunLog(logWriter, item, plan, runItem)
			f.log("[organize][115] standalone subtitle rename failed id=%d name=%s new=%s err=%v", item.ID, item.Name, plan.RenameTo, err)
			return runItem
		}
		renamed = true
		runtime.forgetEntry(item.ParentID, item.Name)
		f.log("[organize][115] standalone subtitle renamed id=%d old=%s new=%s", item.ID, item.Name, plan.RenameTo)
		item.Name = plan.RenameTo
		runtime.rememberEntry(item.ParentID, item)
	}

	moved := false
	if item.ParentID != plan.TargetParentID {
		if _, err := f.client.WebMove(ctx, []int64{item.ID}, plan.TargetParentID); err != nil {
			runItem = f.failOrganizeItem(ctx, item, plan, runItem, runtime.cfg.FailedPath, "字幕移动失败："+err.Error(), runtime)
			f.saveOrganizeRunLog(logWriter, item, plan, runItem)
			f.log("[organize][115] standalone subtitle move failed id=%d name=%s target=%s err=%v", item.ID, item.Name, plan.TargetParentPath, err)
			return runItem
		}
		moved = true
		runtime.forgetEntry(item.ParentID, item.Name)
		item.ParentID = plan.TargetParentID
		runtime.rememberEntry(plan.TargetParentID, item)
	}

	if !moved && !renamed {
		runItem.Message = "字幕已在目标目录"
		f.saveOrganizeRunLog(logWriter, item, plan, runItem)
		return runItem
	}
	runItem.Status = "moved"
	switch {
	case moved && renamed:
		runItem.Message = "字幕已重命名并移动"
	case renamed:
		runItem.Message = "字幕已重命名"
	default:
		runItem.Message = "字幕已移动"
	}
	f.saveOrganizeRunLog(logWriter, item, plan, runItem)
	return runItem
}

func (f *Flowpan) failOrganizeItem(ctx context.Context, item p115.Entry, plan organizePlan, runItem OrganizeRunItem, failedPath string, message string, runtime organizeRuntime) OrganizeRunItem {
	return f.failOrganizeItemWithOptions(ctx, item, plan, runItem, failedPath, message, runtime, organizeMoveOptions{})
}

func (f *Flowpan) failOrganizeItemWithOptions(ctx context.Context, item p115.Entry, plan organizePlan, runItem OrganizeRunItem, failedPath string, message string, runtime organizeRuntime, options organizeMoveOptions) OrganizeRunItem {
	runItem.Status = "failed"
	runItem.Name = item.Name
	runItem.Message = message
	if !options.DeferFailedMove {
		if targetPath, err := f.moveOrganizeToConfiguredDir(ctx, item, failedPath, "整理失败", runtime); err == nil {
			runItem.TargetPath = targetPath
			runItem.Message += "；已移入整理失败目录"
		} else {
			f.log("[organize][115] failed-file move failed id=%d name=%s err=%v", item.ID, item.Name, err)
		}
	}
	if runItem.TargetPath == "" {
		runItem.TargetPath = plan.TargetPath
	}
	return runItem
}

func (f *Flowpan) moveFailedOrganizeGroupDir(ctx context.Context, group p115OrganizeWorkGroup, runtime organizeRuntime, runItems []OrganizeRunItem, logWriter *organizeLogWriter) {
	failed := 0
	for _, item := range runItems {
		if item.Status == "failed" {
			failed++
		}
	}
	if failed == 0 || group.SourceDir.ID <= 0 {
		return
	}
	targetPath, err := f.moveOrganizeToConfiguredDir(ctx, group.SourceDir, runtime.cfg.FailedPath, "整理失败", runtime)
	if err != nil {
		for i := range runItems {
			if runItems[i].Status == "failed" {
				runItems[i].Message += "；移入整理失败目录失败：" + err.Error()
			}
		}
		for _, item := range group.Items {
			logWriter.UpdateFailure(item.ID, "", "；移入整理失败目录失败："+err.Error())
		}
		f.log("[organize][115] failed-group move failed key=%s id=%d name=%s err=%v", group.Key, group.SourceDir.ID, group.SourceDir.Name, err)
		return
	}
	for i := range runItems {
		if runItems[i].Status != "failed" {
			continue
		}
		runItems[i].TargetPath = targetPath
		runItems[i].Message += "；源目录已移入整理失败目录"
	}
	for _, item := range group.Items {
		logWriter.UpdateFailure(item.ID, targetPath, "；源目录已移入整理失败目录")
	}
	f.log("[organize][115] failed-group moved key=%s failed=%d total=%d target=%s", group.Key, failed, len(runItems), targetPath)
}

func (f *Flowpan) moveOrganizeToConfiguredDir(ctx context.Context, item p115.Entry, dirPath string, label string, runtime organizeRuntime) (string, error) {
	dirPath = p115.CleanPath(dirPath)
	if dirPath == "" || dirPath == "/" {
		return "", errors.New(label + "目录未配置")
	}
	targetID, err := runtime.ensureConfiguredWebDirPath(ctx, f.client, dirPath)
	if err != nil {
		return "", err
	}
	targetName := item.Name
	if existing, ok, err := runtime.findByName(ctx, f.client, targetID, targetName); err == nil && ok && existing.ID > 0 && existing.ID != item.ID {
		targetName = coexistOrganizeName(targetName, item.ID)
		if _, err := f.client.WebRename(ctx, item.ID, targetName); err != nil {
			return "", err
		}
		runtime.forgetEntry(item.ParentID, item.Name)
		item.Name = targetName
		runtime.rememberEntry(item.ParentID, item)
	}
	if item.ParentID != targetID {
		if _, err := f.client.WebMove(ctx, []int64{item.ID}, targetID); err != nil {
			return "", err
		}
		runtime.forgetEntry(item.ParentID, item.Name)
		item.ParentID = targetID
	}
	runtime.rememberEntry(targetID, item)
	return joinOrganizePath(dirPath, targetName), nil
}

func (f *Flowpan) moveOrganizeRedundantItems(ctx context.Context, source p115.Entry, runtime organizeRuntime, logWriter *organizeLogWriter) []OrganizeRunItem {
	redundantPath := p115.CleanPath(runtime.cfg.RedundantPath)
	if source.ID <= 0 || redundantPath == "" || redundantPath == "/" || redundantPath == p115.CleanPath(source.Path) {
		return nil
	}
	targetID, err := runtime.ensureConfiguredWebDirPath(ctx, f.client, redundantPath)
	if err != nil {
		f.log("[organize][115] redundant dir failed source=%s target=%s err=%v", source.Path, redundantPath, err)
		return []OrganizeRunItem{{
			Name:       strings.Trim(source.Path, "/"),
			Kind:       "redundant",
			Status:     "failed",
			TargetPath: redundantPath,
			Message:    "冗余目录准备失败：" + err.Error(),
		}}
	}
	protectedNames := organizeProtectedSourceChildNames(source.Path, runtime.cfg)
	items, err := f.organizeResidualSourceItems(ctx, source, targetID, protectedNames)
	if err != nil {
		f.log("[organize][115] redundant scan failed source=%s err=%v", source.Path, err)
		status := "failed"
		message := "待整理目录残留扫描失败：" + err.Error()
		if organizeRedundantScanDeferred(err) {
			status = "deferred"
			message = "冗余扫描超时，主整理结果已保留；下次整理时重试"
		}
		return []OrganizeRunItem{{
			Name:       strings.Trim(source.Path, "/"),
			Kind:       "redundant",
			Status:     status,
			TargetPath: redundantPath,
			Message:    message,
		}}
	}
	candidates := organizeRedundantMoveCandidates(items, source, targetID, protectedNames, runtime)
	if len(candidates) == 0 {
		return nil
	}

	result := make([]OrganizeRunItem, 0, len(candidates))
	for _, item := range candidates {
		runItem := OrganizeRunItem{
			Name:   item.Name,
			Kind:   "redundant",
			Status: "redundant",
		}
		targetDir := organizeRedundantTargetDir(redundantPath, source.Path, item.Path)
		targetPath, err := f.moveOrganizeToConfiguredDir(ctx, item, targetDir, "冗余", runtime)
		if err != nil {
			runItem.Status = "failed"
			runItem.TargetPath = targetDir
			runItem.Message = "整理后残留移入冗余目录失败：" + err.Error()
			f.log("[organize][115] redundant move failed id=%d name=%s err=%v", item.ID, item.Name, err)
		} else {
			runItem.TargetPath = targetPath
			runItem.Message = "整理后残留，已移入冗余目录"
		}
		f.saveOrganizeRunLog(logWriter, item, organizePlan{}, runItem)
		result = append(result, runItem)
	}
	f.forgetOrganizeSourceEntry(source.Path, source.ID)
	return result
}

func organizeRedundantScanDeferred(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func (f *Flowpan) organizeResidualSourceItems(ctx context.Context, source p115.Entry, redundantID int64, protectedNames map[string]struct{}) ([]p115.Entry, error) {
	items := make([]p115.Entry, 0)
	stack := []p115.Entry{source}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		children, err := f.client.WebListAll(ctx, current.ID)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if child.ID <= 0 || child.ID == redundantID || strings.TrimSpace(child.Name) == "" {
				continue
			}
			if current.ID == source.ID {
				if _, protected := protectedNames[child.Name]; protected {
					continue
				}
			}
			if child.ParentID == 0 {
				child.ParentID = current.ID
			}
			if child.Path == "" {
				child.Path = joinOrganizePath(current.Path, child.Name)
			}
			items = append(items, child)
			if child.IsDir {
				stack = append(stack, child)
			}
		}
	}
	return items, nil
}

func organizeRedundantMoveCandidates(children []p115.Entry, source p115.Entry, redundantID int64, protectedNames map[string]struct{}, runtime organizeRuntime) []p115.Entry {
	childrenByParent := map[int64][]p115.Entry{}
	for _, item := range children {
		if item.ID <= 0 || item.ID == source.ID || item.ID == redundantID || strings.TrimSpace(item.Name) == "" {
			continue
		}
		if item.ParentID == 0 {
			item.ParentID = source.ID
		}
		if item.Path == "" && item.ParentID == source.ID {
			item.Path = joinOrganizePath(source.Path, item.Name)
		}
		childrenByParent[item.ParentID] = append(childrenByParent[item.ParentID], item)
	}

	managedMemo := map[int64]bool{}
	managedKnown := map[int64]bool{}
	visiting := map[int64]bool{}
	var hasManagedDescendant func(int64) bool
	hasManagedDescendant = func(parentID int64) bool {
		if managedKnown[parentID] {
			return managedMemo[parentID]
		}
		if visiting[parentID] {
			return true
		}
		visiting[parentID] = true
		managed := false
		for _, item := range childrenByParent[parentID] {
			if item.IsDir {
				if hasManagedDescendant(item.ID) {
					managed = true
					break
				}
				continue
			}
			if (runtime.isMediaFile(item.Name) && !runtime.isKnownAdMediaFile(item.Name)) || runtime.isSidecarFile(item.Name) {
				managed = true
				break
			}
		}
		delete(visiting, parentID)
		managedKnown[parentID] = true
		managedMemo[parentID] = managed
		return managed
	}

	result := make([]p115.Entry, 0)
	var collect func(int64, bool)
	collect = func(parentID int64, sourceRoot bool) {
		for _, item := range childrenByParent[parentID] {
			if sourceRoot {
				if _, protected := protectedNames[item.Name]; protected {
					continue
				}
			}
			if item.IsDir {
				if hasManagedDescendant(item.ID) {
					collect(item.ID, false)
				} else {
					result = append(result, item)
				}
				continue
			}
			if runtime.isKnownAdMediaFile(item.Name) || (!runtime.isMediaFile(item.Name) && !runtime.isSidecarFile(item.Name)) {
				result = append(result, item)
			}
		}
	}
	collect(source.ID, true)
	return result
}

func organizeRedundantTargetDir(redundantPath string, sourcePath string, itemPath string) string {
	redundantPath = p115.CleanPath(redundantPath)
	sourcePath = p115.CleanPath(sourcePath)
	itemPath = p115.CleanPath(itemPath)
	if redundantPath == "" || sourcePath == "" || itemPath == "" {
		return redundantPath
	}
	parentPath := p115.CleanPath(path.Dir(itemPath))
	if parentPath == sourcePath {
		return redundantPath
	}
	prefix := strings.TrimRight(sourcePath, "/") + "/"
	if !strings.HasPrefix(parentPath, prefix) {
		return redundantPath
	}
	relativeParent := strings.Trim(strings.TrimPrefix(parentPath, prefix), "/")
	if relativeParent == "" {
		return redundantPath
	}
	return joinOrganizePath(redundantPath, relativeParent)
}

func organizeProtectedSourceChildNames(sourcePath string, cfg OrganizeConfigPayload) map[string]struct{} {
	sourcePath = p115.CleanPath(sourcePath)
	if sourcePath == "" || sourcePath == "/" {
		return nil
	}
	sourcePrefix := strings.TrimRight(sourcePath, "/") + "/"
	protected := map[string]struct{}{}
	for _, rawPath := range []string{cfg.MoviePath, cfg.TVPath, cfg.ExistingPath, cfg.FailedPath, cfg.RedundantPath} {
		cleanPath := p115.CleanPath(rawPath)
		if cleanPath == "" || cleanPath == "/" || cleanPath == sourcePath || !strings.HasPrefix(cleanPath, sourcePrefix) {
			continue
		}
		name := strings.Split(strings.Trim(strings.TrimPrefix(cleanPath, sourcePrefix), "/"), "/")[0]
		if name != "" {
			protected[name] = struct{}{}
		}
	}
	if len(protected) == 0 {
		return nil
	}
	return protected
}

type organizeSidecarMoveSummary struct {
	Updated int
	Failed  int
}

func appendOrganizeSidecarMessage(message string, summary organizeSidecarMoveSummary) string {
	if summary.Updated > 0 {
		message += "；字幕已跟随 " + strconv.Itoa(summary.Updated) + " 个"
	}
	if summary.Failed > 0 {
		message += "；字幕处理失败 " + strconv.Itoa(summary.Failed) + " 个"
	}
	return message
}

func (f *Flowpan) moveOrganizeSidecars(ctx context.Context, sourceParentID int64, item p115.Entry, originalName string, plan organizePlan, runtime organizeRuntime, sidecarIndex map[int64][]p115.Entry) organizeSidecarMoveSummary {
	var summary organizeSidecarMoveSummary
	if sourceParentID <= 0 {
		return summary
	}
	siblings := sidecarIndex[sourceParentID]
	if len(siblings) == 0 {
		return summary
	}
	for _, sibling := range siblings {
		if sibling.ID == item.ID || sibling.IsDir || !runtime.isSidecarFile(sibling.Name) {
			continue
		}
		newName, ok := organizeSidecarTargetName(originalName, plan.TargetName, sibling.Name)
		if !ok {
			continue
		}
		updated := false
		if newName != sibling.Name {
			if _, err := f.client.WebRename(ctx, sibling.ID, newName); err != nil {
				f.log("[organize][115] sidecar rename failed id=%d name=%s new=%s err=%v", sibling.ID, sibling.Name, newName, err)
				summary.Failed++
				continue
			}
			runtime.forgetEntry(sourceParentID, sibling.Name)
			sibling.Name = newName
			updated = true
		}
		if sourceParentID != plan.TargetParentID {
			if _, err := f.client.WebMove(ctx, []int64{sibling.ID}, plan.TargetParentID); err != nil {
				f.log("[organize][115] sidecar move failed id=%d name=%s target=%s err=%v", sibling.ID, sibling.Name, plan.TargetParentPath, err)
				summary.Failed++
				continue
			}
			runtime.forgetEntry(sourceParentID, sibling.Name)
			updated = true
		}
		sibling.ParentID = plan.TargetParentID
		runtime.rememberEntry(plan.TargetParentID, sibling)
		f.log("[organize][115] sidecar moved id=%d name=%s target=%s", sibling.ID, sibling.Name, joinOrganizePath(plan.TargetParentPath, newName))
		if updated {
			summary.Updated++
		}
	}
	return summary
}

func organizeSidecarTargetName(oldVideoName, newVideoName, sidecarName string) (string, bool) {
	oldBase := strings.TrimSuffix(oldVideoName, pathExt(oldVideoName))
	newBase := strings.TrimSuffix(newVideoName, pathExt(newVideoName))
	sidecarSuffix, ok := organizeSidecarSuffix(oldBase, sidecarName)
	if !ok {
		return "", false
	}
	return newBase + sidecarSuffix + pathExt(sidecarName), true
}

func organizeSidecarSuffix(videoBase string, sidecarName string) (string, bool) {
	sidecarBase := strings.TrimSuffix(sidecarName, pathExt(sidecarName))
	lowerSidecarBase := strings.ToLower(sidecarBase)
	lowerVideoBase := strings.ToLower(videoBase)
	if lowerSidecarBase == lowerVideoBase {
		return "", true
	}
	for _, sep := range []string{".", "-", "_", " "} {
		prefix := videoBase + sep
		if strings.HasPrefix(lowerSidecarBase, strings.ToLower(prefix)) {
			return sidecarBase[len(videoBase):], true
		}
	}
	return "", false
}

func (f *Flowpan) saveOrganizeRunLog(logWriter *organizeLogWriter, item p115.Entry, plan organizePlan, runItem OrganizeRunItem) {
	f.saveOrganizeRunLogWithProvider("115", logWriter, item, plan, runItem)
}

func (f *Flowpan) saveOrganizeRunLogWithProvider(provider string, logWriter *organizeLogWriter, item p115.Entry, plan organizePlan, runItem OrganizeRunItem, providerIDs ...string) {
	providerFileID := strconv.FormatInt(item.ID, 10)
	providerParentID := strconv.FormatInt(item.ParentID, 10)
	if len(providerIDs) > 0 && strings.TrimSpace(providerIDs[0]) != "" {
		providerFileID = strings.TrimSpace(providerIDs[0])
	}
	if len(providerIDs) > 1 && strings.TrimSpace(providerIDs[1]) != "" {
		providerParentID = strings.TrimSpace(providerIDs[1])
	}
	entry := OrganizeLogEntry{
		Provider:         provider,
		FileID:           item.ID,
		ProviderFileID:   providerFileID,
		Name:             item.Name,
		ParentID:         item.ParentID,
		ProviderParentID: providerParentID,
		Path:             item.Path,
		SHA1:             item.SHA1,
		Size:             item.Size,
		Status:           runItem.Status,
		Type:             runItem.Kind,
		Category:         runItem.Category,
		TargetPath:       runItem.TargetPath,
		Message:          runItem.Message,
	}
	if plan.Info.Type != "" {
		entry.Type = plan.Info.Type
		entry.Category = plan.Info.Category
		entry.TargetPath = plan.TargetPath
		entry.NewName = plan.TargetName
		entry.NewDirName = plan.Info.DirName
		entry.NewSeasonName = plan.Info.SeasonDirName
		entry.SeasonNum = plan.Info.Video.SeasonNum
		entry.EpisodeNum = plan.Info.Video.EpisodeNum
		entry.TMDBID = plan.Info.TMDBID
		entry.VideoInfo = plan.Info.Video.jsonString()
		entry.TMDBInfo = plan.Info.jsonString()
	}
	var err error
	if logWriter != nil {
		err = logWriter.Save(entry)
	} else {
		err = saveOrganizeLog(f.paths, entry)
	}
	if err != nil {
		f.log("[organize][%s] log failed id=%d err=%v", normalizeOrganizeLogProvider(provider), item.ID, err)
	}
}

func mergeOrganizeConfig(base OrganizeConfigPayload, input OrganizeConfigPayload) OrganizeConfigPayload {
	oldSourcePath := base.SourcePath
	oldExistingPath := base.ExistingPath
	oldFailedPath := base.FailedPath
	oldRedundantPath := base.RedundantPath
	if strings.TrimSpace(input.SourcePath) != "" {
		base.SourcePath = p115.CleanPath(input.SourcePath)
	}
	if strings.TrimSpace(input.MoviePath) != "" {
		base.MoviePath = p115.CleanPath(input.MoviePath)
	}
	if strings.TrimSpace(input.TVPath) != "" {
		base.TVPath = p115.CleanPath(input.TVPath)
	}
	mergeString := func(target *string, value string) {
		if strings.TrimSpace(value) != "" {
			*target = value
		}
	}
	mergePath := func(target *string, value string) {
		if strings.TrimSpace(value) != "" {
			*target = p115.CleanPath(value)
		}
	}
	mergePath(&base.ExistingPath, input.ExistingPath)
	mergePath(&base.FailedPath, input.FailedPath)
	mergePath(&base.RedundantPath, input.RedundantPath)
	mergeCID := func(target *string, value string, inputPath string, oldPath string, newPath string) {
		oldID := strings.TrimSpace(*target)
		value = strings.TrimSpace(value)
		if strings.TrimSpace(value) != "" {
			if oldPath != newPath && oldID != "" && value == oldID {
				*target = ""
				return
			}
			*target = value
			return
		}
		if strings.TrimSpace(inputPath) != "" {
			*target = ""
			return
		}
		if oldPath != newPath {
			*target = ""
		}
	}
	mergeCID(&base.SourceCID, input.SourceCID, input.SourcePath, oldSourcePath, base.SourcePath)
	mergeCID(&base.ExistingCID, input.ExistingCID, input.ExistingPath, oldExistingPath, base.ExistingPath)
	mergeCID(&base.FailedCID, input.FailedCID, input.FailedPath, oldFailedPath, base.FailedPath)
	mergeCID(&base.RedundantCID, input.RedundantCID, input.RedundantPath, oldRedundantPath, base.RedundantPath)
	mergeString(&base.MediaExts, input.MediaExts)
	mergeString(&base.SidecarExts, input.SidecarExts)
	if input.MinVideoSizeMB != nil {
		value := normalizeOrganizeMinVideoSizeMB(*input.MinVideoSizeMB)
		base.MinVideoSizeMB = &value
	}
	mergeString(&base.MovieDirRule, input.MovieDirRule)
	mergeString(&base.MovieFileRule, input.MovieFileRule)
	mergeString(&base.TVDirRule, input.TVDirRule)
	mergeString(&base.TVSeasonDirRule, input.TVSeasonDirRule)
	mergeString(&base.TVFileRule, input.TVFileRule)
	mergeString(&base.CategoryRules, input.CategoryRules)
	mergeString(&base.TidyRules, input.TidyRules)
	mergeString(&base.TidyNoRecordAction, input.TidyNoRecordAction)
	mergeString(&base.CustomWords, input.CustomWords)
	mergeString(&base.CustomRegex, input.CustomRegex)
	mergeString(&base.TMDBDomain, input.TMDBDomain)
	mergeString(&base.TMDBImageDomain, input.TMDBImageDomain)
	mergeString(&base.TMDBAPIKey, input.TMDBAPIKey)
	mergeString(&base.TMDBLanguage, input.TMDBLanguage)
	if strings.TrimSpace(input.GPTStatus) != "" {
		base.GPTStatus = normalizeAIStatus(input.GPTStatus)
	}
	mergeString(&base.OpenAIBaseURL, input.OpenAIBaseURL)
	mergeString(&base.OpenAIModel, input.OpenAIModel)
	mergeString(&base.OpenAIAPIKey, input.OpenAIAPIKey)
	if strings.TrimSpace(input.OpenAIWireAPI) != "" {
		base.OpenAIWireAPI = normalizeOpenAIWireAPI(input.OpenAIWireAPI)
	}
	if strings.TrimSpace(input.OpenAIReasoningEffort) != "" {
		base.OpenAIReasoningEffort = normalizeOpenAIReasoningEffort(input.OpenAIReasoningEffort)
	}
	base.OpenAIDisableResponseStorage = input.OpenAIDisableResponseStorage || base.OpenAIDisableResponseStorage
	return base
}

func validateOrganizeConfig(cfg OrganizeConfigPayload) error {
	if err := validateOrganizeCategoryRulesStructure(cfg.CategoryRules); err != nil {
		return err
	}
	if cfg.SourcePath == "" || cfg.SourcePath == "/" {
		return errors.New("待整理目录不能为空")
	}
	if cfg.MoviePath == "" || cfg.MoviePath == "/" {
		return errors.New("电影目录不能为空")
	}
	if cfg.TVPath == "" || cfg.TVPath == "/" {
		return errors.New("剧集目录不能为空")
	}
	if cfg.SourcePath == cfg.MoviePath || cfg.SourcePath == cfg.TVPath {
		return errors.New("待整理目录不能和目标目录相同")
	}
	if err := validateOrganizeFailedPathConflicts(cfg.FailedPath, cfg.SourcePath, cfg.MoviePath, cfg.TVPath); err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(cfg.TidyNoRecordAction)) {
	case "", "replace", "skip":
	default:
		return errors.New("无历史记录处理只能选择替换或跳过")
	}
	return nil
}

func validateOrganizeFailedPathConflicts(failedPath string, protectedPaths ...string) error {
	failedPath = strings.TrimSpace(failedPath)
	if failedPath == "" || failedPath == "/" {
		return errors.New("整理失败目录不能为空")
	}
	for _, protectedPath := range protectedPaths {
		protectedPath = strings.TrimSpace(protectedPath)
		if protectedPath == "" || protectedPath == "/" {
			continue
		}
		if organizeCloudPathsOverlap(failedPath, protectedPath) {
			return errors.New("整理失败目录不能与待整理、电影或剧集目录相同或互相包含")
		}
	}
	return nil
}

func organizeCloudPathsOverlap(first string, second string) bool {
	return organizeCloudPathWithin(first, second) || organizeCloudPathWithin(second, first)
}

func organizeCloudPathWithin(candidate string, root string) bool {
	candidate = strings.TrimSuffix(strings.TrimSpace(candidate), "/")
	root = strings.TrimSuffix(strings.TrimSpace(root), "/")
	if candidate == "" || root == "" {
		return false
	}
	return candidate == root || strings.HasPrefix(candidate, root+"/")
}

func normalizeOrganizeTidyNoRecordAction(action string) string {
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "skip" {
		return "skip"
	}
	return "replace"
}

func float64Ptr(value float64) *float64 {
	return &value
}

func normalizeOrganizeMinVideoSizeMB(value float64) float64 {
	if value < 0 {
		return 0
	}
	return value
}

func organizeMinVideoSizeMBValue(value *float64) float64 {
	if value == nil {
		return 0
	}
	return normalizeOrganizeMinVideoSizeMB(*value)
}

func organizeMinVideoSizeBytes(value *float64) int64 {
	mb := organizeMinVideoSizeMBValue(value)
	if mb <= 0 {
		return 0
	}
	return int64(mb * 1024 * 1024)
}

func coexistOrganizeName(name string, id int64) string {
	ext := pathExt(name)
	base := strings.TrimSuffix(name, ext)
	return base + "." + strconvFormatInt(id) + ext
}

func replaceOrganizeStagedName(name string, oldID int64, newID int64) string {
	ext := pathExt(name)
	base := strings.TrimSuffix(name, ext)
	return base + ".flowpan-replace-" + strconvFormatInt(oldID) + "-" + strconvFormatInt(newID) + ext
}

func pathExt(name string) string {
	if index := strings.LastIndex(name, "."); index >= 0 {
		return name[index:]
	}
	return ""
}

func strconvFormatInt(value int64) string {
	if value == 0 {
		return "copy"
	}
	return strings.TrimSpace(strconv.FormatInt(value, 10))
}
