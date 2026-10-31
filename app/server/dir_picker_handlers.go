package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type dirPickerActionRequest struct {
	Type      string `json:"type"`
	Path      string `json:"path"`
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	AccountID string `json:"account_id"`
}

func (s *server) handleDirPickerMkdir(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload dirPickerActionRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	name, err := cleanDirPickerNewName(payload.Name)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	pickerType := normalizeDirPickerType(payload.Type)
	if pickerType == "local" {
		item, err := createLocalPickerFolder(payload.Path, name)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, map[string]any{"item": item}, "文件夹已创建")
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	entry, err := flowpan.CreateDirPickerCloudFolder(ctx, pickerType, payload.AccountID, payload.Path, name)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	cloudDirCache.clear()
	writeAPIOK(w, map[string]any{"item": dirItemFrom115Entry(entry)}, "文件夹已创建")
}

func (s *server) handleDirPickerRename(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload dirPickerActionRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	name, err := cleanDirPickerNewName(payload.Name)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	pickerType := normalizeDirPickerType(payload.Type)
	if pickerType == "local" {
		item, err := renameLocalPickerItem(payload.Path, name)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, map[string]any{"item": item}, "名称已修改")
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	if err := flowpan.RenameDirPickerCloudItem(ctx, pickerType, payload.AccountID, payload.ID, name); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	cloudDirCache.clear()
	writeAPIOK(w, map[string]any{"id": payload.ID, "name": name}, "名称已修改")
}

func normalizeDirPickerType(value string) string {
	switch strings.TrimSpace(value) {
	case "local", "sub115", "sub115Pool":
		return strings.TrimSpace(value)
	default:
		return "cloud"
	}
}

func cleanDirPickerNewName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		return "", errors.New("名称不能为空")
	}
	if strings.ContainsAny(name, `/\`) {
		return "", errors.New("名称不能包含路径分隔符")
	}
	return name, nil
}

func createLocalPickerFolder(currentPath string, name string) (dirItem, error) {
	currentPath = strings.TrimSpace(currentPath)
	if currentPath == "" {
		return dirItem{}, errors.New("请选择本地目录后再新建文件夹")
	}
	current, err := filepath.Abs(currentPath)
	if err != nil {
		return dirItem{}, err
	}
	info, err := os.Stat(current)
	if err != nil {
		return dirItem{}, err
	}
	if !info.IsDir() {
		return dirItem{}, errors.New("当前目标不是目录")
	}
	target := filepath.Join(current, name)
	if err := os.Mkdir(target, 0o755); err != nil {
		return dirItem{}, err
	}
	created, err := os.Stat(target)
	if err != nil {
		return dirItem{}, err
	}
	return localPickerItem(target, created), nil
}

func renameLocalPickerItem(targetPath string, name string) (dirItem, error) {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		return dirItem{}, errors.New("路径不能为空")
	}
	current, err := filepath.Abs(targetPath)
	if err != nil {
		return dirItem{}, err
	}
	info, err := os.Stat(current)
	if err != nil {
		return dirItem{}, err
	}
	parent := filepath.Dir(current)
	next := filepath.Join(parent, name)
	if err := os.Rename(current, next); err != nil {
		return dirItem{}, err
	}
	renamed, err := os.Stat(next)
	if err != nil {
		return dirItem{}, err
	}
	item := localPickerItem(next, renamed)
	item.IsDir = info.IsDir()
	if info.IsDir() {
		item.Type = "dir"
	}
	return item, nil
}

func localPickerItem(target string, info os.FileInfo) dirItem {
	itemType := "file"
	size := info.Size()
	if info.IsDir() {
		itemType = "dir"
		size = 0
	}
	return dirItem{
		Name:       info.Name(),
		Path:       target,
		Type:       itemType,
		IsDir:      info.IsDir(),
		Size:       size,
		SizeText:   formatDirItemSize(size),
		ModifiedAt: info.ModTime().Format("2006-01-02 15:04:05"),
	}
}
