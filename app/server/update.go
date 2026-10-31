package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const updateUploadLimit = 512 << 20

func (s *server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeAPIOK(w, flowpan.UpdateStatus())
}

func (s *server) handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	packagePath, err := s.saveUpdateUpload(w, r)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	result, err := flowpan.InstallUpdatePackage(ctx, packagePath)
	if err != nil {
		s.appendRuntimeLog("[update] 更新失败 path=%s err=%v", packagePath, err)
		writeAPIBadRequestErr(w, err)
		return
	}
	s.appendRuntimeLog("[update] 更新完成 version=%s files=%d backup=%s", result.Version, len(result.Applied), result.BackupDir)
	writeAPIOK(w, result, "更新已安装，重启容器后生效")
}

func (s *server) saveUpdateUpload(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, updateUploadLimit)
	if err := r.ParseMultipartForm(updateUploadLimit); err != nil {
		return "", fmt.Errorf("读取更新包失败: %w", err)
	}
	file, header, err := r.FormFile("package")
	if err != nil {
		return "", fmt.Errorf("请选择更新包")
	}
	defer func() { _ = file.Close() }()
	name := "update.zip"
	if header != nil && strings.TrimSpace(header.Filename) != "" {
		name = filepath.Base(header.Filename)
	}
	if !strings.HasSuffix(strings.ToLower(name), ".zip") {
		return "", fmt.Errorf("更新包必须是 zip 文件")
	}
	uploadDir := filepath.Join(s.paths.ConfigDir, "updates", "uploads")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(uploadDir, time.Now().Format("20060102-150405")+"-"+name)
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(out, file)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(target)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(target)
		return "", closeErr
	}
	return target, nil
}
