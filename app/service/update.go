package service

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"flowpan/app/version"
)

const updateMaxFiles = 5000

type UpdateManifest struct {
	Version string               `json:"version"`
	Files   []UpdateManifestFile `json:"files"`
}

type UpdateManifestFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type UpdateStatus struct {
	CurrentVersion string `json:"current_version"`
	Commit         string `json:"commit,omitempty"`
	BuildTime      string `json:"build_time,omitempty"`
	Docker         bool   `json:"docker"`
	RuntimeRoot    string `json:"runtime_root"`
	UpdateDir      string `json:"update_dir"`
}

type UpdateInstallResult struct {
	Version         string   `json:"version"`
	Applied         []string `json:"applied"`
	BackupDir       string   `json:"backup_dir"`
	RestartRequired bool     `json:"restart_required"`
}

type updateBackup struct {
	target  string
	backup  string
	existed bool
}

func (f *Flowpan) UpdateStatus() UpdateStatus {
	info := version.Current()
	return UpdateStatus{
		CurrentVersion: info.Version,
		Commit:         info.Commit,
		BuildTime:      info.BuildTime,
		Docker:         runningInDocker(),
		RuntimeRoot:    f.paths.Root,
		UpdateDir:      filepath.Join(f.paths.ConfigDir, "updates"),
	}
}

func (f *Flowpan) InstallUpdatePackage(ctx context.Context, packagePath string) (UpdateInstallResult, error) {
	reader, err := zip.OpenReader(packagePath)
	if err != nil {
		return UpdateInstallResult{}, fmt.Errorf("更新包无法打开: %w", err)
	}
	defer func() { _ = reader.Close() }()

	entries := map[string]*zip.File{}
	for _, file := range reader.File {
		entries[path.Clean(strings.ReplaceAll(file.Name, "\\", "/"))] = file
	}
	manifestFile := entries["manifest.json"]
	if manifestFile == nil {
		return UpdateInstallResult{}, errors.New("更新包缺少 manifest.json")
	}
	manifest, err := readUpdateManifest(manifestFile)
	if err != nil {
		return UpdateInstallResult{}, err
	}
	if err := f.validateUpdateManifest(manifest); err != nil {
		return UpdateInstallResult{}, err
	}
	if err := verifyUpdateFiles(manifest, entries); err != nil {
		return UpdateInstallResult{}, err
	}
	stagedRuntime, err := stageUpdateRuntimeOverlay(f.paths.ConfigDir, manifest, entries)
	if err != nil {
		return UpdateInstallResult{}, fmt.Errorf("持久化更新准备失败: %w", err)
	}
	defer func() { _ = os.RemoveAll(stagedRuntime) }()

	stamp := time.Now().Format("20060102-150405")
	backupDir := filepath.Join(f.paths.ConfigDir, "updates", "backups", safeUpdateName(version.Version)+"-"+stamp)
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return UpdateInstallResult{}, err
	}

	applied := make([]string, 0, len(manifest.Files))
	backups := make([]updateBackup, 0, len(manifest.Files))
	for _, item := range manifest.Files {
		select {
		case <-ctx.Done():
			_ = restoreUpdateBackups(backups)
			return UpdateInstallResult{}, ctx.Err()
		default:
		}
		target, err := f.resolveUpdateTarget(item.Path)
		if err != nil {
			_ = restoreUpdateBackups(backups)
			return UpdateInstallResult{}, err
		}
		entry := entries[cleanUpdatePath(item.Path)]
		backup, err := backupUpdateTarget(target, backupDir, cleanUpdatePath(item.Path))
		if err != nil {
			_ = restoreUpdateBackups(backups)
			return UpdateInstallResult{}, err
		}
		backups = append(backups, backup)
		if isExecutableTarget(target) && backup.existed {
			if err := writeUpdateRollbackMarker(f.paths.ConfigDir, backupDir); err != nil {
				_ = restoreUpdateBackups(backups)
				return UpdateInstallResult{}, err
			}
		}
		if err := applyUpdateEntry(ctx, entry, target, item, manifest.Version); err != nil {
			_ = restoreUpdateBackups(backups)
			return UpdateInstallResult{}, err
		}
		applied = append(applied, item.Path)
	}
	if err := commitUpdateRuntimeOverlay(f.paths.ConfigDir, stagedRuntime); err != nil {
		_ = restoreUpdateBackups(backups)
		return UpdateInstallResult{}, fmt.Errorf("持久化更新提交失败: %w", err)
	}

	return UpdateInstallResult{
		Version:         manifest.Version,
		Applied:         applied,
		BackupDir:       backupDir,
		RestartRequired: true,
	}, nil
}

func stageUpdateRuntimeOverlay(configDir string, manifest UpdateManifest, entries map[string]*zip.File) (string, error) {
	runtimeDir := filepath.Join(configDir, "updates", "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(runtimeDir, ".active-")
	if err != nil {
		return "", err
	}
	failed := true
	defer func() {
		if failed {
			_ = os.RemoveAll(stage)
		}
	}()
	active := filepath.Join(runtimeDir, "active")
	if info, statErr := os.Stat(active); statErr == nil && info.IsDir() {
		if err := copyUpdateRuntimeTree(active, stage); err != nil {
			return "", err
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return "", statErr
	}
	for _, item := range manifest.Files {
		clean := cleanUpdatePath(item.Path)
		entry := entries[clean]
		if entry == nil {
			return "", fmt.Errorf("更新文件不存在: %s", item.Path)
		}
		target := filepath.Join(stage, filepath.FromSlash(clean))
		if !pathInside(target, stage) {
			return "", fmt.Errorf("非法持久化更新路径: %s", item.Path)
		}
		if err := writeUpdateRuntimeEntry(entry, target); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(stage, "version"), []byte(strings.TrimSpace(manifest.Version)+"\n"), 0o644); err != nil {
		return "", err
	}
	failed = false
	return stage, nil
}

func commitUpdateRuntimeOverlay(configDir string, stage string) error {
	runtimeDir := filepath.Join(configDir, "updates", "runtime")
	active := filepath.Join(runtimeDir, "active")
	previous := filepath.Join(runtimeDir, ".previous-"+strconv.Itoa(os.Getpid()))
	_ = os.RemoveAll(previous)
	hadActive := false
	if info, err := os.Stat(active); err == nil && info.IsDir() {
		if err := os.Rename(active, previous); err != nil {
			return err
		}
		hadActive = true
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(stage, active); err != nil {
		if hadActive {
			_ = os.Rename(previous, active)
		}
		return err
	}
	if hadActive {
		_ = os.RemoveAll(previous)
	}
	return nil
}

func writeUpdateRuntimeEntry(entry *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	rc, err := entry.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	mode := entry.Mode()
	if mode == 0 {
		mode = 0o644
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, rc)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func copyUpdateRuntimeTree(source string, target string) error {
	return filepath.WalkDir(source, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, current)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("持久化更新目录包含符号链接: %s", current)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("持久化更新目录包含非常规文件: %s", current)
		}
		return copyFile(current, destination, info.Mode())
	})
}

func readUpdateManifest(file *zip.File) (UpdateManifest, error) {
	rc, err := file.Open()
	if err != nil {
		return UpdateManifest{}, err
	}
	defer func() { _ = rc.Close() }()
	var manifest UpdateManifest
	if err := json.NewDecoder(io.LimitReader(rc, 1024*1024)).Decode(&manifest); err != nil {
		return UpdateManifest{}, fmt.Errorf("manifest.json 格式错误: %w", err)
	}
	return manifest, nil
}

func (f *Flowpan) validateUpdateManifest(manifest UpdateManifest) error {
	if strings.TrimSpace(manifest.Version) == "" {
		return errors.New("更新包版本不能为空")
	}
	if manifest.Version == version.Version {
		return errors.New("当前已经是该版本，不重复更新")
	}
	if len(manifest.Files) == 0 {
		return errors.New("更新包没有文件")
	}
	if len(manifest.Files) > updateMaxFiles {
		return fmt.Errorf("更新包文件过多: %d", len(manifest.Files))
	}
	seen := map[string]bool{}
	for _, item := range manifest.Files {
		clean := cleanUpdatePath(item.Path)
		if clean == "." || clean == "" {
			return errors.New("更新文件路径不能为空")
		}
		if seen[clean] {
			return fmt.Errorf("更新文件重复: %s", item.Path)
		}
		seen[clean] = true
		if _, err := f.resolveUpdateTarget(clean); err != nil {
			return err
		}
	}
	return nil
}

func verifyUpdateFiles(manifest UpdateManifest, entries map[string]*zip.File) error {
	for _, item := range manifest.Files {
		clean := cleanUpdatePath(item.Path)
		entry := entries[clean]
		if entry == nil {
			return fmt.Errorf("更新包缺少文件: %s", item.Path)
		}
		if item.Size >= 0 && int64(entry.UncompressedSize64) != item.Size {
			return fmt.Errorf("更新文件大小不匹配: %s", item.Path)
		}
		sum, err := zipFileSHA256(entry)
		if err != nil {
			return err
		}
		if !strings.EqualFold(sum, strings.TrimSpace(item.SHA256)) {
			return fmt.Errorf("更新文件校验失败: %s", item.Path)
		}
	}
	return nil
}

func (f *Flowpan) resolveUpdateTarget(rel string) (string, error) {
	clean := cleanUpdatePath(rel)
	if clean == "." || clean == "" || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return "", fmt.Errorf("非法更新路径: %s", rel)
	}
	var target string
	switch {
	case clean == "flowpan" || clean == "flowpan.exe" || clean == "bin/flowpan" || clean == "bin/flowpan.exe":
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		target = exe
	case strings.HasPrefix(clean, "web/"):
		target = filepath.Join(f.paths.Root, filepath.FromSlash(clean))
	default:
		return "", fmt.Errorf("不允许更新该路径: %s", rel)
	}
	target = filepath.Clean(target)
	for _, protected := range []string{f.paths.ConfigDir, f.paths.LogsDir, f.paths.MediaDir} {
		if pathInside(target, protected) {
			return "", fmt.Errorf("禁止更新数据目录: %s", rel)
		}
	}
	return target, nil
}

func applyUpdateEntry(ctx context.Context, entry *zip.File, target string, item UpdateManifestFile, expectedVersion string) error {
	if entry == nil {
		return errors.New("更新文件不存在")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	rc, err := entry.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	tmp := target + ".flowpan-update-" + fmt.Sprint(os.Getpid())
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, fileModeForUpdate(target, entry))
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, rc)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := verifyFileSHA256(tmp, item.SHA256); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if isExecutableTarget(target) {
		if err := smokeTestUpdateBinary(ctx, tmp, expectedVersion); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func smokeTestUpdateBinary(ctx context.Context, filename string, expectedVersion string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, filename, "version", "--json").CombinedOutput()
	if err != nil {
		return fmt.Errorf("新二进制自检失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	var info version.Info
	if err := json.Unmarshal(bytes.TrimSpace(out), &info); err != nil {
		return fmt.Errorf("新二进制版本输出异常: %w", err)
	}
	if strings.TrimSpace(info.Version) == "" {
		return errors.New("新二进制版本为空")
	}
	if info.Version != expectedVersion {
		return fmt.Errorf("新二进制版本不匹配: manifest=%s binary=%s", expectedVersion, info.Version)
	}
	out, err = exec.CommandContext(ctx, filename, "doctor-sqlite").CombinedOutput()
	if err != nil {
		return fmt.Errorf("new binary sqlite selfcheck failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func backupUpdateTarget(target string, backupDir string, rel string) (updateBackup, error) {
	backup := updateBackup{target: target, backup: filepath.Join(backupDir, filepath.FromSlash(rel))}
	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return backup, nil
	}
	if err != nil {
		return backup, err
	}
	if info.IsDir() {
		return backup, fmt.Errorf("更新目标是目录: %s", target)
	}
	backup.existed = true
	if err := os.MkdirAll(filepath.Dir(backup.backup), 0o755); err != nil {
		return backup, err
	}
	return backup, copyFile(target, backup.backup, info.Mode())
}

func restoreUpdateBackups(backups []updateBackup) error {
	var first error
	for i := len(backups) - 1; i >= 0; i-- {
		item := backups[i]
		if item.existed {
			info, err := os.Stat(item.backup)
			if err != nil {
				if first == nil {
					first = err
				}
				continue
			}
			if err := copyFile(item.backup, item.target, info.Mode()); err != nil && first == nil {
				first = err
			}
			continue
		}
		if err := os.Remove(item.target); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	return first
}

func writeUpdateRollbackMarker(configDir string, backupDir string) error {
	marker := filepath.Join(configDir, "updates", "last_backup.txt")
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		return err
	}
	return os.WriteFile(marker, []byte(backupDir), 0o644)
}

func zipFileSHA256(file *zip.File) (string, error) {
	rc, err := file.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyFileSHA256(filename string, expected string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), strings.TrimSpace(expected)) {
		return fmt.Errorf("写入后校验失败: %s", filepath.Base(filename))
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func cleanUpdatePath(value string) string {
	return path.Clean(strings.TrimPrefix(strings.ReplaceAll(value, "\\", "/"), "/"))
}

func safeUpdateName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "unknown"
	}
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_")
	return replacer.Replace(value)
}

func pathInside(target, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	dirAbs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dirAbs, targetAbs)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}

func fileModeForUpdate(target string, entry *zip.File) os.FileMode {
	mode := entry.FileInfo().Mode()
	if mode == 0 {
		mode = 0o644
	}
	if isExecutableTarget(target) {
		return 0o755
	}
	return mode.Perm()
}

func isExecutableTarget(target string) bool {
	base := strings.ToLower(filepath.Base(target))
	return base == "flowpan" || base == "flowpan.exe"
}

func runningInDocker() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	data, err := os.ReadFile("/proc/1/cgroup")
	if err != nil {
		return false
	}
	text := string(data)
	return strings.Contains(text, "docker") || strings.Contains(text, "containerd") || strings.Contains(text, "kubepods")
}
