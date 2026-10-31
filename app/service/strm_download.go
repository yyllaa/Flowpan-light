package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func (f *Flowpan) cleanMissingStrm(cfg core.Config, expected map[string]bool, previous strmManifest) (int, error) {
	root := strings.TrimSpace(cfg.StrmLocalPath)
	if root == "" {
		return 0, errors.New("本地输出目录不能为空")
	}
	panPathChanged := p115.CleanPath(previous.PanPath) != p115.CleanPath(cfg.StrmPanPath)
	if panPathChanged {
		if !cfg.StrmCleanOnPanPathChange {
			return 0, nil
		}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return 0, err
	}
	cleanupDirs := map[string]string{}
	seriesDirs := map[string]bool{}
	rememberCleanupDirs := func(start string) error {
		current, err := filepath.Abs(start)
		if err != nil {
			return err
		}
		for current != absRoot {
			relPath, err := filepath.Rel(absRoot, current)
			if err != nil {
				return err
			}
			if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
				return errors.New("STRM cleanup path escapes local root")
			}
			key := strmPathKey(current)
			if _, ok := cleanupDirs[key]; !ok {
				cleanupDirs[key] = current
				hasSeriesFiles, err := hasGeneratedSeriesSidecars(current)
				if err != nil {
					return err
				}
				seriesDirs[key] = hasSeriesFiles
			}
			current = filepath.Dir(current)
		}
		return nil
	}
	removed := 0
	for _, relPath := range previous.Files {
		if expected[relPath] {
			continue
		}
		filename, err := manifestFilePath(root, relPath)
		if err != nil {
			return removed, err
		}
		isSTRM := strings.EqualFold(filepath.Ext(filename), ".strm")
		if err := rememberCleanupDirs(filepath.Dir(filename)); err != nil {
			return removed, err
		}
		if err := os.Remove(filename); err != nil && !os.IsNotExist(err) {
			return removed, err
		} else if err == nil {
			removed++
		}
		if isSTRM {
			sidecarRemoved, err := removeLocalMediaSidecars(root, filename, expected)
			if err != nil {
				return removed, err
			}
			removed += sidecarRemoved
		}
	}
	dirs := make([]string, 0, len(cleanupDirs))
	for _, localDir := range cleanupDirs {
		dirs = append(dirs, localDir)
	}
	sort.Slice(dirs, func(i int, j int) bool {
		return len(dirs[i]) > len(dirs[j])
	})
	for _, localDir := range dirs {
		key := strmPathKey(localDir)
		if seriesDirs[key] {
			hasSTRM, err := directoryContainsSTRM(localDir)
			if err != nil {
				return removed, err
			}
			if !hasSTRM {
				seriesRemoved, err := removeGeneratedSeriesSidecars(root, localDir)
				if err != nil {
					return removed, err
				}
				removed += seriesRemoved
			}
		}
		if err := pruneEmptyParents(root, localDir); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (r *StrmGenerateResult) addDetail(status string, entry p115.Entry, outputPath string, reason string) {
	r.Details = append(r.Details, StrmGenerateDetail{
		Status:     status,
		Path:       entry.Path,
		OutputPath: outputPath,
		Reason:     reason,
	})
}

func syncStrmFile(filename string, content string) (string, error) {
	existing, err := os.ReadFile(filename)
	switch {
	case err == nil:
		if string(existing) == content {
			return "reused", nil
		}
	case !os.IsNotExist(err):
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filename, []byte(content), 0o644); err != nil {
		return "", err
	}
	if existing != nil {
		return "updated", nil
	}
	return "generated", nil
}

func (f *Flowpan) syncDownloadedFile(ctx context.Context, cfg core.Config, entry p115.Entry, filename string) (string, error) {
	return syncDownloadedFileWithResolver(ctx, entry, filename, func(ctx context.Context, pickcode string, userAgent string) (string, error) {
		return f.redirectURL(ctx, cfg, pickcode, userAgent)
	})
}

func syncDownloadedFileWith115Client(ctx context.Context, client *p115.Client, entry p115.Entry, filename string) (string, error) {
	if client == nil {
		return "", errors.New("115 客户端未初始化")
	}
	return syncDownloadedFileWithResolver(ctx, entry, filename, func(ctx context.Context, pickcode string, userAgent string) (string, error) {
		return client.CookieDownloadURL(ctx, pickcode, userAgent)
	})
}

func syncDownloadedFileWithResolver(ctx context.Context, entry p115.Entry, filename string, resolveURL func(context.Context, string, string) (string, error)) (string, error) {
	expectedSHA1 := normalizedSHA1(entry.SHA1)
	if reusableDownloadedFile(filename, entry.Size, expectedSHA1) {
		return "reused", nil
	}
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		return "", err
	}
	userAgent := "Mozilla/5.0"
	downloadURL, err := resolveURL(ctx, entry.Pickcode, userAgent)
	if err != nil {
		return "", err
	}
	tmpPath := filename + ".part"
	_ = os.Remove(tmpPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return "", errors.New("下载失败: HTTP " + resp.Status)
	}
	file, err := os.Create(tmpPath)
	if err != nil {
		return "", err
	}
	writer := io.Writer(file)
	hasher := sha1.New()
	if expectedSHA1 != "" {
		writer = io.MultiWriter(file, hasher)
	}
	if _, err := io.Copy(writer, resp.Body); err != nil {
		_ = file.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if entry.Size > 0 {
		info, err := os.Stat(tmpPath)
		if err != nil {
			_ = os.Remove(tmpPath)
			return "", err
		}
		if info.Size() != entry.Size {
			_ = os.Remove(tmpPath)
			return "", errors.New("下载后文件大小校验失败")
		}
	}
	if expectedSHA1 != "" {
		if actualSHA1 := hex.EncodeToString(hasher.Sum(nil)); actualSHA1 != expectedSHA1 {
			_ = os.Remove(tmpPath)
			return "", errors.New("下载后文件 SHA1 校验失败")
		}
	}
	if err := os.Rename(tmpPath, filename); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return "downloaded", nil
}

func reusableDownloadedFile(filename string, size int64, expectedSHA1 string) bool {
	if size <= 0 {
		return false
	}
	info, err := os.Stat(filename)
	if err != nil {
		return false
	}
	if info.IsDir() || info.Size() != size {
		return false
	}
	if expectedSHA1 == "" {
		return true
	}
	actualSHA1, err := fileSHA1(filename)
	if err != nil {
		return false
	}
	return actualSHA1 == expectedSHA1
}

func fileSHA1(filename string) (string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hasher := sha1.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func normalizedSHA1(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
