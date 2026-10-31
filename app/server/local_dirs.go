package server

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func listLocalDirs(target string, onlyDirs bool) (dirListData, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return localRoots()
	}
	current, err := filepath.Abs(target)
	if err != nil {
		return localRoots()
	}
	info, err := os.Stat(current)
	if err != nil {
		return localRoots()
	}
	if !info.IsDir() {
		return localRoots()
	}
	entries, err := os.ReadDir(current)
	if err != nil {
		return localRoots()
	}
	var items []dirItem
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		itemType := "file"
		size := info.Size()
		if entry.IsDir() {
			itemType = "dir"
			size = 0
		}
		if onlyDirs && !entry.IsDir() {
			continue
		}
		items = append(items, dirItem{
			Name:       name,
			Path:       filepath.Join(current, name),
			Type:       itemType,
			IsDir:      entry.IsDir(),
			Size:       size,
			SizeText:   formatDirItemSize(size),
			ModifiedAt: info.ModTime().Format("2006-01-02 15:04:05"),
		})
	}
	sortDirItems(items)
	parent := filepath.Dir(current)
	if parent == current {
		parent = ""
	}
	return dirListData{Current: current, Parent: parent, Items: items}, nil
}

func localRoots() (dirListData, error) {
	if runtime.GOOS != "windows" {
		return listLocalDirs("/", true)
	}
	var items []dirItem
	for drive := 'A'; drive <= 'Z'; drive++ {
		root := fmt.Sprintf("%c:\\", drive)
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			items = append(items, dirItem{Name: root, Path: root, Type: "dir", IsDir: true})
		}
	}
	return dirListData{Current: "", Parent: "", Items: items}, nil
}
