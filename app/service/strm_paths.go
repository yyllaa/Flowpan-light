package service

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func (f *Flowpan) redirectURL(ctx context.Context, cfg core.Config, pickcode string, userAgent string) (string, error) {
	pickcode = strings.TrimSpace(pickcode)
	if pickcode == "" {
		return "", errors.New("pickcode 不能为空")
	}
	pickcode = strings.ToLower(pickcode)
	if !validRedirectPickcode(pickcode) {
		return "", errors.New("Bad pickcode: " + pickcode)
	}
	if openAPIEnabled(cfg) {
		return f.openDownloadURLWithRetry(ctx, pickcode, userAgent)
	}
	return f.client.CookieDownloadURL(ctx, pickcode, userAgent)
}

func (f *Flowpan) RedirectURLFast(ctx context.Context, pickcode string, userAgent string) (string, error) {
	return f.redirectURLFast(ctx, f.Config(), pickcode, userAgent)
}

func (f *Flowpan) redirectURLFast(ctx context.Context, cfg core.Config, pickcode string, userAgent string) (string, error) {
	pickcode = strings.TrimSpace(pickcode)
	if pickcode == "" {
		return "", errors.New("pickcode is empty")
	}
	pickcode = strings.ToLower(pickcode)
	if !validRedirectPickcode(pickcode) {
		return "", errors.New("Bad pickcode: " + pickcode)
	}
	client := f.client.WithPlaybackFastPath()
	if openAPIEnabled(cfg) {
		return retryOpenAction(
			func(forceRefresh bool) (string, error) {
				return f.ensureOpenToken(ctx, forceRefresh)
			},
			f.clearOpenAccessToken,
			isOpenAccessTokenError,
			func(token string) (string, error) {
				return client.OpenDownloadURL(ctx, token, pickcode, userAgent)
			},
		)
	}
	return client.CookieDownloadURL(ctx, pickcode, userAgent)
}

func (f *Flowpan) strmOutputPath(cfg core.Config, entry p115.Entry) (string, error) {
	filePath, err := f.localOutputPath(cfg, entry)
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(filePath)
	stem := strings.TrimSuffix(filepath.Base(filePath), ext)
	if strings.EqualFold(ext, ".iso") {
		stem += ".iso"
	}
	canonicalPath := filepath.Join(filepath.Dir(filePath), stem+".strm")
	if strings.EqualFold(ext, ".iso") {
		return canonicalPath, nil
	}
	variantPath := filePath + ".strm"
	if pickcode, ownerExt, ok := strmFileIdentity(canonicalPath); ok {
		if strings.EqualFold(pickcode, entry.Pickcode) {
			return canonicalPath, nil
		}
		if ownerExt == "" && f != nil {
			if indexed, found, err := core.FindCloudIndexEntryByPickcode(f.paths, pickcode); err == nil && found {
				ownerExt = strings.ToLower(path.Ext(indexed.Name))
			}
		}
		// The same cloud filename can receive a new pickcode; update its standard path.
		if ownerExt != "" && strings.EqualFold(ownerExt, ext) {
			return canonicalPath, nil
		}
		return variantPath, nil
	}
	if _, err := os.Stat(canonicalPath); err == nil {
		return canonicalPath, nil
	}
	if _, err := os.Stat(variantPath); err == nil {
		// Keep an already-disambiguated path stable after its standard-name sibling is removed.
		return variantPath, nil
	}
	return canonicalPath, nil
}

func strmFilePickcode(filename string) (string, bool) {
	pickcode, _, ok := strmFileIdentity(filename)
	return pickcode, ok
}

func strmFileIdentity(filename string) (string, string, bool) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return "", "", false
	}
	parsed, err := url.Parse(strings.TrimSpace(string(content)))
	if err != nil {
		return "", "", false
	}
	if pickcode := strings.TrimSpace(parsed.Query().Get("pickcode")); pickcode != "" {
		return strings.ToLower(pickcode), "", true
	}
	if !strings.Contains(parsed.Path, "/d/") {
		return "", "", false
	}
	base := path.Base(parsed.Path)
	pickcode := strings.SplitN(base, ".", 2)[0]
	if pickcode == "" {
		return "", "", false
	}
	return strings.ToLower(pickcode), strings.ToLower(path.Ext(base)), true
}

func (f *Flowpan) localOutputPath(cfg core.Config, entry p115.Entry) (string, error) {
	rel, ok := panRelativePath(cfg.StrmPanPath, entry.Path, entry.Name)
	if !ok {
		return "", errors.New("路径计算失败：115网盘目录不是文件路径前缀")
	}
	localRel := safeLocalRel(rel)
	return filepath.Join(cfg.StrmLocalPath, localRel), nil
}

func (f *Flowpan) managedOutputPlan(cfg core.Config, entry p115.Entry, mediaExts map[string]bool) (managedOutputPlan, error) {
	extWithDot := strings.ToLower(path.Ext(entry.Name))
	switch {
	case cfg.StrmDownloadSubtitles && subtitleExts[extWithDot]:
		filePath, err := f.localOutputPath(cfg, entry)
		return managedOutputPlan{Mode: "download", Path: filePath}, err
	case cfg.StrmDownloadMetadata && metadataExts[extWithDot]:
		filePath, err := f.localOutputPath(cfg, entry)
		return managedOutputPlan{Mode: "download", Path: filePath}, err
	case cfg.StrmDownloadImages && imageExts[extWithDot]:
		filePath, err := f.localOutputPath(cfg, entry)
		return managedOutputPlan{Mode: "download", Path: filePath}, err
	case mediaExts[strings.TrimPrefix(extWithDot, ".")]:
		filePath, err := f.strmOutputPath(cfg, entry)
		return managedOutputPlan{Mode: "strm", Path: filePath}, err
	default:
		return managedOutputPlan{}, nil
	}
}

func (f *Flowpan) strmURL(cfg core.Config, baseURL string, entry p115.Entry) string {
	pickcode := strings.ToLower(entry.Pickcode)
	if cfg.StrmURLFormat == "query" {
		return baseURL + "/api/strm/redirect?pickcode=" + url.QueryEscape(pickcode)
	}
	idPart := pickcode
	if ext := strings.TrimPrefix(strings.ToLower(path.Ext(entry.Name)), "."); ext != "" {
		idPart += "." + ext
	}
	strmURL := baseURL + "/d/" + url.PathEscape(idPart)
	if cfg.StrmURLFormat != "pickname" {
		return strmURL
	}
	displayName := entry.Name
	if displayName == "" {
		displayName = idPart
	}
	if cfg.StrmURLEncode {
		displayName = url.PathEscape(displayName)
	} else {
		displayName = quoteDisplayName(displayName)
	}
	return strmURL + "?/" + displayName
}

func quoteDisplayName(displayName string) string {
	var builder strings.Builder
	for _, char := range displayName {
		if isSafeDisplayChar(char) || char > 127 {
			builder.WriteRune(char)
			continue
		}
		builder.WriteString(url.PathEscape(string(char)))
	}
	return builder.String()
}

func isSafeDisplayChar(char rune) bool {
	return (char >= 'A' && char <= 'Z') ||
		(char >= 'a' && char <= 'z') ||
		(char >= '0' && char <= '9') ||
		strings.ContainsRune("-._~()[]", char)
}

func validRedirectPickcode(pickcode string) bool {
	if len(pickcode) != 17 {
		return false
	}
	for _, char := range pickcode {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z') {
			return false
		}
	}
	return true
}

func panRelativePath(root string, target string, fallbackName string) (string, bool) {
	root = p115.CleanPath(root)
	target = p115.CleanPath(target)
	if root == "/" {
		rel := strings.TrimLeft(target, "/")
		if rel == "" {
			rel = fallbackName
		}
		return rel, true
	}
	root = strings.TrimRight(root, "/")
	rootName := path.Base(root)
	if target == root {
		if rootName == "." || rootName == "/" || rootName == "" {
			return fallbackName, true
		}
		return rootName, true
	}
	prefix := root + "/"
	if strings.HasPrefix(target, prefix) {
		rel := strings.TrimPrefix(target, prefix)
		if rootName == "." || rootName == "/" || rootName == "" {
			return rel, true
		}
		return path.Join(rootName, rel), true
	}
	return "", false
}

func (f *Flowpan) localDirPathForCloudPath(cfg core.Config, cloudPath string) (string, error) {
	rel, ok := panRelativePath(cfg.StrmPanPath, cloudPath, "")
	if !ok {
		return "", errors.New("路径计算失败：115网盘目录不是目录路径前缀")
	}
	if rel == "" {
		return cfg.StrmLocalPath, nil
	}
	return filepath.Join(cfg.StrmLocalPath, safeLocalRel(rel)), nil
}

func joinCloudPath(parentPath string, name string) string {
	parentPath = p115.CleanPath(parentPath)
	name = strings.TrimSpace(name)
	if parentPath == "/" {
		return "/" + name
	}
	return parentPath + "/" + name
}

func rewritePathPrefix(value string, oldPrefix string, newPrefix string) string {
	value = p115.CleanPath(value)
	oldPrefix = p115.CleanPath(oldPrefix)
	newPrefix = p115.CleanPath(newPrefix)
	if value == oldPrefix {
		return newPrefix
	}
	if strings.HasPrefix(value, oldPrefix+"/") {
		return newPrefix + strings.TrimPrefix(value, oldPrefix)
	}
	return value
}

func dirRelativePath(root string, target string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	relPath, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return "", err
	}
	if relPath == "." {
		return "", nil
	}
	return normalizeManifestRelativePath(relPath)
}

func safeLocalRel(rel string) string {
	rel = strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/")
	if rel == "" {
		return "_"
	}
	parts := strings.Split(rel, "/")
	for index, part := range parts {
		parts[index] = safePathPart(part)
	}
	return filepath.Join(parts...)
}

func safePathPart(part string) string {
	part = strings.TrimSpace(part)
	if part == "" || part == "." || part == ".." {
		return "_"
	}
	part = strings.ReplaceAll(part, ":", "：")
	for _, char := range `<>"\|?*` {
		part = strings.ReplaceAll(part, string(char), "_")
	}
	part = strings.TrimRight(part, " .")
	if part == "" {
		return "_"
	}
	return part
}

func strmPathKey(filename string) string {
	if abs, err := filepath.Abs(filename); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(filename)
}
