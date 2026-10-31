package p115

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	openUploadDefaultPartSize int64 = 10 * 1024 * 1024
	openUploadPreIDSize       int64 = 128 * 1024
)

// OpenUploadOptions describes a local-file upload through the 115 OpenAPI
// storage flow used by MoviePilot's U115 storage adapter.
type OpenUploadOptions struct {
	LocalPath string
	Name      string
	TargetCID int64
	PartSize  int64
	Progress  func(uploaded int64, total int64)
}

type OpenUploadResult struct {
	Reused   bool           `json:"reused"`
	FileID   int64          `json:"file_id,omitempty"`
	Pickcode string         `json:"pickcode,omitempty"`
	Name     string         `json:"name"`
	Size     int64          `json:"size"`
	Response map[string]any `json:"response,omitempty"`
}

type openUploadData struct {
	Bucket    string
	Object    string
	UploadURL string
	Callback  map[string]string
	Pickcode  string
	SignKey   string
	SignCheck string
	Status    int64
	Code      int64
}

type openUploadToken struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	SecurityToken   string
}

type openUploadPart struct {
	PartNumber int
	ETag       string
	UploadID   string
}

type openUploadIDResponse struct {
	UploadID string `xml:"UploadId"`
}

// OpenUploadFile uploads a local file through the OpenAPI/OSS flow. It first
// performs 115's hash-based initialization, so files already present in the
// target directory still use rapid upload.
func (c *Client) OpenUploadFile(ctx context.Context, token string, opts OpenUploadOptions) (OpenUploadResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return OpenUploadResult{}, errors.New("OpenAPI access token is required")
	}
	path := strings.TrimSpace(opts.LocalPath)
	if path == "" {
		return OpenUploadResult{}, errors.New("upload file path is required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return OpenUploadResult{}, err
	}
	if info.IsDir() {
		return OpenUploadResult{}, errors.New("upload path must be a file")
	}
	if opts.TargetCID < 0 {
		return OpenUploadResult{}, errors.New("upload target cid is required")
	}
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = info.Name()
	}
	sha, preID, err := openUploadFileHashes(path, openUploadPreIDSize)
	if err != nil {
		return OpenUploadResult{}, fmt.Errorf("calculate upload hash: %w", err)
	}
	data := url.Values{
		"file_name": {name},
		"file_size": {strconv.FormatInt(info.Size(), 10)},
		"target":    {"U_1_" + strconv.FormatInt(opts.TargetCID, 10)},
		"fileid":    {sha},
		"preid":     {preID},
		"topupload": {"1"},
	}
	initResult, uploadData, err := c.openUploadInit(ctx, token, data)
	if err != nil {
		return OpenUploadResult{}, err
	}
	if uploadData.SignCheck != "" {
		start, end, parseErr := parseOpenUploadRange(uploadData.SignCheck)
		if parseErr != nil {
			return OpenUploadResult{}, parseErr
		}
		rangeSHA, hashErr := openUploadRangeSHA1(path, start, end)
		if hashErr != nil {
			return OpenUploadResult{}, fmt.Errorf("calculate upload verification hash: %w", hashErr)
		}
		data.Set("pick_code", uploadData.Pickcode)
		data.Set("sign_key", uploadData.SignKey)
		data.Set("sign_val", rangeSHA)
		initResult, uploadData, err = c.openUploadInit(ctx, token, data)
		if err != nil {
			return OpenUploadResult{}, err
		}
	}
	result := OpenUploadResult{
		Reused:   uploadData.Status == 2,
		FileID:   firstInt64(initResult, "file_id", "fid", "id"),
		Pickcode: FirstString(initResult, "pick_code", "pickcode", "pc"),
		Name:     name,
		Size:     info.Size(),
		Response: initResult,
	}
	if result.FileID == 0 {
		result.FileID = firstInt64(uploadDataMap(initResult), "file_id", "fid", "id")
	}
	if result.Pickcode == "" {
		result.Pickcode = FirstString(uploadDataMap(initResult), "pick_code", "pickcode", "pc")
	}
	if result.Reused {
		if opts.Progress != nil {
			opts.Progress(info.Size(), info.Size())
		}
		c.clearOpenListCacheCID(opts.TargetCID)
		return result, nil
	}
	if (uploadData.Object == "" || uploadData.Bucket == "") && uploadData.UploadURL == "" || uploadData.Callback["callback"] == "" {
		return OpenUploadResult{}, errors.New("OpenAPI upload init returned incomplete OSS metadata")
	}
	uploadToken, err := c.openUploadTokenCached(ctx, token)
	if err != nil {
		return OpenUploadResult{}, err
	}
	partSize := opts.PartSize
	if partSize < 10*1024*1024 {
		partSize = openUploadDefaultPartSize
	}
	parts, err := c.openUploadParts(ctx, uploadToken, uploadData, path, info.Size(), partSize, opts.Progress)
	if err != nil {
		return OpenUploadResult{}, err
	}
	callbackResponse, err := c.openUploadComplete(ctx, uploadToken, uploadData, parts)
	if err != nil {
		return OpenUploadResult{}, err
	}
	if callbackResponse != nil {
		result.Response = callbackResponse
		result.FileID = firstInt64(callbackResponse, "file_id", "fid", "id")
		result.Pickcode = FirstString(callbackResponse, "pick_code", "pickcode", "pc")
		if result.FileID == 0 {
			result.FileID = firstInt64(uploadDataMap(callbackResponse), "file_id", "fid", "id")
		}
		if result.Pickcode == "" {
			result.Pickcode = FirstString(uploadDataMap(callbackResponse), "pick_code", "pickcode", "pc")
		}
	}
	if opts.Progress != nil {
		opts.Progress(info.Size(), info.Size())
	}
	c.clearOpenListCacheCID(opts.TargetCID)
	return result, nil
}

func (c *Client) OpenCreateFolder(ctx context.Context, token string, parentID int64, name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || parentID < 0 {
		return 0, errors.New("invalid folder creation arguments")
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/folder/add", nil, url.Values{
		"pid":       {strconv.FormatInt(parentID, 10)},
		"file_name": {name},
	}, bearerHeader(token))
	if err != nil {
		return 0, err
	}
	if err := checkResponse(resp); err != nil {
		// 20004 means the folder already exists. The caller can resolve it by
		// listing the parent again, so preserve the API error here.
		if isFolderExistsError(err) {
			c.clearOpenListCacheCID(parentID)
		}
		return 0, err
	}
	data, _ := getMap(resp, "data")
	id := firstInt64(data, "file_id", "cid", "id")
	if id == 0 {
		id = firstInt64(resp, "file_id", "cid", "id")
	}
	if id == 0 {
		return 0, errors.New("OpenAPI folder creation returned no cid")
	}
	c.clearOpenListCacheCID(parentID)
	return id, nil
}

func (c *Client) openUploadInit(ctx context.Context, token string, form url.Values) (map[string]any, openUploadData, error) {
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/upload/init", nil, form, bearerHeader(token))
	if err != nil {
		return nil, openUploadData{}, err
	}
	if err := checkResponse(resp); err != nil {
		return resp, openUploadData{}, err
	}
	data, _ := getMap(resp, "data")
	parsed := openUploadData{
		Bucket:    FirstString(data, "bucket"),
		Object:    FirstString(data, "object"),
		UploadURL: FirstString(data, "url"),
		Callback:  openUploadCallback(data),
		Pickcode:  FirstString(data, "pick_code", "pickcode", "pc"),
		SignKey:   FirstString(data, "sign_key"),
		SignCheck: FirstString(data, "sign_check"),
		Status:    firstInt64(data, "status"),
		Code:      firstInt64(data, "code"),
	}
	if parsed.Status == 0 {
		parsed.Status = firstInt64(resp, "status")
	}
	if parsed.Code == 0 {
		parsed.Code = firstInt64(resp, "code")
	}
	return resp, parsed, nil
}

func (c *Client) openUploadToken(ctx context.Context, token string) (openUploadToken, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/upload/get_token", nil, nil, bearerHeader(token))
	if err != nil {
		return openUploadToken{}, err
	}
	if err := checkResponse(resp); err != nil {
		return openUploadToken{}, err
	}
	data, _ := getMap(resp, "data")
	parsed := openUploadToken{
		Endpoint:        FirstString(data, "endpoint"),
		AccessKeyID:     FirstString(data, "AccessKeyId", "access_key_id"),
		AccessKeySecret: FirstString(data, "AccessKeySecret", "access_key_secret"),
		SecurityToken:   FirstString(data, "SecurityToken", "security_token"),
	}
	if parsed.Endpoint == "" || parsed.AccessKeyID == "" || parsed.AccessKeySecret == "" || parsed.SecurityToken == "" {
		return openUploadToken{}, errors.New("OpenAPI upload token is incomplete")
	}
	return parsed, nil
}

func (c *Client) openUploadTokenCached(ctx context.Context, accessToken string) (openUploadToken, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return openUploadToken{}, errors.New("OpenAPI access token is required")
	}
	c.openUploadTokenMu.Lock()
	defer c.openUploadTokenMu.Unlock()

	now := time.Now()
	if c.openUploadAccessToken == accessToken && cookieUploadTokenUsable(c.openUploadTokenCache, c.openUploadTokenCacheExpiry, now) {
		return c.openUploadTokenCache, nil
	}
	uploadToken, err := c.openUploadToken(ctx, accessToken)
	if err != nil {
		return openUploadToken{}, err
	}
	c.openUploadAccessToken = accessToken
	c.openUploadTokenCache = uploadToken
	c.openUploadTokenCacheExpiry = now.Add(cookieUploadTokenFallbackTTL)
	return uploadToken, nil
}

func (c *Client) openUploadResume(ctx context.Context, token string, form url.Values, data openUploadData) (map[string]string, error) {
	pickcode := strings.TrimSpace(data.Pickcode)
	if pickcode == "" && len(data.Callback) > 0 {
		pickcode = cookiePickcodeFromCallback(data.Callback)
	}
	resumeForm := url.Values{
		"file_size": {form.Get("file_size")},
		"target":    {form.Get("target")},
		"fileid":    {form.Get("fileid")},
		"pick_code": {pickcode},
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, openAPIBaseURL+"/open/upload/resume", nil, resumeForm, bearerHeader(token))
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	return openUploadCallback(resp), nil
}

func (c *Client) openUploadParts(ctx context.Context, token openUploadToken, data openUploadData, filename string, total int64, partSize int64, progress func(int64, int64)) ([]openUploadPart, error) {
	objectURL, bucket, err := openUploadOSSObjectURL(token.Endpoint, data)
	if err != nil {
		return nil, err
	}
	uploadID, err := c.openOSSMultipartInit(ctx, token, objectURL, bucket)
	if err != nil {
		return nil, err
	}

	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	parts := make([]openUploadPart, 0, (total+partSize-1)/partSize)
	var uploaded int64
	for partNumber := 1; uploaded < total; partNumber++ {
		chunkSize := partSize
		if remain := total - uploaded; remain < chunkSize {
			chunkSize = remain
		}
		chunk := make([]byte, chunkSize)
		if _, err := io.ReadFull(file, chunk); err != nil {
			return nil, fmt.Errorf("read upload part %d: %w", partNumber, err)
		}
		partURL, err := addOSSQuery(objectURL, map[string]string{
			"partNumber": strconv.Itoa(partNumber),
			"uploadId":   uploadID,
		})
		if err != nil {
			return nil, err
		}
		headers := signOpenOSSHeaders(token, http.MethodPut, partURL, bucket, map[string]string{
			"Content-Length": strconv.FormatInt(chunkSize, 10),
		})
		var resp *http.Response
		var body []byte
		var uploadErr error
		for attempt := 0; attempt < 3; attempt++ {
			req, requestErr := http.NewRequestWithContext(ctx, http.MethodPut, partURL, bytes.NewReader(chunk))
			if requestErr != nil {
				return nil, requestErr
			}
			setHeaders(req, headers)
			resp, uploadErr = c.openOSSHTTPClient().Do(req)
			if uploadErr == nil {
				body, uploadErr = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
			}
			if uploadErr == nil {
				break
			}
			if attempt == 2 {
				return nil, fmt.Errorf("upload part %d: %w", partNumber, uploadErr)
			}
			delay := time.Duration(attempt+1) * 500 * time.Millisecond
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("upload part %d: %w", partNumber, ctx.Err())
			case <-time.After(delay):
			}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("upload part %d failed: HTTP %d: %s", partNumber, resp.StatusCode, compactHTTPErrorBody(body))
		}
		etag := strings.TrimSpace(resp.Header.Get("ETag"))
		if etag == "" {
			return nil, fmt.Errorf("upload part %d returned no ETag", partNumber)
		}
		actual := fmt.Sprintf("%x", md5.Sum(chunk))
		if !strings.EqualFold(strings.Trim(etag, `"`), actual) {
			return nil, fmt.Errorf("upload part %d md5 mismatch", partNumber)
		}
		parts = append(parts, openUploadPart{PartNumber: partNumber, ETag: etag, UploadID: uploadID})
		uploaded += chunkSize
		if progress != nil {
			progress(uploaded, total)
		}
	}
	return parts, nil
}

func (c *Client) openOSSMultipartInit(ctx context.Context, token openUploadToken, objectURL string, bucket string) (string, error) {
	initURL, err := addOSSQuery(objectURL, map[string]string{"sequential": "1", "uploads": "1"})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, initURL, nil)
	if err != nil {
		return "", err
	}
	setHeaders(req, signOpenOSSHeaders(token, http.MethodPost, initURL, bucket, nil))
	resp, err := c.openOSSHTTPClient().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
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

func (c *Client) openOSSListParts(ctx context.Context, token openUploadToken, objectURL string, bucket string, uploadID string) ([]cookieOSSPart, error) {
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
		setHeaders(req, signOpenOSSHeaders(token, http.MethodGet, listURL, bucket, nil))
		resp, err := c.openOSSHTTPClient().Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(resp.Body)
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

func (c *Client) openUploadComplete(ctx context.Context, token openUploadToken, data openUploadData, parts []openUploadPart) (map[string]any, error) {
	if len(parts) == 0 {
		return nil, errors.New("no upload parts to complete")
	}
	uploadID := strings.TrimSpace(parts[0].UploadID)
	if uploadID == "" {
		return nil, errors.New("OSS multipart complete requires upload id")
	}
	var body bytes.Buffer
	body.WriteString("<CompleteMultipartUpload>")
	for _, part := range parts {
		if strings.TrimSpace(part.UploadID) != uploadID {
			return nil, errors.New("OSS multipart complete parts use different upload ids")
		}
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", part.PartNumber, normalizeOSSPartETag(part.ETag))
	}
	body.WriteString("</CompleteMultipartUpload>")
	objectURL, bucket, err := openUploadOSSObjectURL(token.Endpoint, data)
	if err != nil {
		return nil, err
	}
	completeURL, err := addOSSQuery(objectURL, map[string]string{"uploadId": uploadID})
	if err != nil {
		return nil, err
	}
	callback := data.Callback
	headers := map[string]string{
		"content-type":       "text/xml",
		"x-oss-callback":     base64.StdEncoding.EncodeToString([]byte(callback["callback"])),
		"x-oss-callback-var": base64.StdEncoding.EncodeToString([]byte(callback["callback_var"])),
	}
	signed := signOpenOSSHeaders(token, http.MethodPost, completeURL, bucket, headers)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, completeURL, bytes.NewReader(body.Bytes()))
	if err != nil {
		return nil, err
	}
	setHeaders(req, signed)
	resp, err := c.openOSSHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("OSS multipart complete failed: HTTP %d: %s", resp.StatusCode, compactHTTPErrorBody(responseBody))
	}
	var result map[string]any
	if len(bytes.TrimSpace(responseBody)) == 0 {
		return map[string]any{"state": true}, nil
	}
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return nil, fmt.Errorf("decode upload callback: %w", err)
	}
	if err := checkResponse(result); err != nil {
		return nil, err
	}
	return result, nil
}

func openUploadCallback(raw map[string]any) map[string]string {
	callback := map[string]string{}
	sources := []map[string]any{raw}
	if data, err := getMap(raw, "data"); err == nil {
		sources = append(sources, data)
	}
	for _, source := range sources {
		for _, key := range []string{"callback", "callback_var"} {
			if value := stringValue(source, key); value != "" {
				callback[key] = value
			}
		}
		if nested, err := getMap(source, "callback"); err == nil {
			for _, key := range []string{"callback", "callback_var"} {
				if value := stringValue(nested, key); value != "" {
					callback[key] = value
				}
			}
		}
	}
	return callback
}

func uploadDataMap(resp map[string]any) map[string]any {
	data, _ := getMap(resp, "data")
	return data
}

func openUploadOSSObjectURL(endpoint string, data openUploadData) (string, string, error) {
	if strings.TrimSpace(data.UploadURL) != "" {
		parsed, err := url.Parse(strings.TrimSpace(data.UploadURL))
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return "", "", errors.New("invalid OSS upload url")
		}
		bucket := strings.SplitN(parsed.Hostname(), ".", 2)[0]
		if bucket == "" {
			bucket = data.Bucket
		}
		return parsed.String(), bucket, nil
	}
	endpoint = openUploadOSSEndpoint(endpoint)
	objectURL, err := openOSSObjectURL(endpoint, data.Bucket, data.Object)
	return objectURL, data.Bucket, err
}

func openUploadOSSEndpoint(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "https://oss-cn-shenzhen.aliyuncs.com"
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return endpoint
	}
	parsed.Scheme = "https"
	return parsed.String()
}

func openUploadFileHashes(filename string, prefixLimit int64) (string, string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = file.Close() }()
	full := sha1.New()
	prefix := sha1.New()
	buf := make([]byte, 1024*1024)
	var read int64
	for {
		n, readErr := file.Read(buf)
		if n > 0 {
			_, _ = full.Write(buf[:n])
			if read < prefixLimit {
				prefixN := int64(n)
				if remaining := prefixLimit - read; prefixN > remaining {
					prefixN = remaining
				}
				_, _ = prefix.Write(buf[:prefixN])
				read += prefixN
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", "", readErr
		}
	}
	return strings.ToUpper(hex.EncodeToString(full.Sum(nil))), strings.ToUpper(hex.EncodeToString(prefix.Sum(nil))), nil
}

func openUploadRangeSHA1(filename string, start, end int64) (string, error) {
	if start < 0 || end < start {
		return "", errors.New("invalid upload verification range")
	}
	file, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha1.New()
	if _, err := io.CopyN(hash, file, end-start+1); err != nil {
		return "", err
	}
	return strings.ToUpper(hex.EncodeToString(hash.Sum(nil))), nil
}

func parseOpenUploadRange(value string) (int64, int64, error) {
	parts := strings.SplitN(strings.TrimSpace(value), "-", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid upload verification range %q", value)
	}
	start, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil {
		return 0, 0, err
	}
	end, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || end < start {
		return 0, 0, fmt.Errorf("invalid upload verification range %q", value)
	}
	return start, end, nil
}

func openOSSObjectURL(endpoint, bucket, object string) (string, error) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	bucket = strings.TrimSpace(bucket)
	object = strings.TrimLeft(strings.TrimSpace(object), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || bucket == "" || object == "" {
		return "", errors.New("invalid OSS upload endpoint")
	}
	parsed.Host = bucket + "." + parsed.Host
	parsed.Path = "/" + escapeOSSObjectPath(object)
	parsed.RawPath = ""
	parsed.RawQuery = ""
	return parsed.String(), nil
}

func escapeOSSObjectPath(object string) string {
	parts := strings.Split(object, "/")
	for index, part := range parts {
		parts[index] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func addOSSQuery(rawURL string, values map[string]string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	for key, value := range values {
		query.Set(key, value)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func signOSSHeaders(token openUploadToken, method, rawURL, bucket string, headers map[string]string) map[string]string {
	signed := map[string]string{}
	for key, value := range headers {
		signed[strings.ToLower(key)] = value
	}
	signed["x-oss-security-token"] = token.SecurityToken
	stringToSign := ossStringToSign(signed, method, rawURL, bucket)
	hash := hmac.New(sha1.New, []byte(token.AccessKeySecret))
	_, _ = hash.Write([]byte(stringToSign))
	signed["Authorization"] = "OSS " + token.AccessKeyID + ":" + base64.StdEncoding.EncodeToString(hash.Sum(nil))
	return signed
}

func (c *Client) openOSSHTTPClient() *http.Client {
	if c != nil && c.httpClient != nil {
		return c.httpClient
	}
	return http.DefaultClient
}

func signOpenOSSHeaders(token openUploadToken, method, rawURL, bucket string, headers map[string]string) map[string]string {
	normalized := map[string]string{}
	for key, value := range headers {
		normalized[key] = value
	}
	if _, ok := headerValueCaseInsensitive(normalized, "content-md5"); !ok {
		normalized["content-md5"] = ""
	}
	if _, ok := headerValueCaseInsensitive(normalized, "content-type"); !ok {
		normalized["content-type"] = ""
	}
	return signOSSHeaders(token, method, rawURL, bucket, normalized)
}

func headerValueCaseInsensitive(headers map[string]string, key string) (string, bool) {
	for current, value := range headers {
		if strings.EqualFold(current, key) {
			return value, true
		}
	}
	return "", false
}

func ossStringToSign(signed map[string]string, method, rawURL, bucket string) string {
	date := signed["x-oss-date"]
	if date == "" {
		date = signed["date"]
	}
	if date == "" {
		date = time.Now().UTC().Format(http.TimeFormat)
	}
	signed["date"] = date
	contentMD5 := signed["content-md5"]
	contentType := signed["content-type"]
	canonicalHeaderKeys := make([]string, 0)
	for key := range signed {
		if strings.HasPrefix(key, "x-oss-") {
			canonicalHeaderKeys = append(canonicalHeaderKeys, key)
		}
	}
	sort.Strings(canonicalHeaderKeys)
	canonicalHeaders := make([]string, 0, len(canonicalHeaderKeys))
	for _, key := range canonicalHeaderKeys {
		canonicalHeaders = append(canonicalHeaders, key+":"+signed[key])
	}
	parsed, _ := url.Parse(rawURL)
	canonicalBucket := strings.TrimSpace(bucket)
	if parsed != nil {
		if hostBucket := strings.SplitN(parsed.Hostname(), ".", 2)[0]; hostBucket != "" {
			canonicalBucket = hostBucket
		}
	}
	canonicalResource := "/" + canonicalBucket + parsed.EscapedPath()
	query := parsed.Query()
	keys := make([]string, 0, len(query))
	for key := range query {
		if key == "partNumber" || key == "uploadId" || key == "uploads" || key == "sequential" || key == "encoding-type" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		values := url.Values{}
		for _, key := range keys {
			values.Set(key, query.Get(key))
		}
		canonicalResource += "?" + values.Encode()
	}
	return strings.Join([]string{
		strings.ToUpper(method), contentMD5, contentType, date,
		strings.Join(canonicalHeaders, "\n"), canonicalResource,
	}, "\n")
}

func setHeaders(req *http.Request, headers map[string]string) {
	for key, value := range headers {
		req.Header.Set(key, value)
	}
}
