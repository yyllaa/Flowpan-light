package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"flowpan/app/pluginapi"
	"flowpan/plugins/storage/wopan/internal/wopan"
)

// 联通 upload2C 的客户端协议固定使用 8 MiB 分片。更大的分片在部分
// 区域节点会直接返回 HTTP 500，且没有可用的业务回执。
const chunkSize int64 = 8 << 20

// 0.2.12 and earlier used 16 MiB parts. Checkpoints created by those
// versions must keep using their original boundaries after the plugin is
// reinstalled, otherwise the next request would point at the wrong offset.
const legacyChunkSize int64 = 16 << 20

type uploadState struct {
	Phase     string `json:"phase"`
	Batch     string `json:"batch"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Parent    string `json:"parent"`
	Size      int64  `json:"size"`
	Part      int64  `json:"part"`
	Total     int64  `json:"total"`
	Info      string `json:"info,omitempty"`
	Access    string `json:"access,omitempty"`
	FID       string `json:"fid,omitempty"`
	SHA256    string `json:"sha256"`
	ChunkSize int64  `json:"chunk_size,omitempty"`
}

func (s *uploadState) normalizeChunkSize(size int64) error {
	if size <= 0 {
		return errors.New("联通云盘上传检查点无效")
	}
	if s.ChunkSize == 0 {
		currentTotal := (size-1)/chunkSize + 1
		legacyTotal := (size-1)/legacyChunkSize + 1
		switch {
		case s.Total == currentTotal:
			s.ChunkSize = chunkSize
		case s.Total == legacyTotal:
			s.ChunkSize = legacyChunkSize
		default:
			return errors.New("联通云盘上传检查点无效")
		}
	}
	if (s.ChunkSize != chunkSize && s.ChunkSize != legacyChunkSize) || s.Total != (size-1)/s.ChunkSize+1 {
		return errors.New("联通云盘上传检查点无效")
	}
	return nil
}

func (s uploadState) partSize() int64 {
	if s.ChunkSize > 0 {
		return s.ChunkSize
	}
	return chunkSize
}

func (a *adapter) upload(ctx context.Context, p pluginapi.StorageParams) (pluginapi.StorageUploadStep, error) {
	var empty pluginapi.StorageUploadStep
	if err := validName(p.Name); err != nil {
		return empty, err
	}
	parent, err := decodeRef(p.ParentID)
	if err != nil || !parent.Dir {
		return empty, errors.New("请选择联通云盘目录")
	}
	in := p.Upload
	if in == nil || in.Size <= 0 {
		return empty, errors.New("联通云盘不支持上传空文件")
	}
	if in.VerifyOnly && len(in.Checkpoint) == 0 {
		return empty, errors.New("联通云盘上传核验检查点无效")
	}
	var s uploadState
	if len(in.Checkpoint) > 0 {
		if json.Unmarshal(in.Checkpoint, &s) != nil || s.ID == "" || s.Name != p.Name || s.Size != in.Size || s.Parent != parent.ID || s.SHA256 == "" || s.normalizeChunkSize(in.Size) != nil {
			return empty, errors.New("联通云盘上传检查点无效")
		}
		if s.Phase == "verify" {
			digest, err := hex.DecodeString(s.SHA256)
			if err != nil || len(digest) != 32 || in.Response != nil || strings.TrimSpace(s.FID) == "" || s.FID == "0" || (s.Part != 0 && s.Part != s.Total) {
				return empty, errors.New("联通云盘上传检查点无效")
			}
			for _, hash := range in.Hashes {
				if strings.EqualFold(hash.Algorithm, "sha256") && !strings.EqualFold(hash.Value, s.SHA256) {
					return empty, errors.New("联通云盘上传核验检查点无效")
				}
			}
			if in.DeferConfirmation && !in.VerifyOnly {
				return empty, &uploadConfirmationError{}
			}
			return a.confirmUpload(ctx, parent, s)
		}
		if in.VerifyOnly {
			return empty, errors.New("联通云盘上传核验检查点无效")
		}
		if s.FID != "" || (s.Phase != "quick" && s.Phase != "part") {
			return empty, errors.New("联通云盘上传检查点无效")
		}
		if s.Phase == "quick" {
			if in.Resuming || in.Response != nil {
				return empty, errors.New("联通云盘秒传回执未确认，请检查远端后重新创建上传任务")
			}
			if err = waitWrite(ctx); err != nil {
				return empty, err
			}
			fid, hit, err := a.client.QuickTransfer(ctx, s.SHA256, s.Name, s.Parent, s.Size, s.Batch)
			if errors.Is(err, wopan.ErrQuickDeclined) {
				if err := a.checkDeclinedTarget(ctx, s); err != nil {
					return empty, err
				}
			} else if err != nil {
				return empty, err
			}
			if hit {
				return saveUploadReceipt(s, fid)
			}
			s.Info, err = a.client.UploadInfo(s.Name, s.Parent, s.Batch, s.Size)
			if err != nil {
				return empty, err
			}
			s.Access, _ = a.client.Tokens()
			s.Part = 1
			s.Phase = "part"
			return uploadPlan(s), nil
		}
		if s.Part < 1 || s.Part > s.Total || s.Info == "" || len(s.Access) < 16 {
			return empty, errors.New("联通云盘上传检查点无效")
		}
		// The supplied protocol has no list-parts endpoint. Never resend a part whose
		// receipt was lost, especially the final chunk which creates the remote file.
		if in.Response == nil {
			return empty, errors.New("联通云盘上传回执未确认，请检查远端后重新创建上传任务")
		}
		var response struct {
			Code string `json:"code"`
			Data struct {
				FID string `json:"fid"`
			} `json:"data"`
		}
		parsed := json.Unmarshal([]byte(in.Response.Body), &response) == nil
		if in.Response.Status != 200 || !parsed || response.Code != "0000" {
			failure := &pluginapi.StorageError{Message: "联通云盘上传分片未确认，请检查远端"}
			if in.Response.Status != 200 {
				failure.Status = in.Response.Status
			}
			if parsed && response.Code != "0000" {
				failure.Code = response.Code
				if failure.Validate() != nil {
					failure.Code = ""
				}
			}
			return empty, failure
		}
		if s.Part == s.Total {
			if response.Data.FID == "" {
				return empty, errors.New("联通云盘上传结束未返回文件标识，请检查远端")
			}
			return saveUploadReceipt(s, response.Data.FID)
		}
		s.Part++
	} else {
		if in.Response != nil {
			return empty, errors.New("联通云盘上传回执缺少检查点")
		}
		sha := ""
		for _, h := range in.Hashes {
			if strings.EqualFold(h.Algorithm, "sha256") {
				sha = strings.ToLower(h.Value)
			}
		}
		if sha == "" {
			return pluginapi.StorageUploadStep{HashAlgorithm: "sha256"}, nil
		}
		digest, err := hex.DecodeString(sha)
		if err != nil || len(digest) != 32 {
			return empty, errors.New("联通云盘上传 SHA256 无效")
		}
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return empty, err
		}
		batch := time.Now().In(time.FixedZone("UTC+8", 8*3600)).Format("20060102150405")
		s = uploadState{Phase: "quick", Batch: batch, ID: fmt.Sprintf("%d_%s", time.Now().UnixMilli(), hex.EncodeToString(nonce[:])), Name: p.Name, Parent: parent.ID, Size: in.Size, Total: (in.Size-1)/chunkSize + 1, ChunkSize: chunkSize, SHA256: sha}
		checkpoint, _ := json.Marshal(s)
		return pluginapi.StorageUploadStep{SaveCheckpoint: true, Checkpoint: checkpoint}, nil
	}
	return uploadPlan(s), nil
}

// A 1009 alone does not prove that the quick transfer created nothing.
// Require two complete, stable listings before planning the first part.
func (a *adapter) checkDeclinedTarget(ctx context.Context, s uploadState) error {
	const pageSize = 500
	var previous map[string]string
	for pass := 0; pass < 2; pass++ {
		if pass > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		seen := make(map[string]string)
		for page := 0; ; page++ {
			if page >= 1000 {
				return &pluginapi.StorageError{Code: "1009", Message: "联通云盘目录分页超过上限，未上传"}
			}
			items, more, err := a.client.ListPageForUpload(ctx, s.Parent, page, pageSize, sortRule("name", true))
			if err != nil {
				return &uploadDirectoryError{cause: err, message: "联通云盘秒传返回 1009，目标目录核验失败，未上传"}
			}
			if len(items) > pageSize || more && len(items) == 0 {
				return &pluginapi.StorageError{Code: "1009", Message: "联通云盘目录返回不完整，未上传"}
			}
			for _, item := range items {
				if strings.EqualFold(item.Name, s.Name) {
					return &pluginapi.StorageError{Code: "1009", Message: "联通云盘秒传返回 1009，目标存在同名项目，未重复上传"}
				}
				if item.ID == "" || item.ID == "0" || item.Name == "" || seen[item.ID] != "" ||
					(previous != nil && previous[item.ID] != item.Name) {
					return &pluginapi.StorageError{Code: "1009", Message: "联通云盘目录异常或已变化，未上传"}
				}
				seen[item.ID] = item.Name
			}
			if !more {
				break
			}
		}
		if previous != nil && len(previous) != len(seen) {
			return &pluginapi.StorageError{Code: "1009", Message: "联通云盘目录异常或已变化，未上传"}
		}
		previous = seen
	}
	return ctx.Err()
}

func uploadPlan(s uploadState) pluginapi.StorageUploadStep {
	partSize := s.partSize()
	offset := (s.Part - 1) * partSize
	length := partSize
	if length > s.Size-offset {
		length = s.Size - offset
	}
	// The desktop client sends the literal string "undefined" for personal
	// space. An empty psToken is accepted by fixtures but rejected by some
	// upload nodes as a malformed private-space token.
	fields := []pluginapi.StorageFormField{{Name: "accessToken", Value: s.Access}, {Name: "uniqueId", Value: s.ID}, {Name: "psToken", Value: "undefined"}, {Name: "fileName", Value: s.Name}, {Name: "fileSize", Value: strconv.FormatInt(s.Size, 10)}, {Name: "totalPart", Value: strconv.FormatInt(s.Total, 10)}, {Name: "partSize", Value: strconv.FormatInt(length, 10)}, {Name: "partIndex", Value: strconv.FormatInt(s.Part, 10)}, {Name: "channel", Value: "wocloud"}, {Name: "directoryId", Value: s.Parent}, {Name: "fileInfo", Value: s.Info}}
	checkpoint, _ := json.Marshal(s)
	return pluginapi.StorageUploadStep{Checkpoint: checkpoint, Request: &pluginapi.StorageHTTPRequest{URL: wopan.DefaultUploadHost + "/openapi/client/upload2C", Method: "POST", Offset: offset, Length: length, Headers: map[string]string{"User-Agent": wopan.DefaultUserAgent, "Origin": "https://pan.wo.cn", "Referer": "https://pan.wo.cn/", "Access-Token": s.Access, "X-YP-Access-Token": s.Access}, Multipart: &pluginapi.StorageMultipart{FileField: "file", FileName: s.Name, Fields: fields}}}
}

// Save the receipt before reading the directory. A resumed verification must
// never issue another quick transfer or send the last part again.
func saveUploadReceipt(s uploadState, fid string) (pluginapi.StorageUploadStep, error) {
	s.Phase, s.FID = "verify", fid
	s.Access, s.Info = "", ""
	checkpoint, err := json.Marshal(s)
	return pluginapi.StorageUploadStep{SaveCheckpoint: true, VerifyOnly: true, Checkpoint: checkpoint}, err
}

const uploadPendingMessage = "联通云盘已接收文件，目录尚未确认，请检查远端，勿重复上传"

type uploadConfirmationError struct {
	cause  error
	status int
}

func (e *uploadConfirmationError) Error() string { return uploadPendingMessage }
func (e *uploadConfirmationError) Unwrap() error { return e.cause }
func (e *uploadConfirmationError) BusinessCode() string {
	return pluginapi.StorageErrorCodeUploadConfirmationPending
}
func (e *uploadConfirmationError) HTTPStatus() int { return e.status }

// Retain provider status and business code without including the HTTP body.
type uploadDirectoryError struct {
	cause   error
	message string
}

func (e *uploadDirectoryError) Error() string { return e.message }
func (e *uploadDirectoryError) Unwrap() error { return e.cause }

func (a *adapter) confirmUpload(ctx context.Context, parent objectRef, s uploadState) (pluginapi.StorageUploadStep, error) {
	match := func(e wopan.Entry) bool {
		return !e.IsDir && e.ID != "" && e.ID != "0" && (e.FID == s.FID || e.ID == s.FID) && e.Name == s.Name && e.Size == s.Size
	}
	// Check the newest entries first. During propagation only re-read page one,
	// with a final full lookup in case the file has an older timestamp.
	delays := []time.Duration{0, 250 * time.Millisecond, 750 * time.Millisecond, time.Second}
	for attempt, delay := range delays {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return pluginapi.StorageUploadStep{}, ctx.Err()
			case <-time.After(delay):
			}
		}
		firstOnly := attempt > 0 && attempt < len(delays)-1
		e, err := a.findOrdered(ctx, parent.ID, match, sortRule("mtime", false), firstOnly)
		if err == nil {
			result := entry(e, parent)
			for _, hash := range result.Hashes {
				if hash.Algorithm == "sha256" && !strings.EqualFold(hash.Value, s.SHA256) {
					return pluginapi.StorageUploadStep{}, errors.New("联通云盘目标文件 SHA256 与上传文件不一致")
				}
			}
			return pluginapi.StorageUploadStep{Entry: &result, Reused: s.Part == 0}, nil
		}
		if !errors.Is(err, errEntryNotFound) {
			statusCode := 0
			var status interface{ HTTPStatus() int }
			if errors.As(err, &status) {
				statusCode = status.HTTPStatus()
			}
			return pluginapi.StorageUploadStep{}, &uploadConfirmationError{cause: err, status: statusCode}
		}
	}
	return pluginapi.StorageUploadStep{}, &pluginapi.StorageError{Code: pluginapi.StorageErrorCodeUploadConfirmationPending, Message: uploadPendingMessage}
}
