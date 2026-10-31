package service

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"flowpan/app/p115"
)

const (
	organizeRecognitionPendingStatus   = "recognition_pending"
	organizeRecognitionRetriedStatus   = "recognition_retried"
	organizeRecognitionResolvedStatus  = "recognition_resolved"
	organizeRecognitionDiscardedStatus = "recognition_discarded"
)

func isOrganizeRecognitionFailure(message string) bool {
	message = strings.TrimSpace(message)
	return strings.Contains(message, "TMDB") ||
		strings.HasPrefix(message, "AI ") ||
		strings.Contains(message, "AI 连续") ||
		strings.Contains(message, "未识别出集数") ||
		strings.Contains(message, "仍无法确认")
}

func newOrganizeRecognitionPendingItem(name string, message string) OrganizeRunItem {
	return OrganizeRunItem{
		Name:    strings.TrimSpace(name),
		Status:  organizeRecognitionPendingStatus,
		Message: strings.TrimSpace(message),
	}
}

func organizeRecognitionLogActionable(entry OrganizeLogEntry) bool {
	status := strings.TrimSpace(entry.Status)
	if status != organizeRecognitionPendingStatus && !(status == "failed" && isOrganizeRecognitionFailure(entry.Message)) {
		return false
	}
	return entry.FileID > 0 || strings.TrimSpace(entry.ProviderFileID) != ""
}

func normalizeOrganizeRecognitionName(originalName string, input string) (string, error) {
	name := strings.TrimSpace(input)
	if name == "" {
		return "", errors.New("识别名称不能为空")
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return "", errors.New("识别名称不能包含路径分隔符")
	}
	originalExt := path.Ext(strings.TrimSpace(originalName))
	if originalExt == "" {
		return "", errors.New("原文件缺少扩展名")
	}
	if strings.EqualFold(path.Ext(name), originalExt) {
		return name, nil
	}
	inputExt := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if organizeRetryMediaExtension(inputExt) {
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	return strings.TrimSpace(name) + originalExt, nil
}

func organizeRetryMediaExtension(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "mp4", "mkv", "avi", "mov", "wmv", "flv", "ts", "m2ts", "webm", "rm", "rmvb", "strm":
		return true
	default:
		return false
	}
}

func (f *Flowpan) filterPending115OrganizeItems(items []p115.Entry) []p115.Entry {
	pending, err := pendingOrganizeProviderFileIDs(f.paths, "115")
	if err != nil {
		f.log("[organize][115] pending lookup failed err=%v", err)
		return items
	}
	if len(pending) == 0 {
		return items
	}
	result := make([]p115.Entry, 0, len(items))
	for _, item := range items {
		if _, ok := pending[strconv.FormatInt(item.ID, 10)]; ok {
			f.log("[organize][115] skip pending recognition id=%d name=%s", item.ID, item.Name)
			continue
		}
		result = append(result, item)
	}
	return result
}

func (f *Flowpan) RetryOrganizeLog(ctx context.Context, id int64, recognitionName string) (OrganizeRunItem, error) {
	entry, ok, err := getOrganizeLogByID(f.paths, id)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	if !ok {
		return OrganizeRunItem{}, errors.New("失败记录不存在")
	}
	entry.RecognitionActionable = organizeRecognitionLogActionable(entry)
	if !entry.RecognitionActionable {
		return OrganizeRunItem{}, errors.New("该记录不是可重新识别的失败记录")
	}
	name, err := normalizeOrganizeRecognitionName(entry.Name, recognitionName)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	provider := normalizeOrganizeLogProvider(entry.Provider)
	if err := beginOrganizeTask(provider); err != nil {
		return OrganizeRunItem{}, err
	}
	defer endOrganizeTask(provider)

	runItem, err := f.retry115OrganizeLog(ctx, entry, name)
	if err != nil {
		return runItem, err
	}
	if runItem.Status == "failed" {
		return runItem, errors.New(firstNonEmpty(runItem.Message, "重新识别执行失败"))
	}
	status := organizeRecognitionResolvedStatus
	message := "已按“" + name + "”重新识别；" + firstNonEmpty(runItem.Message, "处理完成")
	if runItem.Status == organizeRecognitionPendingStatus {
		status = organizeRecognitionRetriedStatus
		message = "已按“" + name + "”重新识别，仍未匹配；已生成新的待处理记录"
	}
	if err := updateOrganizeLogResolution(f.paths, entry.ID, status, runItem.TargetPath, message); err != nil {
		return runItem, fmt.Errorf("重新识别已执行，但更新失败记录状态失败: %w", err)
	}
	return runItem, nil
}

func (f *Flowpan) DiscardOrganizeLog(ctx context.Context, id int64) (OrganizeRunItem, error) {
	entry, ok, err := getOrganizeLogByID(f.paths, id)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	if !ok {
		return OrganizeRunItem{}, errors.New("失败记录不存在")
	}
	entry.RecognitionActionable = organizeRecognitionLogActionable(entry)
	if !entry.RecognitionActionable {
		return OrganizeRunItem{}, errors.New("该记录不是可丢弃的识别失败记录")
	}
	provider := normalizeOrganizeLogProvider(entry.Provider)
	if err := beginOrganizeTask(provider); err != nil {
		return OrganizeRunItem{}, err
	}
	defer endOrganizeTask(provider)

	runItem, err := f.discard115OrganizeLog(ctx, entry)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	message := "已手动丢弃至识别失败目录"
	if err := updateOrganizeLogResolution(f.paths, entry.ID, organizeRecognitionDiscardedStatus, runItem.TargetPath, message); err != nil {
		return runItem, fmt.Errorf("文件已丢弃，但更新失败记录状态失败: %w", err)
	}
	return runItem, nil
}

func (f *Flowpan) retry115OrganizeLog(ctx context.Context, entry OrganizeLogEntry, recognitionName string) (OrganizeRunItem, error) {
	runtime, item, err := f.prepare115OrganizeLogAction(ctx, entry)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	siblings, _ := f.client.WebListAll(ctx, item.ParentID)
	sidecars := buildOrganizeSidecarIndex(siblings, runtime)
	logWriter, err := newOrganizeLogWriter(f.paths)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	defer func() { _ = logWriter.Close() }()
	runItem := f.moveOrganizeItemWithOptions(ctx, item, runtime, logWriter, sidecars, organizeMoveOptions{
		DeferFailedMove: true,
		RecognitionName: recognitionName,
	})
	if err := logWriter.Err(); err != nil {
		return runItem, fmt.Errorf("保存重新识别日志失败: %w", err)
	}
	return runItem, nil
}

func (f *Flowpan) discard115OrganizeLog(ctx context.Context, entry OrganizeLogEntry) (OrganizeRunItem, error) {
	runtime, item, err := f.prepare115OrganizeLogAction(ctx, entry)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	targetPath, err := f.moveOrganizeToConfiguredDir(ctx, item, runtime.cfg.FailedPath, "识别失败", runtime)
	if err != nil {
		return OrganizeRunItem{}, err
	}
	return OrganizeRunItem{Name: item.Name, Status: organizeRecognitionDiscardedStatus, TargetPath: targetPath, Message: "已移入识别失败目录"}, nil
}

func (f *Flowpan) prepare115OrganizeLogAction(ctx context.Context, entry OrganizeLogEntry) (organizeRuntime, p115.Entry, error) {
	cfg := f.OrganizeConfig()
	if err := validateOrganizeConfig(cfg); err != nil {
		return organizeRuntime{}, p115.Entry{}, err
	}
	runtime, err := newOrganizeRuntime(cfg)
	if err != nil {
		return organizeRuntime{}, p115.Entry{}, err
	}
	runtime.paths = f.paths
	runtime.logf = f.log
	fileID := entry.FileID
	if fileID <= 0 {
		fileID, _ = strconv.ParseInt(strings.TrimSpace(entry.ProviderFileID), 10, 64)
	}
	if fileID <= 0 {
		return organizeRuntime{}, p115.Entry{}, errors.New("失败记录缺少 115 文件 ID")
	}
	item, err := f.client.WebInfoByID(ctx, fileID)
	if err != nil {
		return organizeRuntime{}, p115.Entry{}, fmt.Errorf("读取 115 文件失败: %w", err)
	}
	item.ID = fileID
	if strings.TrimSpace(item.Name) == "" {
		return organizeRuntime{}, p115.Entry{}, errors.New("115 文件当前名称为空，无法安全操作")
	}
	if item.IsDir {
		return organizeRuntime{}, p115.Entry{}, errors.New("115 失败记录对应项目已不是文件")
	}
	if item.ParentID <= 0 {
		return organizeRuntime{}, p115.Entry{}, errors.New("115 文件缺少当前父目录，无法安全操作")
	}
	parentPath, err := f.resolve115OrganizeSourceParentPath(ctx, cfg.SourcePath, cfg.SourceCID, item.ParentID)
	if err != nil {
		return organizeRuntime{}, p115.Entry{}, err
	}
	if item.Size <= 0 {
		item.Size = entry.Size
	}
	if item.SHA1 == "" {
		item.SHA1 = entry.SHA1
	}
	item.Path = joinOrganizePath(parentPath, item.Name)
	item.IsDir = false
	return runtime, item, nil
}

func (f *Flowpan) resolve115OrganizeSourceParentPath(ctx context.Context, sourcePath string, sourceCID string, parentID int64) (string, error) {
	sourcePath = p115.CleanPath(sourcePath)
	if sourceID := organizeConfigCID(sourceCID); sourceID > 0 {
		if parentPath, err := resolve115OrganizeParentPath(ctx, sourcePath, sourceID, parentID, f.client.WebInfoByID); err == nil {
			return parentPath, nil
		}
	}
	sourceID, err := f.client.WebDirID(ctx, sourcePath)
	if err != nil {
		return "", fmt.Errorf("校验 115 待整理目录失败: %w", err)
	}
	return resolve115OrganizeParentPath(ctx, sourcePath, sourceID, parentID, f.client.WebInfoByID)
}

func resolve115OrganizeParentPath(ctx context.Context, sourcePath string, sourceID int64, parentID int64, infoByID func(context.Context, int64) (p115.Entry, error)) (string, error) {
	if sourceID <= 0 || parentID <= 0 || infoByID == nil {
		return "", errors.New("无法校验 115 文件当前父目录")
	}
	currentID := parentID
	visited := map[int64]struct{}{}
	segments := make([]string, 0, 4)
	for currentID != sourceID {
		if currentID <= 0 || len(segments) >= 256 {
			return "", errors.New("115 文件已不在待整理目录中")
		}
		if _, ok := visited[currentID]; ok {
			return "", errors.New("115 文件当前父目录链异常")
		}
		visited[currentID] = struct{}{}
		current, err := infoByID(ctx, currentID)
		if err != nil {
			return "", fmt.Errorf("校验 115 文件当前父目录失败: %w", err)
		}
		if current.ID > 0 && current.ID != currentID {
			return "", errors.New("115 文件当前父目录 ID 不一致")
		}
		name := strings.TrimSpace(current.Name)
		if name == "" {
			return "", errors.New("115 文件当前父目录名称为空")
		}
		segments = append(segments, name)
		currentID = current.ParentID
	}
	parentPath := p115.CleanPath(sourcePath)
	for index := len(segments) - 1; index >= 0; index-- {
		parentPath = joinOrganizePath(parentPath, segments[index])
	}
	return parentPath, nil
}

const organizeRecognitionExhaustedPrefix = "识别已达 4 次尝试上限，停止自动重试："

// A single file must also exhaust the budget; it cannot rely on later episodes.
func retryOrganizeRecognition(ctx context.Context, recognize func() (organizeRecognizedMedia, error)) (organizeRecognizedMedia, error) {
	var lastErr error
	for attempt := 1; attempt <= organizeRecognitionMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return organizeRecognizedMedia{}, err
		}
		media, err := recognize()
		if err == nil {
			return media, nil
		}
		if ctx.Err() != nil {
			return organizeRecognizedMedia{}, ctx.Err()
		}
		if isOrganizeTMDBRequestError(err) || !isOrganizeRecognitionFailure(err.Error()) {
			return organizeRecognizedMedia{}, err
		}
		lastErr = err
		if isOrganizeAIForceStopError(err) || strings.Contains(err.Error(), "已跳过重复请求") {
			break
		}
	}
	return organizeRecognizedMedia{}, fmt.Errorf("%s%w", organizeRecognitionExhaustedPrefix, lastErr)
}

// Keep exhausted recognition results across planning passes in the same run.
func (rt organizeRuntime) recognizeWithRetry(ctx context.Context, item p115.Entry) (organizeRecognizedMedia, error) {
	key := strconv.FormatInt(item.ID, 10) + "\x00" + item.Path + "\x00" + item.Name
	if err := rt.recognitionFailures[key]; err != nil {
		return organizeRecognizedMedia{}, err
	}
	media, err := retryOrganizeRecognition(ctx, func() (organizeRecognizedMedia, error) {
		return rt.recognize(ctx, item)
	})
	if err != nil && strings.HasPrefix(err.Error(), organizeRecognitionExhaustedPrefix) && rt.recognitionFailures != nil {
		rt.recognitionFailures[key] = err
	}
	return media, err
}
