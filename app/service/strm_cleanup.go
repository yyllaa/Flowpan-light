package service

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"flowpan/app/p115"
)

var generatedMediaSidecarSuffixes = []string{
	"-poster",
	"-fanart",
	"-thumb",
}

var generatedSeriesSidecarNames = map[string]bool{
	"tvshow.nfo":  true,
	"poster.jpg":  true,
	"poster.png":  true,
	"poster.webp": true,
	"fanart.jpg":  true,
	"fanart.png":  true,
	"fanart.webp": true,
}

func mediaSidecarMatches(name string, stem string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if !sidecarExts[ext] {
		return false
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if strings.EqualFold(base, stem) {
		return true
	}
	for _, suffix := range generatedMediaSidecarSuffixes {
		if strings.EqualFold(base, stem+suffix) {
			return true
		}
	}
	return false
}

func removeLocalMediaSidecars(root string, mediaPath string, preserveRelPaths map[string]bool) (int, error) {
	localDir := filepath.Dir(mediaPath)
	if _, err := dirRelativePath(root, localDir); err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	stem := strings.TrimSuffix(filepath.Base(mediaPath), filepath.Ext(mediaPath))
	removed := 0
	for _, item := range entries {
		if item.IsDir() || !mediaSidecarMatches(item.Name(), stem) {
			continue
		}
		targetPath := filepath.Join(localDir, item.Name())
		relPath, err := strmRelativePath(root, targetPath)
		if err != nil {
			return removed, err
		}
		if preserveRelPaths[relPath] {
			continue
		}
		if err := os.Remove(targetPath); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, err
		}
		removed++
	}
	return removed, nil
}

func hasGeneratedSeriesSidecars(localDir string) (bool, error) {
	entries, err := os.ReadDir(localDir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, item := range entries {
		if !item.IsDir() && strings.EqualFold(item.Name(), "tvshow.nfo") {
			return true, nil
		}
	}
	return false, nil
}

func removeGeneratedSeriesSidecars(root string, localDir string) (int, error) {
	if _, err := dirRelativePath(root, localDir); err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, item := range entries {
		if item.IsDir() || !generatedSeriesSidecarNames[strings.ToLower(item.Name())] {
			continue
		}
		if err := os.Remove(filepath.Join(localDir, item.Name())); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, err
		}
		removed++
	}
	return removed, nil
}

func removeManagedDirectoryTree(root string, localDir string) (bool, error) {
	relPath, err := dirRelativePath(root, localDir)
	if err != nil {
		return false, err
	}
	if relPath == "" {
		return false, errors.New("STRM cleanup refuses to remove local root")
	}
	if _, err := os.Stat(localDir); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if err := os.RemoveAll(localDir); err != nil {
		return false, err
	}
	return true, nil
}

func directoryContainsSTRM(localDir string) (bool, error) {
	found := false
	err := filepath.WalkDir(localDir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".strm") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return found, nil
}

func cloudPathWithin(prefix string, value string) bool {
	prefix = p115.CleanPath(prefix)
	value = p115.CleanPath(value)
	return value == prefix || strings.HasPrefix(value, prefix+"/")
}
