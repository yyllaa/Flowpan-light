package wopan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	SpacePersonal = "0"
	SpaceFamily   = "1"
)

type Entry struct {
	ID          string `json:"id"`
	FID         string `json:"fid"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	IsDir       bool   `json:"is_dir"`
	ModTime     string `json:"modified"`
	FileVersion string `json:"file_version,omitempty"`
	SpaceType   string `json:"space_type,omitempty"`
}

type Storage struct {
	UsedSpace int64 `json:"used_space"`
	AllSpace  int64 `json:"all_space"`
}

// List 列出目录；自动翻页，避免 >100 项漏文件
func (c *Client) List(ctx context.Context, spaceType, dirID, familyID string) ([]Entry, error) {
	const size = 500
	out := []Entry{}
	for page := 0; page < 1000; page++ {
		params := map[string]any{
			"spaceType":         spaceType,
			"parentDirectoryId": dirID,
			"pageNum":           page,
			"pageSize":          size,
			"sortRule":          "0",
		}
		if familyID != "" && spaceType == SpaceFamily {
			params["familyId"] = familyID
		}
		if dn := c.DeviceNo(); dn != "" {
			params["deviceNo"] = dn
		}
		data, err := c.dispatcher(ctx, "wohome", "QueryAllFiles", params, true)
		if err != nil {
			return nil, err
		}
		var r struct {
			Files []struct {
				ID          string `json:"id"`
				FID         string `json:"fid"`
				Name        string `json:"name"`
				Type        int    `json:"type"`
				Size        int64  `json:"size"`
				CreateTime  string `json:"createTime"`
				UpdateTime  string `json:"updateTime"`
				FileVersion any    `json:"fileVersion"`
				SpaceType   any    `json:"spaceType"`
			} `json:"files"`
		}
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, fmt.Errorf("wopan: 目录响应解析失败: %w", err)
		}
		for _, f := range r.Files {
			mod := f.UpdateTime
			if mod == "" {
				mod = f.CreateTime
			}
			out = append(out, Entry{
				ID: f.ID, FID: f.FID, Name: f.Name, Size: f.Size,
				IsDir: f.Type == 0, ModTime: mod, FileVersion: toString(f.FileVersion),
				SpaceType: toString(f.SpaceType),
			})
		}
		if len(r.Files) < size {
			break
		}
	}
	return out, nil
}

// explainOp 把服务端那几句没营养的错误（9999/500/1000）翻成能照着改的提示。
// 触发场景（实测）：把目录 id 当文件传、is_dir 传错、fid 为空或没 URL 编码。
func explainOp(op string, err error) error {
	var ae *APIError
	if errors.As(err, &ae) {
		var message string
		switch ae.Code {
		case "500010006":
			message = fmt.Sprintf("wopan: %s失败：文件被占用（服务端异步任务未完成），请稍后重试", op)
		case "9999":
			message = fmt.Sprintf("wopan: %s失败（9999 系统异常）—— 常见原因：写操作太频繁被限流（放慢重试）；或 id 类型不匹配", op)
		case "500", "1000":
			message = fmt.Sprintf("wopan: %s失败（%s %s）—— 常见原因：id 类型不匹配（目录 id 当文件用 / is_dir 传错）、fid 为空或未 URL 编码",
				op, ae.Code, ae.Desc)
		}
		if message != "" {
			return &APIError{Code: ae.Code, Desc: ae.Desc, message: message}
		}
	}
	return err
}

// DownloadURL 取直链（保持服务端原样，不改写域名）
func (c *Client) DownloadURL(ctx context.Context, fid, spaceType string) (string, error) {
	if fid == "" {
		return "", errors.New("wopan: fid 为空（目录没有 fid；列表里的 fid 可能为空，请用文件项）")
	}
	if spaceType == "" {
		spaceType = SpacePersonal
	}
	data, err := c.dispatcher(ctx, "wohome", "GetDownloadUrlV2", map[string]any{
		"type": "1", "fidList": []string{fid}, "spaceType": spaceType,
	}, true)
	if err != nil {
		return "", err
	}
	var r struct {
		List []struct {
			DownloadURL string `json:"downloadUrl"`
			URL         string `json:"url"`
		} `json:"list"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return "", fmt.Errorf("wopan: 下载链接响应解析失败: %w", err)
	}
	if len(r.List) == 0 {
		return "", errors.New("wopan: 响应里没有下载链接")
	}
	if r.List[0].DownloadURL != "" {
		return r.List[0].DownloadURL, nil
	}
	return r.List[0].URL, nil
}

// Mkdir 创建目录，返回新目录 id（"130007" = 已存在，也视为成功）
func (c *Client) Mkdir(ctx context.Context, spaceType, parentID, name, familyID string) (string, error) {
	if spaceType == "" {
		spaceType = SpacePersonal
	}
	params := map[string]any{
		"spaceType":         spaceType,
		"parentDirectoryId": parentID,
		"directoryName":     name,
		"clientType":        1,
	}
	if familyID != "" {
		params["familyId"] = familyID
	}
	if dn := c.DeviceNo(); dn != "" {
		params["deviceNo"] = dn
	}
	if err := c.throttleWrite(ctx); err != nil {
		return "", err
	}
	data, err := c.dispatcher(ctx, "wohome", "CreateDirectory", params, true)
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && (ae.Code == "130007" || ae.Code == "200") {
			// 目录已存在：调用方需要 id，回查父目录拿同名目录
			if list, lerr := c.List(ctx, spaceType, parentID, familyID); lerr == nil {
				for _, e := range list {
					if e.IsDir && e.Name == name {
						return e.ID, nil
					}
				}
			}
			return "", errors.New("wopan: 同名目录未确认，请检查远端")
		}
		// An unknown receipt must not replay a write or report success.
		return "", explainOp("创建目录", err)
	}
	var r struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(data, &r) != nil || r.ID == "" {
		return "", errors.New("wopan: 创建目录未返回标识，请检查远端")
	}
	return r.ID, nil
}

const renameOperation = "RenameFileOrDirectory"

// ErrRenameUnconfirmed 仅用于已返回成功码、但缺少有效版本的改名，调用方应回查原对象。
var ErrRenameUnconfirmed = errors.New("联通云盘已受理重命名，尚未确认新名称，请刷新目录核对")

// Rename 重命名；isDir 决定服务端的 type（目录 0 / 文件 1）。
// fileVersion 仅对文件生效（客户端 `2==target_type && (h.fileVersion=p)`），冲突/覆盖时服务端会校它；
// 返回新版本号（客户端重命名后用 DATA 里的新 version 更新本地缓存）。
func (c *Client) Rename(ctx context.Context, spaceType, id, name string, isDir bool, fileType, familyID, fileVersion string) (string, error) {
	if spaceType == "" {
		spaceType = SpacePersonal
	}
	t := 1
	if isDir {
		t = 0
	}
	params := map[string]any{
		"spaceType":  spaceType,
		"type":       t,
		"id":         id,
		"name":       name,
		"clientType": 1,
	}
	if fileType != "" {
		params["fileType"] = fileType
	}
	if familyID != "" {
		params["familyId"] = familyID
	}
	if !isDir && fileVersion != "" {
		params["fileVersion"] = fileVersion
	}
	if dn := c.DeviceNo(); dn != "" {
		params["deviceNo"] = dn
	}
	if err := c.throttleWrite(ctx); err != nil {
		return "", err
	}
	data, err := c.dispatcher(ctx, "wohome", renameOperation, params, true)
	if err != nil {
		return "", explainOp("重命名", err)
	}
	debugRaw("rename", data)
	// 数字和带引号的数字均可作为版本。空对象、布尔值等不能作为改名证明。
	var version json.Number
	if json.Unmarshal(data, &version) != nil {
		var obj struct {
			FileVersion json.Number `json:"fileVersion"`
			Version     json.Number `json:"version"`
		}
		if json.Unmarshal(data, &obj) != nil {
			return "", ErrRenameUnconfirmed
		}
		version = obj.FileVersion
		if version == "" {
			version = obj.Version
		}
	}
	if _, err := strconv.ParseUint(version.String(), 10, 64); err != nil {
		return "", ErrRenameUnconfirmed
	}
	return version.String(), nil
}

// BatchTask 删除/移动/复制统一走 /wohome/pass/file/batch/createTask
type batchReq struct {
	TaskType           string   `json:"taskType"`
	SourceSpaceType    string   `json:"sourceSpaceType"`
	TargetSpaceType    string   `json:"targetSpaceType,omitempty"`
	SourceFileIds      []string `json:"sourceFileIds"`
	SourceDirectoryIds []string `json:"sourceDirectoryIds"`
	TargetDirectoryID  string   `json:"targetDirectoryId,omitempty"`
	TargetFamilyID     string   `json:"targetFamilyId,omitempty"`
	SourceFamilyID     string   `json:"sourceFamilyId,omitempty"`
	DeviceNo           string   `json:"deviceNo,omitempty"`
	NotEmptyDir        *int     `json:"notEmptyDir,omitempty"`
	FileVersion        string   `json:"fileVersion,omitempty"` // 仅文件、仅移动时带
}

func (c *Client) batch(ctx context.Context, req batchReq) error {
	if req.SourceFileIds == nil {
		req.SourceFileIds = []string{}
	}
	if req.SourceDirectoryIds == nil {
		req.SourceDirectoryIds = []string{}
	}
	req.DeviceNo = c.DeviceNo()

	// 刚上传/移动完的文件会被服务端异步任务短暂占用，删除时回 500010006。
	// 客户端也是重试的（3s*5^n），这里用 4 次小退避，够覆盖实测的占用窗口。
	delay := 300 * time.Millisecond
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if e := c.throttleWrite(ctx); e != nil {
			return e
		}
		data, err := c.restJSON(ctx, http.MethodPost, "/wohome/pass/file/batch/createTask", req, true)
		if err != nil {
			lastErr = err
			var ae *APIError
			if errors.As(err, &ae) && ae.Code == "500010006" {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(delay):
				}
				delay *= 2
				continue
			}
			return err
		}
		var r struct {
			Success     *bool  `json:"success"`
			Finish      *bool  `json:"finish"`
			TaskID      string `json:"taskId"`
			FailMessage string `json:"failMessage"`
		}
		if json.Unmarshal(data, &r) != nil || r.Success == nil || r.Finish == nil {
			return errors.New("联通云盘写入回执未确认，请检查远端后重试")
		}
		if !*r.Success {
			if r.FailMessage == "" {
				r.FailMessage = "服务端返回 success=false"
			}
			return errors.New("wopan: " + r.FailMessage)
		}
		if !*r.Finish {
			message := "联通云盘写入任务尚未完成，请稍后检查远端"
			if r.TaskID != "" {
				message += "（任务 " + r.TaskID + "）"
			}
			return errors.New("wopan: " + message)
		}
		return nil
	}
	var ae *APIError
	if errors.As(lastErr, &ae) && ae.Code == "500010006" {
		return &APIError{Code: ae.Code, Desc: ae.Desc, message: "wopan: 文件被占用（服务端异步任务未完成），已重试 4 次仍失败，请稍后再试"}
	}
	if errors.As(lastErr, &ae) && ae.Code == "9999" {
		return &APIError{Code: ae.Code, Desc: ae.Desc, message: "wopan: 服务端系统异常（9999），多次重试仍失败 —— 大概率是写操作太频繁触发限流，请放慢或稍后再试"}
	}
	return lastErr
}

// Move 移动文件/目录；单文件移动时带 fileVersion（与客户端一致，服务端靠它判冲突）
func (c *Client) Move(ctx context.Context, spaceType string, fileIDs, dirIDs []string, targetDirID, sourceFamilyID, targetFamilyID, fileVersion string) error {
	if spaceType == "" {
		spaceType = SpacePersonal
	}
	req := batchReq{
		TaskType: "MOVE", SourceSpaceType: spaceType, TargetSpaceType: spaceType,
		SourceFileIds: fileIDs, SourceDirectoryIds: dirIDs,
		TargetDirectoryID: targetDirID, SourceFamilyID: sourceFamilyID, TargetFamilyID: targetFamilyID,
	}
	if len(fileIDs) == 1 && len(dirIDs) == 0 && fileVersion != "" {
		req.FileVersion = fileVersion
	}
	return explainOp("移动", c.batch(ctx, req))
}

func (c *Client) Copy(ctx context.Context, spaceType string, fileIDs, dirIDs []string, targetDirID, sourceFamilyID, targetFamilyID string) error {
	if spaceType == "" {
		spaceType = SpacePersonal
	}
	return explainOp("复制", c.batch(ctx, batchReq{
		TaskType: "COPY", SourceSpaceType: spaceType, TargetSpaceType: spaceType,
		SourceFileIds: fileIDs, SourceDirectoryIds: dirIDs,
		TargetDirectoryID: targetDirID, SourceFamilyID: sourceFamilyID, TargetFamilyID: targetFamilyID,
	}))
}

// Delete 删除（进回收站）。目录非空时服务端直接拒（5056），所以先递归清子项再删目录。
func (c *Client) Delete(ctx context.Context, spaceType string, fileIDs, dirIDs []string) error {
	if spaceType == "" {
		spaceType = SpacePersonal
	}
	if len(fileIDs) > 0 {
		if err := c.batch(ctx, batchReq{TaskType: "DELETE", SourceSpaceType: spaceType, SourceFileIds: fileIDs}); err != nil {
			return explainOp("删除文件", err)
		}
	}
	for _, d := range dirIDs {
		if err := c.deleteDirTree(ctx, spaceType, d, 0); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) deleteDirTree(ctx context.Context, spaceType, dirID string, depth int) error {
	if depth > 32 {
		return errors.New("wopan: 目录层数过深，放弃递归删除")
	}
	entries, err := c.List(ctx, spaceType, dirID, "")
	if err != nil {
		return err
	}
	var files, subs []string
	for _, e := range entries {
		if e.IsDir {
			subs = append(subs, e.ID)
		} else {
			files = append(files, e.ID)
		}
	}
	if len(files) > 0 {
		if err := c.batch(ctx, batchReq{TaskType: "DELETE", SourceSpaceType: spaceType, SourceFileIds: files}); err != nil {
			return err
		}
	}
	for _, sd := range subs {
		if err := c.deleteDirTree(ctx, spaceType, sd, depth+1); err != nil {
			return err
		}
	}
	// 服务端删的是异步任务，父目录必须等子项真正没了才能删
	if len(entries) > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return c.batch(ctx, batchReq{TaskType: "DELETE", SourceSpaceType: spaceType, SourceDirectoryIds: []string{dirID}})
}

// Storage 容量：POST /api/bff/member/info/card/storage（该接口未登录返回 10002404，已统一在 restJSON 里续期）
func (c *Client) Storage(ctx context.Context) (Storage, error) {
	const path = "/api/bff/member/info/card/storage"
	data, err := c.restJSON(ctx, http.MethodPost, path, map[string]any{}, true)
	if err != nil {
		if errors.Is(err, ErrNeedLogin) { // 别用 GET 回退把鉴权错误盖成 500
			return Storage{}, err
		}
		data, err = c.restJSON(ctx, http.MethodGet, path, nil, true)
	}
	if err != nil {
		return Storage{}, err
	}
	var r struct {
		UsedSpace any `json:"usedSpace"`
		AllSpace  any `json:"allSpace"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return Storage{}, fmt.Errorf("wopan: 容量响应解析失败: %w", err)
	}
	return Storage{UsedSpace: toInt(r.UsedSpace), AllSpace: toInt(r.AllSpace)}, nil
}

// debugRaw 仅在 WOPAN_DEBUG=1 时打印服务端原始返回，便于校对字段名
func debugRaw(tag string, b []byte) {
	if os.Getenv("WOPAN_DEBUG") != "1" {
		return
	}
	s := string(b)
	if len(s) > 700 {
		s = s[:700] + "…"
	}
	log.Printf("[wopan] raw(%s): %s", tag, s)
}

// parseFiles 解析文件列表；注意两种通道字段不统一（dispatcher 给 size 数字，pc 给 fileSize 字符串）
func (c *Client) parseFiles(raw json.RawMessage) ([]Entry, bool, error) {
	var r struct {
		Files []struct {
			ID          string          `json:"id"`
			FID         string          `json:"fid"`
			Name        string          `json:"name"`
			FileName    string          `json:"fileName"`
			Type        int             `json:"type"`
			Size        json.RawMessage `json:"size"`
			FileSize    json.RawMessage `json:"fileSize"`
			CreateTime  string          `json:"createTime"`
			UpdateTime  string          `json:"updateTime"`
			FileVersion any             `json:"fileVersion"`
			SpaceType   any             `json:"spaceType"`
		} `json:"files"`
		HasNext bool `json:"hasNext"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, false, fmt.Errorf("wopan: 文件列表解析失败: %w", err)
	}
	out := make([]Entry, 0, len(r.Files))
	for _, f := range r.Files {
		mod := f.UpdateTime
		if mod == "" {
			mod = f.CreateTime
		}
		name := f.Name
		if name == "" {
			name = f.FileName
		}
		size := listedFileSize(f.Size, f.FileSize)
		if f.Type == 0 && size < 0 {
			size = 0
		}
		out = append(out, Entry{
			ID: f.ID, FID: f.FID, Name: name, Size: size,
			IsDir: f.Type == 0, ModTime: mod,
			FileVersion: toString(f.FileVersion), SpaceType: toString(f.SpaceType),
		})
	}
	return out, r.HasNext, nil
}

// Dispatcher and PC responses use different fields and numeric encodings.
func listedFileSize(primary, fallback json.RawMessage) int64 {
	for _, value := range []json.RawMessage{primary, fallback} {
		raw := strings.Trim(strings.TrimSpace(string(value)), `"`)
		if size, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && size >= 0 {
			return size
		}
	}
	return -1
}

// fileTypeOf 按扩展名映射客户端的 0~5：0 其它/未知、1 图片、2 视频、3 音频、4 文档、5 xmind/other。
// ponytail: 未识别的扩展名一律归 0（客户端的分类表更细），误差只影响相册/视频分类展示。
func fileTypeOf(name string) string {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")) {
	case "jpg", "jpeg", "png", "gif", "bmp", "webp", "heic", "heif", "svg", "ico", "tif", "tiff", "raw":
		return "1"
	case "mp4", "mkv", "avi", "mov", "flv", "wmv", "mpeg", "mpg", "webm", "m4v", "3gp", "ts", "rmvb":
		return "2"
	case "mp3", "wav", "flac", "aac", "ogg", "m4a", "wma", "ape", "opus":
		return "3"
	case "doc", "docx", "xls", "xlsx", "ppt", "pptx", "pdf", "txt", "md", "rtf", "csv", "log", "json", "xml", "html", "htm", "epub":
		return "4"
	case "xmind":
		return "5"
	}
	return "0"
}

func toString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		return t.String()
	default:
		return fmt.Sprint(t)
	}
}

func toInt(v any) int64 {
	switch t := v.(type) {
	case nil:
		return 0
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	case json.Number:
		n, _ := t.Int64()
		return n
	default:
		return 0
	}
}
