package service

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

// OrphanScanResult is derived exclusively from the local STRM tree and the
// persisted cloud index. It deliberately does not call a 115 API.
type OrphanScanResult struct {
	LocalPath     string       `json:"local_path"`
	PanPath       string       `json:"pan_path"`
	SyncedAt      string       `json:"synced_at"`
	CloudEntries  int          `json:"cloud_entries"`
	ScannedFiles  int          `json:"scanned_files"`
	ScannedDirs   int          `json:"scanned_dirs"`
	OrphanFiles   []OrphanItem `json:"orphan_files"`
	OrphanDirs    []OrphanItem `json:"orphan_dirs"`
	MetadataFiles int          `json:"metadata_files"`
	MetadataSize  int64        `json:"metadata_size"`
	OrphanSize    int64        `json:"orphan_size"`
	FinishedAt    string       `json:"finished_at"`
}

type OrphanItem struct {
	Key          string           `json:"key"`
	Path         string           `json:"path"`
	Size         int64            `json:"size"`
	ModifiedAt   string           `json:"modified_at"`
	MediaFiles   int              `json:"media_files,omitempty"`
	Metadata     []OrphanMetadata `json:"metadata,omitempty"`
	MetadataSize int64            `json:"metadata_size,omitempty"`
}

type OrphanMetadata struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type OrphanDeleteResult struct {
	DeletedFiles    int      `json:"deleted_files"`
	DeletedDirs     int      `json:"deleted_dirs"`
	DeletedMetadata int      `json:"deleted_metadata"`
	Failed          []string `json:"failed,omitempty"`
}

type orphanMediaFile struct {
	relPath    string
	path       string
	size       int64
	modifiedAt string
	metadata   []OrphanMetadata
}

type orphanScanData struct {
	result      OrphanScanResult
	media       map[string]orphanMediaFile
	directories map[string][]string
}

func (f *Flowpan) ScanLocalOrphans() (OrphanScanResult, error) {
	scan, err := f.scanLocalOrphans()
	return scan.result, err
}

func (f *Flowpan) DeleteLocalOrphans(keys []string) (OrphanDeleteResult, error) {
	if len(keys) == 0 {
		return OrphanDeleteResult{}, errors.New("请先勾选需要删除的孤儿项目")
	}
	scan, err := f.scanLocalOrphans()
	if err != nil {
		return OrphanDeleteResult{}, err
	}
	selectedFiles := map[string]bool{}
	selectedDirs := map[string]bool{}
	for _, key := range keys {
		key = strings.TrimSpace(key)
		switch {
		case strings.HasPrefix(key, "file:"):
			rel := strings.TrimPrefix(key, "file:")
			if _, ok := scan.media[rel]; !ok {
				return OrphanDeleteResult{}, errors.New("孤儿预览已变化，请重新检测后再删除")
			}
			selectedFiles[rel] = true
		case strings.HasPrefix(key, "dir:"):
			rel := strings.TrimPrefix(key, "dir:")
			if _, ok := scan.directories[rel]; !ok {
				return OrphanDeleteResult{}, errors.New("孤儿预览已变化，请重新检测后再删除")
			}
			selectedDirs[rel] = true
		default:
			return OrphanDeleteResult{}, errors.New("孤儿删除项目无效")
		}
	}

	for dir := range selectedDirs {
		for _, mediaRel := range scan.directories[dir] {
			selectedFiles[mediaRel] = true
		}
	}
	result := OrphanDeleteResult{}
	paths := make([]string, 0, len(selectedFiles))
	for rel := range selectedFiles {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		item := scan.media[rel]
		if err := orphanRemoveMedia(scan.result.LocalPath, item); err != nil {
			result.Failed = append(result.Failed, rel+": "+err.Error())
			continue
		}
		result.DeletedFiles++
		result.DeletedMetadata += len(item.metadata)
	}
	// Remove only directories that became empty after the controlled file cleanup.
	dirs := make([]string, 0, len(selectedDirs))
	for rel := range selectedDirs {
		dirs = append(dirs, rel)
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, rel := range dirs {
		target := filepath.Join(scan.result.LocalPath, filepath.FromSlash(rel))
		if _, err := dirRelativePath(scan.result.LocalPath, target); err != nil {
			result.Failed = append(result.Failed, rel+": "+err.Error())
			continue
		}
		if err := os.Remove(target); err == nil || os.IsNotExist(err) {
			result.DeletedDirs++
		} else {
			// Unknown files remain in the folder. Keeping it is intentional.
			remaining, readErr := os.ReadDir(target)
			if readErr == nil && len(remaining) > 0 {
				continue
			}
			if readErr != nil && os.IsNotExist(readErr) {
				result.DeletedDirs++
				continue
			}
			result.Failed = append(result.Failed, rel+": "+err.Error())
		}
	}
	return result, nil
}

func (f *Flowpan) scanLocalOrphans() (orphanScanData, error) {
	cfg := f.Config()
	if strings.TrimSpace(cfg.StrmLocalPath) == "" || strings.TrimSpace(cfg.StrmPanPath) == "" {
		return orphanScanData{}, errors.New("请先配置 STRM 本地目录和网盘目录")
	}
	rootPath := p115.CleanPath(cfg.StrmPanPath)
	indexRoot, ok, err := core.LoadCloudIndexRoot(f.paths, rootPath)
	if err != nil {
		return orphanScanData{}, err
	}
	if !ok || strings.TrimSpace(indexRoot.SyncedAt) == "" {
		return orphanScanData{}, errors.New("未找到 STRM 同步索引，请先完成一次全量同步")
	}
	if !sameLocalPath(indexRoot.LocalPath, cfg.StrmLocalPath) {
		return orphanScanData{}, errors.New("当前 STRM 本地目录与同步索引不一致，请先全量同步")
	}
	if info, err := os.Stat(cfg.StrmLocalPath); err != nil || !info.IsDir() {
		if os.IsNotExist(err) {
			return orphanScanData{}, errors.New("STRM 本地目录不存在")
		}
		return orphanScanData{}, err
	}
	entries, err := core.ListCloudIndexEntries(f.paths, rootPath)
	if err != nil {
		return orphanScanData{}, err
	}
	expectedFiles, expectedDirs := f.orphanExpectedLocalPaths(cfg, entries)
	data := orphanScanData{
		result: OrphanScanResult{
			LocalPath: cfg.StrmLocalPath, PanPath: rootPath, SyncedAt: indexRoot.SyncedAt, CloudEntries: len(entries),
			OrphanFiles: []OrphanItem{}, OrphanDirs: []OrphanItem{},
		},
		media: map[string]orphanMediaFile{}, directories: map[string][]string{},
	}
	mediaExts := strmExtSet(cfg.StrmMediaExts)
	err = filepath.WalkDir(cfg.StrmLocalPath, func(filename string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			data.result.ScannedDirs++
			return nil
		}
		data.result.ScannedFiles++
		rel, err := strmRelativePath(cfg.StrmLocalPath, filename)
		if err != nil {
			return err
		}
		if expectedFiles[rel] || !orphanMediaCandidate(filename, mediaExts) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		metadata, err := orphanSidecars(cfg.StrmLocalPath, filename)
		if err != nil {
			return err
		}
		data.media[rel] = orphanMediaFile{relPath: rel, path: filename, size: info.Size(), modifiedAt: info.ModTime().Format(time.RFC3339), metadata: metadata}
		return nil
	})
	if err != nil {
		return orphanScanData{}, err
	}

	// A missing cloud directory is shown once as a folder, not repeated as every
	// contained file. Files within a known cloud directory stay individually selectable.
	for rel := range data.media {
		parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
		if parent == "." {
			parent = ""
		}
		orphanDir := firstOrphanParent(parent, expectedDirs)
		if orphanDir == "" {
			continue
		}
		data.directories[orphanDir] = append(data.directories[orphanDir], rel)
	}
	for rel, item := range data.media {
		inOrphanDir := false
		for dir, files := range data.directories {
			if strings.HasPrefix(rel, dir+"/") || containsOrphanMedia(files, rel) {
				inOrphanDir = true
				break
			}
		}
		if inOrphanDir {
			continue
		}
		data.result.OrphanFiles = append(data.result.OrphanFiles, orphanItemFromMedia("file:", item))
	}
	for dir, files := range data.directories {
		item := OrphanItem{Key: "dir:" + dir, Path: dir, MediaFiles: len(files), Metadata: []OrphanMetadata{}}
		latest := ""
		for _, rel := range files {
			media := data.media[rel]
			item.Size += media.size
			item.Metadata = append(item.Metadata, media.metadata...)
			if media.modifiedAt > latest {
				latest = media.modifiedAt
			}
		}
		item.ModifiedAt = latest
		for _, metadata := range item.Metadata {
			item.MetadataSize += metadata.Size
		}
		data.result.OrphanDirs = append(data.result.OrphanDirs, item)
	}
	sort.Slice(data.result.OrphanFiles, func(i, j int) bool { return data.result.OrphanFiles[i].Path < data.result.OrphanFiles[j].Path })
	sort.Slice(data.result.OrphanDirs, func(i, j int) bool { return data.result.OrphanDirs[i].Path < data.result.OrphanDirs[j].Path })
	for _, group := range [][]OrphanItem{data.result.OrphanFiles, data.result.OrphanDirs} {
		for _, item := range group {
			data.result.OrphanSize += item.Size
			data.result.MetadataFiles += len(item.Metadata)
			data.result.MetadataSize += item.MetadataSize
		}
	}
	data.result.FinishedAt = time.Now().Format(time.RFC3339)
	return data, nil
}

func (f *Flowpan) orphanExpectedLocalPaths(cfg core.Config, entries []core.CloudIndexEntry) (map[string]bool, map[string]bool) {
	expectedFiles := map[string]bool{}
	expectedDirs := map[string]bool{}
	mediaExts := strmExtSet(cfg.StrmMediaExts)
	for _, entry := range entries {
		if entry.IsDir {
			localDir, err := f.localDirPathForCloudPath(cfg, entry.Path)
			if err == nil {
				if rel, relErr := dirRelativePath(cfg.StrmLocalPath, localDir); relErr == nil && rel != "" {
					expectedDirs[rel] = true
				}
			}
			continue
		}
		plan, err := f.managedOutputPlan(cfg, cloudIndexEntryToP115(entry), mediaExts)
		if err != nil || plan.Mode == "" {
			continue
		}
		rel, err := strmRelativePath(cfg.StrmLocalPath, plan.Path)
		if err != nil {
			continue
		}
		expectedFiles[rel] = true
		for parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel))); parent != "" && parent != "."; parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(parent))) {
			expectedDirs[parent] = true
		}
	}
	return expectedFiles, expectedDirs
}

func cloudIndexEntryToP115(entry core.CloudIndexEntry) p115.Entry {
	return p115.Entry{ID: entry.ID, ParentID: entry.ParentID, Path: entry.Path, Name: entry.Name, IsDir: entry.IsDir, Pickcode: entry.Pickcode, Size: entry.Size, SHA1: entry.SHA1}
}

func sameLocalPath(left string, right string) bool {
	leftAbs, leftErr := filepath.Abs(strings.TrimSpace(left))
	rightAbs, rightErr := filepath.Abs(strings.TrimSpace(right))
	if leftErr != nil || rightErr != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(leftAbs), filepath.Clean(rightAbs))
}

func orphanMediaCandidate(filename string, mediaExts map[string]bool) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == ".strm" {
		return true
	}
	return mediaExts[strings.TrimPrefix(ext, ".")]
}

func orphanSidecars(root string, mediaPath string) ([]OrphanMetadata, error) {
	entries, err := os.ReadDir(filepath.Dir(mediaPath))
	if err != nil {
		return nil, err
	}
	stem := strings.TrimSuffix(filepath.Base(mediaPath), filepath.Ext(mediaPath))
	result := []OrphanMetadata{}
	for _, entry := range entries {
		if entry.IsDir() || !mediaSidecarMatches(entry.Name(), stem) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		filename := filepath.Join(filepath.Dir(mediaPath), entry.Name())
		rel, err := strmRelativePath(root, filename)
		if err != nil {
			return nil, err
		}
		result = append(result, OrphanMetadata{Path: rel, Size: info.Size()})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}

func firstOrphanParent(parent string, expectedDirs map[string]bool) string {
	parts := strings.Split(strings.Trim(parent, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	for index := range parts {
		candidate := strings.Join(parts[:index+1], "/")
		if !expectedDirs[candidate] {
			return candidate
		}
	}
	return ""
}

func containsOrphanMedia(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func orphanItemFromMedia(prefix string, item orphanMediaFile) OrphanItem {
	result := OrphanItem{Key: prefix + item.relPath, Path: item.relPath, Size: item.size, ModifiedAt: item.modifiedAt, MediaFiles: 1, Metadata: item.metadata}
	for _, metadata := range item.metadata {
		result.MetadataSize += metadata.Size
	}
	return result
}

func orphanRemoveMedia(root string, item orphanMediaFile) error {
	if _, err := strmRelativePath(root, item.path); err != nil {
		return err
	}
	if err := os.Remove(item.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, metadata := range item.metadata {
		path, err := manifestFilePath(root, metadata.Path)
		if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return pruneEmptyParents(root, filepath.Dir(item.path))
}
