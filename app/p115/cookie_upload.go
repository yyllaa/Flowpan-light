package p115

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	cookieUploadResumeURL                = "https://uplb.115.com/3.0/resumeupload.php"
	cookieUploadTokenURL                 = "https://uplb.115.com/3.0/gettoken.php"
	cookieUploadDefaultPartSize    int64 = 10 * 1024 * 1024
	cookieUploadMinPartSize        int64 = 100 * 1024
	cookieUploadDefaultEndpoint          = "http://oss-cn-shenzhen.aliyuncs.com"
	cookieUploadTokenFallbackTTL         = 5 * time.Minute
	cookieUploadTokenRefreshWindow       = time.Minute
)

// CookieUploadOptions describes a local-file upload through 115 Cookie upload
// flow. It first tries hash-based rapid upload; when not reused it falls back
// to OSS multipart upload.
type CookieUploadOptions struct {
	LocalPath string
	Name      string
	TargetCID int64
	SHA1      string
	Size      int64
	PartSize  int64

	// UploadID/Callback/Pickcode are used by resumable multipart upload. Save
	// the state emitted by State after a failed/interrupted upload, then pass it
	// back to resume.
	UploadID string
	Callback map[string]string
	Pickcode string

	Progress func(uploaded int64, total int64)
	State    func(CookieUploadState)
}

type CookieUploadState struct {
	Name      string            `json:"name"`
	Size      int64             `json:"size"`
	SHA1      string            `json:"sha1"`
	TargetCID int64             `json:"target_cid"`
	Pickcode  string            `json:"pickcode,omitempty"`
	Bucket    string            `json:"bucket,omitempty"`
	Object    string            `json:"object,omitempty"`
	UploadURL string            `json:"upload_url,omitempty"`
	UploadID  string            `json:"upload_id,omitempty"`
	Callback  map[string]string `json:"callback,omitempty"`
	Uploaded  int64             `json:"uploaded"`
}

type CookieUploadResult struct {
	Reused   bool           `json:"reused"`
	FileID   int64          `json:"file_id,omitempty"`
	Pickcode string         `json:"pickcode,omitempty"`
	Name     string         `json:"name"`
	Size     int64          `json:"size"`
	SHA1     string         `json:"sha1"`
	UploadID string         `json:"upload_id,omitempty"`
	Uploaded int64          `json:"uploaded"`
	Response map[string]any `json:"response,omitempty"`
}

type CookieUploadResumeOptions struct {
	Pickcode string
	FileID   string
	Size     int64
	Target   string
	UserID   int64
	Callback map[string]string
}

type cookieUploadData struct {
	Bucket    string
	Object    string
	UploadURL string
	Callback  map[string]string
	Pickcode  string
}

type cookieOSSPart struct {
	PartNumber int
	ETag       string
	Size       int64
}

type cookieOSSListPartsResult struct {
	IsTruncated          bool
	NextPartNumberMarker int
	Parts                []cookieOSSPart
}

type cookieOSSHTTPError struct {
	Operation  string
	StatusCode int
	Code       string
	Message    string
	RequestID  string
	Detail     string
	Diagnostic string
}

func (e *cookieOSSHTTPError) Error() string {
	detail := strings.TrimSpace(e.Code)
	if message := strings.TrimSpace(e.Message); message != "" {
		if detail != "" {
			detail += ": "
		}
		detail += message
	}
	if requestID := strings.TrimSpace(e.RequestID); requestID != "" {
		if detail != "" {
			detail += " "
		}
		detail += "request_id=" + requestID
	}
	if detail == "" {
		detail = strings.TrimSpace(e.Detail)
	}
	if diagnostic := strings.TrimSpace(e.Diagnostic); diagnostic != "" {
		if detail != "" {
			detail += " "
		}
		detail += diagnostic
	}
	return fmt.Sprintf("OSS %s failed: HTTP %d: %s", e.Operation, e.StatusCode, detail)
}

// CookieUploadFile uploads a local file by Cookie-based 115 upload flow.
func (c *Client) CookieUploadFile(ctx context.Context, opts CookieUploadOptions) (CookieUploadResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	path := strings.TrimSpace(opts.LocalPath)
	if path == "" {
		return CookieUploadResult{}, errors.New("upload file path is required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return CookieUploadResult{}, err
	}
	if info.IsDir() {
		return CookieUploadResult{}, errors.New("upload path must be a file")
	}
	if opts.TargetCID < 0 {
		return CookieUploadResult{}, errors.New("upload target cid is required")
	}
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = filepath.Base(path)
	}
	size := opts.Size
	if size <= 0 {
		size = info.Size()
	}
	if size != info.Size() {
		return CookieUploadResult{}, fmt.Errorf("upload size mismatch: option=%d file=%d", size, info.Size())
	}
	sha := strings.ToUpper(strings.TrimSpace(opts.SHA1))
	if sha == "" {
		fullSHA, _, err := openUploadFileHashes(path, 128*1024*1024)
		if err != nil {
			return CookieUploadResult{}, fmt.Errorf("calculate upload hash: %w", err)
		}
		sha = fullSHA
	}
	if len(sha) != 40 {
		return CookieUploadResult{}, errors.New("upload file SHA1 is invalid")
	}

	data := cookieUploadData{
		Pickcode: strings.TrimSpace(opts.Pickcode),
		Callback: cloneStringMap(opts.Callback),
	}
	result := CookieUploadResult{Name: name, Size: size, SHA1: sha}
	if data.Pickcode == "" && len(data.Callback) == 0 {
		initResult, err := c.cookieUploadInit(ctx, path, name, size, sha, opts.TargetCID)
		if err != nil {
			return result, err
		}
		result.Response = initResult.Response
		result.FileID = initResult.FileID
		result.Pickcode = initResult.Pickcode
		if initResult.Reuse {
			result.Reused = true
			result.Uploaded = size
			if opts.Progress != nil {
				opts.Progress(size, size)
			}
			c.clearCookieListCacheCID(opts.TargetCID)
			return result, nil
		}
		data = cookieUploadDataFromInit(initResult)
		if data.Pickcode == "" {
			return result, errors.New("Cookie upload init returned no pickcode")
		}
		if err := data.validate(); err != nil {
			return result, err
		}
	} else {
		resumed, err := c.cookieUploadResume(ctx, CookieUploadResumeOptions{
			Pickcode: data.Pickcode,
			FileID:   sha,
			Size:     size,
			Target:   cookieUploadTarget(opts.TargetCID),
			Callback: data.Callback,
		})
		if err != nil {
			return result, err
		}
		data = resumed
		if err := data.validate(); err != nil {
			return result, err
		}
	}

	token, err := c.cookieUploadToken(ctx)
	if err != nil {
		return result, err
	}
	objectURL, bucket, err := cookieOSSObjectURL(token.Endpoint, data)
	if err != nil {
		return result, err
	}
	partSize := normalizeCookiePartSize(opts.PartSize)
	if strings.TrimSpace(opts.UploadID) == "" && size <= partSize {
		uploadResp, err := c.ossSingleUpload(ctx, token, objectURL, bucket, data.Callback, path, size, opts.Progress)
		if err != nil {
			return result, err
		}
		result.Uploaded = size
		result.Response = uploadResp
		setCookieUploadCallbackIdentity(&result, uploadResp)
		if result.Pickcode == "" {
			result.Pickcode = data.Pickcode
		}
		data.Pickcode = result.Pickcode
		emitCookieUploadState(opts, name, size, sha, data, "", size)
		c.clearCookieListCacheCID(opts.TargetCID)
		return result, nil
	}
	uploadID := strings.TrimSpace(opts.UploadID)
	parts := []cookieOSSPart{}
	var uploaded int64
	if uploadID != "" {
		parts, err = c.cookieOSSListParts(ctx, token, objectURL, bucket, uploadID)
		if err != nil {
			return result, err
		}
		parts, uploaded = cookieUsableParts(parts, size)
		if uploaded > size {
			return result, errors.New("resume state exceeds upload file size")
		}
		if opts.Progress != nil && uploaded > 0 {
			opts.Progress(uploaded, size)
		}
	} else {
		uploadID, err = c.cookieOSSMultipartInit(ctx, token, objectURL, bucket)
		if err != nil {
			return result, err
		}
	}
	result.UploadID = uploadID
	result.Uploaded = uploaded
	emitCookieUploadState(opts, name, size, sha, data, uploadID, uploaded)

	if uploaded < size {
		file, err := os.Open(path)
		if err != nil {
			return result, err
		}
		defer func() { _ = file.Close() }()
		if _, err := file.Seek(uploaded, io.SeekStart); err != nil {
			return result, err
		}
		partNumber := len(parts) + 1
		for uploaded < size {
			chunkSize := partSize
			if remain := size - uploaded; remain < chunkSize {
				chunkSize = remain
			}
			chunk := make([]byte, chunkSize)
			if _, err := io.ReadFull(file, chunk); err != nil {
				return result, fmt.Errorf("read upload part %d: %w", partNumber, err)
			}
			part, err := c.cookieOSSUploadPart(ctx, token, objectURL, bucket, uploadID, partNumber, chunk)
			if err != nil {
				return result, err
			}
			parts = append(parts, part)
			uploaded += chunkSize
			result.Uploaded = uploaded
			if opts.Progress != nil {
				opts.Progress(uploaded, size)
			}
			emitCookieUploadState(opts, name, size, sha, data, uploadID, uploaded)
			partNumber++
		}
	}

	completeResp, err := c.cookieOSSMultipartCompleteWithRefresh(ctx, data, uploadID, parts)
	if err != nil {
		return result, err
	}
	result.Uploaded = size
	result.Response = completeResp
	setCookieUploadCallbackIdentity(&result, completeResp)
	if result.Pickcode == "" {
		result.Pickcode = data.Pickcode
	}
	if opts.Progress != nil {
		opts.Progress(size, size)
	}
	data.Pickcode = result.Pickcode
	emitCookieUploadState(opts, name, size, sha, data, uploadID, size)
	c.clearCookieListCacheCID(opts.TargetCID)
	return result, nil
}

// The callback owns the final file identity. The initialization pickcode can
// identify a temporary upload session instead of a downloadable cloud file.
func setCookieUploadCallbackIdentity(result *CookieUploadResult, resp map[string]any) {
	data := uploadDataMap(resp)
	result.FileID = firstInt64(data, "file_id", "fid", "id")
	if result.FileID == 0 {
		result.FileID = firstInt64(resp, "file_id", "fid", "id")
	}
	pc := FirstString(data, "pick_code", "pickcode", "pc")
	if pc == "" {
		pc = FirstString(resp, "pick_code", "pickcode", "pc")
	}
	if pc != "" {
		result.Pickcode = pc
	}
}

func (c *Client) cookieUploadInit(ctx context.Context, path string, name string, size int64, sha string, targetCID int64) (UploadInitResult, error) {
	info, err := c.UploadInfo(ctx)
	if err != nil {
		return UploadInitResult{}, err
	}
	opts := RapidUploadOptions{
		Name:      name,
		Size:      size,
		SHA1:      sha,
		TargetCID: targetCID,
		ReadRangeSHA1: func(_ context.Context, signCheck string) (string, error) {
			start, end, err := parseOpenUploadRange(signCheck)
			if err != nil {
				return "", err
			}
			return openUploadRangeSHA1(path, start, end)
		},
	}
	payload := rapidUploadPayload(info, opts, "", "")
	result, err := c.uploadInit(ctx, payload)
	if err != nil {
		return result, err
	}
	if result.Status == 7 {
		if result.SignKey == "" || result.SignCheck == "" {
			return result, errors.New("上传二次校验缺少 sign_key/sign_check")
		}
		signVal, err := opts.ReadRangeSHA1(ctx, result.SignCheck)
		if err != nil {
			return result, fmt.Errorf("上传二次校验读取失败: %w", err)
		}
		payload = rapidUploadPayload(info, opts, result.SignKey, strings.ToUpper(strings.TrimSpace(signVal)))
		result, err = c.uploadInit(ctx, payload)
	}
	return result, err
}

func (c *Client) cookieUploadResume(ctx context.Context, opts CookieUploadResumeOptions) (cookieUploadData, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	form := url.Values{}
	pickcode := strings.TrimSpace(opts.Pickcode)
	if pickcode == "" && len(opts.Callback) > 0 {
		pickcode = cookiePickcodeFromCallback(opts.Callback)
	}
	if pickcode == "" {
		return cookieUploadData{}, errors.New("resume upload pickcode is required")
	}
	form.Set("pickcode", pickcode)
	fileID := strings.ToUpper(strings.TrimSpace(opts.FileID))
	if fileID == "" {
		fileID = strings.Repeat("0", 40)
	}
	form.Set("fileid", fileID)
	if opts.Size > 0 {
		form.Set("filesize", strconv.FormatInt(opts.Size, 10))
	} else {
		form.Set("filesize", "1")
	}
	target := strings.TrimSpace(opts.Target)
	if target == "" {
		target = cookieTargetFromCallback(opts.Callback)
	}
	if target == "" {
		target = "U_1_0"
	}
	form.Set("target", target)
	userID := opts.UserID
	if userID == 0 {
		userID = UserIDFromCookieString(c.SaveCookieString())
	}
	if userID > 0 {
		form.Set("userid", strconv.FormatInt(userID, 10))
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, cookieUploadResumeURL, nil, form, nil)
	if err != nil {
		return cookieUploadData{}, err
	}
	if err := checkResponse(resp); err != nil {
		return cookieUploadData{}, err
	}
	data := cookieUploadData{
		Bucket:    FirstString(resp, "bucket"),
		Object:    FirstString(resp, "object"),
		UploadURL: FirstString(resp, "url"),
		Callback:  openUploadCallback(resp),
		Pickcode:  FirstString(resp, "pick_code", "pickcode", "pc"),
	}
	if data.Pickcode == "" {
		data.Pickcode = pickcode
	}
	if len(data.Callback) == 0 {
		data.Callback = cloneStringMap(opts.Callback)
	}
	return data, nil
}

func (c *Client) cookieUploadToken(ctx context.Context) (openUploadToken, error) {
	token, _, err := c.cookieUploadTokenWithExpiry(ctx)
	return token, err
}

func (c *Client) cookieUploadTokenWithExpiry(ctx context.Context) (openUploadToken, time.Time, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.uploadTokenMu.Lock()
	defer c.uploadTokenMu.Unlock()

	now := time.Now()
	if cookieUploadTokenUsable(c.uploadToken, c.uploadTokenExpiresAt, now) {
		return c.uploadToken, c.uploadTokenExpiresAt, nil
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, cookieUploadTokenURL, nil, nil, nil)
	if err != nil {
		return openUploadToken{}, time.Time{}, err
	}
	token, expiresAt, err := parseCookieUploadTokenResponse(resp, now)
	if err != nil {
		return openUploadToken{}, time.Time{}, err
	}
	c.uploadToken = token
	c.uploadTokenExpiresAt = expiresAt
	return token, expiresAt, nil
}

func parseCookieUploadTokenResponse(resp map[string]any, now time.Time) (openUploadToken, time.Time, error) {
	if status := strings.TrimSpace(FirstString(resp, "StatusCode", "status_code")); status != "" && status != "200" {
		message := FirstString(resp, "ErrorMessage", "Message", "message")
		if message == "" {
			message = "upload token request failed"
		}
		return openUploadToken{}, time.Time{}, fmt.Errorf("Cookie upload token status=%s: %s", status, message)
	}
	token := openUploadToken{
		Endpoint:        FirstString(resp, "endpoint", "Endpoint"),
		AccessKeyID:     FirstString(resp, "AccessKeyId", "AccessKeyID", "access_key_id"),
		AccessKeySecret: FirstString(resp, "AccessKeySecret", "access_key_secret"),
		SecurityToken:   FirstString(resp, "SecurityToken", "security_token"),
	}
	if token.Endpoint == "" {
		token.Endpoint = cookieUploadDefaultEndpoint
	}
	if token.AccessKeyID == "" || token.AccessKeySecret == "" || token.SecurityToken == "" {
		return openUploadToken{}, time.Time{}, errors.New("Cookie upload token is incomplete")
	}
	expiresAt := now.Add(cookieUploadTokenFallbackTTL)
	if rawExpiration := strings.TrimSpace(FirstString(resp, "Expiration", "expiration")); rawExpiration != "" {
		if parsed, err := time.Parse(time.RFC3339, rawExpiration); err == nil {
			expiresAt = parsed
		}
	}
	return token, expiresAt, nil
}

func cookieUploadTokenUsable(token openUploadToken, expiresAt time.Time, now time.Time) bool {
	return token.AccessKeyID != "" &&
		token.AccessKeySecret != "" &&
		token.SecurityToken != "" &&
		expiresAt.After(now.Add(cookieUploadTokenRefreshWindow))
}

func (c *Client) invalidateCookieUploadToken(rejected openUploadToken) {
	c.uploadTokenMu.Lock()
	defer c.uploadTokenMu.Unlock()
	if c.uploadToken.AccessKeyID != rejected.AccessKeyID ||
		c.uploadToken.SecurityToken != rejected.SecurityToken {
		return
	}
	c.uploadToken = openUploadToken{}
	c.uploadTokenExpiresAt = time.Time{}
}

func (c *Client) clearCookieUploadToken() {
	c.uploadTokenMu.Lock()
	c.uploadToken = openUploadToken{}
	c.uploadTokenExpiresAt = time.Time{}
	c.uploadTokenMu.Unlock()
}

func (c *Client) cookieOSSMultipartInit(ctx context.Context, token openUploadToken, objectURL string, bucket string) (string, error) {
	initURL, err := addOSSQuery(objectURL, map[string]string{"sequential": "1", "uploads": "1"})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, initURL, nil)
	if err != nil {
		return "", err
	}
	setHeaders(req, signOSSHeaders(token, http.MethodPost, initURL, bucket, nil))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readP115ResponseBody(resp.Body, p115XMLResponseLimit)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("OSS multipart init failed: HTTP %d: %s", resp.StatusCode, compactHTTPErrorBody(body))
	}
	var uploadID openUploadIDResponse
	if err := xml.Unmarshal(body, &uploadID); err != nil || strings.TrimSpace(uploadID.UploadID) == "" {
		return "", errors.New("OSS multipart init returned no upload id")
	}
	return uploadID.UploadID, nil
}

func (c *Client) cookieOSSListParts(ctx context.Context, token openUploadToken, objectURL string, bucket string, uploadID string) ([]cookieOSSPart, error) {
	var all []cookieOSSPart
	marker := 0
	for {
		listURL, err := addOSSQuery(objectURL, map[string]string{
			"uploadId":           uploadID,
			"part-number-marker": strconv.Itoa(marker),
		})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
		if err != nil {
			return nil, err
		}
		setHeaders(req, signOSSHeaders(token, http.MethodGet, listURL, bucket, nil))
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := readP115ResponseBody(resp.Body, p115XMLResponseLimit)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("OSS multipart list failed: HTTP %d: %s", resp.StatusCode, compactHTTPErrorBody(body))
		}
		parsed, err := parseCookieOSSListParts(body)
		if err != nil {
			return nil, err
		}
		all = append(all, parsed.Parts...)
		if !parsed.IsTruncated {
			break
		}
		marker = parsed.NextPartNumberMarker
		if marker <= 0 && len(all) > 0 {
			marker = all[len(all)-1].PartNumber
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].PartNumber < all[j].PartNumber })
	return all, nil
}

func (c *Client) cookieOSSUploadPart(ctx context.Context, token openUploadToken, objectURL string, bucket string, uploadID string, partNumber int, chunk []byte) (cookieOSSPart, error) {
	partURL, err := addOSSQuery(objectURL, map[string]string{
		"partNumber": strconv.Itoa(partNumber),
		"uploadId":   uploadID,
	})
	if err != nil {
		return cookieOSSPart{}, err
	}
	headers := signOSSHeaders(token, http.MethodPut, partURL, bucket, map[string]string{
		"Content-Length": strconv.Itoa(len(chunk)),
	})
	var resp *http.Response
	var body []byte
	var uploadErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, requestErr := http.NewRequestWithContext(ctx, http.MethodPut, partURL, bytes.NewReader(chunk))
		if requestErr != nil {
			return cookieOSSPart{}, requestErr
		}
		setHeaders(req, headers)
		resp, uploadErr = c.httpClient.Do(req)
		if uploadErr == nil {
			body, uploadErr = readP115ResponseBody(resp.Body, p115JSONResponseLimit)
			_ = resp.Body.Close()
		}
		if uploadErr == nil {
			break
		}
		if attempt == 2 {
			return cookieOSSPart{}, fmt.Errorf("upload part %d: %w", partNumber, uploadErr)
		}
		delay := time.Duration(attempt+1) * 500 * time.Millisecond
		select {
		case <-ctx.Done():
			return cookieOSSPart{}, fmt.Errorf("upload part %d: %w", partNumber, ctx.Err())
		case <-time.After(delay):
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return cookieOSSPart{}, fmt.Errorf("upload part %d failed: HTTP %d: %s", partNumber, resp.StatusCode, compactHTTPErrorBody(body))
	}
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	if etag == "" {
		return cookieOSSPart{}, fmt.Errorf("upload part %d returned no ETag", partNumber)
	}
	actual := fmt.Sprintf("%x", md5.Sum(chunk))
	if !strings.EqualFold(strings.Trim(etag, `"`), actual) {
		return cookieOSSPart{}, fmt.Errorf("upload part %d md5 mismatch", partNumber)
	}
	return cookieOSSPart{PartNumber: partNumber, ETag: normalizeOSSPartETag(etag), Size: int64(len(chunk))}, nil
}

func (c *Client) ossSingleUpload(ctx context.Context, token openUploadToken, objectURL string, bucket string, callback map[string]string, filename string, total int64, progress func(int64, int64)) (map[string]any, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	reader := io.Reader(file)
	if progress != nil {
		reader = &uploadProgressReader{reader: file, total: total, progress: progress}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, objectURL, reader)
	if err != nil {
		return nil, err
	}
	if total >= 0 {
		req.ContentLength = total
	}
	headers := map[string]string{
		"x-oss-callback":     base64.StdEncoding.EncodeToString([]byte(callback["callback"])),
		"x-oss-callback-var": base64.StdEncoding.EncodeToString([]byte(callback["callback_var"])),
	}
	setHeaders(req, signOSSHeaders(token, http.MethodPut, objectURL, bucket, headers))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := readP115ResponseBody(resp.Body, p115JSONResponseLimit)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newCookieOSSHTTPError("upload", resp.StatusCode, responseBody)
	}
	if len(bytes.TrimSpace(responseBody)) == 0 {
		return map[string]any{"state": true}, nil
	}
	result, err := decodeJSONMap(responseBody)
	if err != nil {
		return nil, fmt.Errorf("decode upload callback: %w", err)
	}
	if err := checkResponse(result); err != nil {
		return nil, err
	}
	if progress != nil {
		progress(total, total)
	}
	return result, nil
}

type uploadProgressReader struct {
	reader   io.Reader
	uploaded int64
	total    int64
	progress func(int64, int64)
}

func (r *uploadProgressReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.uploaded += int64(n)
		r.progress(r.uploaded, r.total)
	}
	return n, err
}

func (c *Client) cookieOSSMultipartComplete(ctx context.Context, token openUploadToken, objectURL string, bucket string, uploadID string, callback map[string]string, parts []cookieOSSPart) (map[string]any, error) {
	if len(parts) == 0 {
		return nil, errors.New("no upload parts to complete")
	}
	var body bytes.Buffer
	body.WriteString("<CompleteMultipartUpload>")
	for _, part := range parts {
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", part.PartNumber, normalizeOSSPartETag(part.ETag))
	}
	body.WriteString("</CompleteMultipartUpload>")
	completeURL, err := addOSSQuery(objectURL, map[string]string{"uploadId": uploadID})
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"content-type":       "text/xml",
		"x-oss-callback":     base64.StdEncoding.EncodeToString([]byte(callback["callback"])),
		"x-oss-callback-var": base64.StdEncoding.EncodeToString([]byte(callback["callback_var"])),
	}
	signedHeaders := signOSSHeaders(token, http.MethodPost, completeURL, bucket, headers)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, completeURL, bytes.NewReader(body.Bytes()))
	if err != nil {
		return nil, err
	}
	setHeaders(req, signedHeaders)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := readP115ResponseBody(resp.Body, p115JSONResponseLimit)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newCookieOSSHTTPError("multipart complete", resp.StatusCode, responseBody)
	}
	if len(bytes.TrimSpace(responseBody)) == 0 {
		return map[string]any{"state": true}, nil
	}
	result, err := decodeJSONMap(responseBody)
	if err != nil {
		return nil, fmt.Errorf("decode upload callback: %w", err)
	}
	if err := checkResponse(result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Client) cookieOSSMultipartCompleteWithRefresh(ctx context.Context, data cookieUploadData, uploadID string, parts []cookieOSSPart) (map[string]any, error) {
	for attempt := 0; attempt < 2; attempt++ {
		token, err := c.cookieUploadToken(ctx)
		if err != nil {
			return nil, err
		}
		objectURL, bucket, err := cookieOSSObjectURL(token.Endpoint, data)
		if err != nil {
			return nil, err
		}
		resp, err := c.cookieOSSMultipartComplete(ctx, token, objectURL, bucket, uploadID, data.Callback, parts)
		if err == nil {
			return resp, nil
		}
		if isCookieOSSErrorCode(err, "SignatureDoesNotMatch") {
			c.invalidateCookieUploadToken(token)
			if attempt == 0 {
				continue
			}
		}
		return nil, err
	}
	return nil, errors.New("OSS multipart complete failed after credential refresh")
}

func newCookieOSSHTTPError(operation string, statusCode int, body []byte) error {
	var payload struct {
		Code         string `xml:"Code"`
		Message      string `xml:"Message"`
		RequestID    string `xml:"RequestId"`
		StringToSign string `xml:"StringToSign"`
		HostID       string `xml:"HostId"`
		EC           string `xml:"EC"`
	}
	if err := xml.Unmarshal(body, &payload); err != nil {
		return &cookieOSSHTTPError{
			Operation:  operation,
			StatusCode: statusCode,
			Detail:     compactHTTPErrorBody(body),
		}
	}
	return &cookieOSSHTTPError{
		Operation:  operation,
		StatusCode: statusCode,
		Code:       strings.TrimSpace(payload.Code),
		Message:    strings.TrimSpace(payload.Message),
		RequestID:  strings.TrimSpace(payload.RequestID),
		Detail:     compactHTTPErrorBody(body),
		Diagnostic: cookieOSSErrorDiagnostic(payload.StringToSign, payload.HostID, payload.EC),
	}
}

func isCookieOSSErrorCode(err error, code string) bool {
	var ossErr *cookieOSSHTTPError
	return errors.As(err, &ossErr) && strings.EqualFold(strings.TrimSpace(ossErr.Code), strings.TrimSpace(code))
}

func cookieUploadDataFromInit(result UploadInitResult) cookieUploadData {
	return cookieUploadData{
		Bucket:    result.Bucket,
		Object:    result.Object,
		UploadURL: result.UploadURL,
		Callback:  cloneStringMap(result.Callback),
		Pickcode:  result.Pickcode,
	}
}

func (d cookieUploadData) validate() error {
	if d.Bucket == "" && d.UploadURL == "" {
		return errors.New("Cookie upload init returned no OSS bucket/url")
	}
	if d.Object == "" && d.UploadURL == "" {
		return errors.New("Cookie upload init returned no OSS object/url")
	}
	if strings.TrimSpace(d.Callback["callback"]) == "" || strings.TrimSpace(d.Callback["callback_var"]) == "" {
		return errors.New("Cookie upload init returned incomplete callback")
	}
	return nil
}

func cookieOSSObjectURL(endpoint string, data cookieUploadData) (string, string, error) {
	if strings.TrimSpace(data.UploadURL) != "" {
		parsed, err := url.Parse(strings.TrimSpace(data.UploadURL))
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return "", "", errors.New("invalid OSS upload url")
		}
		host := parsed.Hostname()
		bucket := strings.SplitN(host, ".", 2)[0]
		if bucket == "" {
			bucket = data.Bucket
		}
		return parsed.String(), bucket, nil
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = cookieUploadDefaultEndpoint
	}
	objectURL, err := openOSSObjectURL(endpoint, data.Bucket, data.Object)
	return objectURL, data.Bucket, err
}

func parseCookieOSSListParts(body []byte) (cookieOSSListPartsResult, error) {
	type partXML struct {
		PartNumber int    `xml:"PartNumber"`
		ETag       string `xml:"ETag"`
		Size       int64  `xml:"Size"`
	}
	type listXML struct {
		IsTruncated          bool      `xml:"IsTruncated"`
		NextPartNumberMarker int       `xml:"NextPartNumberMarker"`
		Parts                []partXML `xml:"Part"`
	}
	var parsed listXML
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return cookieOSSListPartsResult{}, err
	}
	result := cookieOSSListPartsResult{
		IsTruncated:          parsed.IsTruncated,
		NextPartNumberMarker: parsed.NextPartNumberMarker,
		Parts:                make([]cookieOSSPart, 0, len(parsed.Parts)),
	}
	for _, part := range parsed.Parts {
		if part.PartNumber <= 0 || part.Size < 0 || strings.TrimSpace(part.ETag) == "" {
			continue
		}
		result.Parts = append(result.Parts, cookieOSSPart{
			PartNumber: part.PartNumber,
			ETag:       normalizeOSSPartETag(part.ETag),
			Size:       part.Size,
		})
	}
	return result, nil
}

func normalizeOSSPartETag(value string) string {
	etag := strings.TrimSpace(value)
	if etag == "" || strings.HasPrefix(etag, `"`) {
		return etag
	}
	return `"` + strings.Trim(etag, `"`) + `"`
}

func cookieOSSErrorDiagnostic(stringToSign string, hostID string, ec string) string {
	parts := []string{}
	if hostID = strings.TrimSpace(hostID); hostID != "" {
		parts = append(parts, "host_id="+hostID)
	}
	if ec = strings.TrimSpace(ec); ec != "" {
		parts = append(parts, "ec="+ec)
	}
	if stringToSign = redactOSSStringToSign(stringToSign); stringToSign != "" {
		if len(stringToSign) > 500 {
			stringToSign = stringToSign[:500] + "...<truncated>"
		}
		parts = append(parts, "string_to_sign="+strconv.Quote(stringToSign))
	}
	return strings.Join(parts, " ")
}

func redactOSSStringToSign(value string) string {
	lines := strings.Split(strings.TrimSpace(value), "\n")
	for index, line := range lines {
		lower := strings.ToLower(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(lower, "x-oss-security-token:"):
			lines[index] = "x-oss-security-token:<redacted>"
		case strings.HasPrefix(lower, "x-oss-callback:"):
			lines[index] = "x-oss-callback:<redacted>"
		case strings.HasPrefix(lower, "x-oss-callback-var:"):
			lines[index] = "x-oss-callback-var:<redacted>"
		}
	}
	return strings.Join(lines, "\n")
}

func cookieUsableParts(parts []cookieOSSPart, total int64) ([]cookieOSSPart, int64) {
	sort.Slice(parts, func(i, j int) bool { return parts[i].PartNumber < parts[j].PartNumber })
	usable := make([]cookieOSSPart, 0, len(parts))
	var uploaded int64
	for index, part := range parts {
		want := index + 1
		if part.PartNumber != want {
			break
		}
		if part.Size < cookieUploadMinPartSize && uploaded+part.Size < total {
			break
		}
		usable = append(usable, part)
		uploaded += part.Size
		if uploaded >= total {
			break
		}
	}
	return usable, uploaded
}

func normalizeCookiePartSize(value int64) int64 {
	if value <= 0 {
		return cookieUploadDefaultPartSize
	}
	if value < cookieUploadMinPartSize {
		return cookieUploadMinPartSize
	}
	return value
}

func cookieUploadTarget(cid int64) string {
	if cid < 0 {
		return ""
	}
	return "U_1_" + strconv.FormatInt(cid, 10)
}

func emitCookieUploadState(opts CookieUploadOptions, name string, size int64, sha string, data cookieUploadData, uploadID string, uploaded int64) {
	if opts.State == nil {
		return
	}
	opts.State(CookieUploadState{
		Name:      name,
		Size:      size,
		SHA1:      sha,
		TargetCID: opts.TargetCID,
		Pickcode:  data.Pickcode,
		Bucket:    data.Bucket,
		Object:    data.Object,
		UploadURL: data.UploadURL,
		UploadID:  uploadID,
		Callback:  cloneStringMap(data.Callback),
		Uploaded:  uploaded,
	})
}

func cloneStringMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func cookiePickcodeFromCallback(callback map[string]string) string {
	return stringFromCallbackVar(callback, "x:pick_code")
}

func cookieTargetFromCallback(callback map[string]string) string {
	return stringFromCallbackVar(callback, "x:target")
}

func stringFromCallbackVar(callback map[string]string, key string) string {
	raw := strings.TrimSpace(callback["callback_var"])
	if raw == "" {
		return ""
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return ""
	}
	return stringValue(parsed, key)
}
