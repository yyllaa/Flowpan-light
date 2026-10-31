package p115

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	uploadInitURL      = "https://uplb.115.com/4.0/initupload.php"
	uploadInfoURL      = "https://proapi.115.com/app/uploadinfo"
	uploadUserAgent    = "Mozilla/5.0 115disk/" + uploadAppVersion + " 115Browser/" + uploadAppVersion + " 115wangpan_android/" + uploadAppVersion
	uploadBlockMaxSize = 0x2000
)

var (
	uploadAESKey    = []byte{0xfb, 0x1a, 0x19, 0xd6, 0x52, 0xf5, 0xaa, 0xf7, 0xbc, 0x65, 0x1d, 0x0f, 0x69, 0xbf, 0x42, 0x2f}
	uploadAESIV     = []byte{0x69, 0xbf, 0x42, 0x2f, 0x49, 0x96, 0x05, 0x50, 0xa0, 0xad, 0x44, 0xec, 0x34, 0x46, 0xcb, 0x4c}
	uploadPubKey    = []byte{0x1d, 0x03, 0x0e, 0x80, 0xa1, 0x78, 0xdc, 0xee, 0xce, 0xcd, 0xa3, 0x77, 0xde, 0x12, 0x8d, 0x8e, 0xd9, 0xdd, 0xcf, 0x55, 0xae, 0x61, 0xed, 0x46, 0xea, 0x12, 0x1a, 0x1c, 0xfc, 0x81}
	uploadCRCSalt   = []byte("^j>WD3Kr?J2gLFjD4W2y@")
	uploadMD5Salt   = []byte("Qclm8MGWUv59TnrR0XPg")
	uploadInfoCache = struct {
		sync.Mutex
		items map[string]uploadInfoCacheEntry
	}{items: map[string]uploadInfoCacheEntry{}}
)

const uploadInfoCacheTTL = 6 * time.Hour

type uploadInfoCacheEntry struct {
	info      UploadInfo
	expiresAt time.Time
}

type UploadInfo struct {
	UserID  int64
	UserKey string
}

type RapidUploadOptions struct {
	Name          string
	Size          int64
	SHA1          string
	PreID         string
	TargetCID     int64
	ReadRangeSHA1 func(context.Context, string) (string, error)
}

type UploadInitResult struct {
	Reuse     bool
	Status    int64
	SignKey   string
	SignCheck string
	FileID    int64
	Pickcode  string
	Bucket    string
	Object    string
	UploadURL string
	Callback  map[string]string
	Response  map[string]any
}

func (c *Client) UploadInfo(ctx context.Context) (UploadInfo, error) {
	cacheKey := uploadInfoCacheKey(c.SaveCookieString())
	if cacheKey != "" {
		if info, ok := cachedUploadInfo(cacheKey); ok {
			return info, nil
		}
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, uploadInfoURL, nil, nil, nil)
	if err != nil {
		return UploadInfo{}, err
	}
	if err := checkResponse(resp); err != nil {
		return UploadInfo{}, err
	}
	info := UploadInfo{
		UserID:  UserIDFromCookieString(c.SaveCookieString()),
		UserKey: FirstString(resp, "userkey", "user_key"),
	}
	if data, err := getMap(resp, "data"); err == nil {
		if info.UserKey == "" {
			info.UserKey = FirstString(data, "userkey", "user_key")
		}
		if info.UserID == 0 {
			info.UserID = firstInt64(data, "user_id", "userid", "uid")
		}
	}
	if info.UserID == 0 {
		return UploadInfo{}, errors.New("小号 Cookie 缺少 UID")
	}
	if info.UserKey == "" {
		return UploadInfo{}, errors.New("获取小号上传 userkey 失败")
	}
	if cacheKey != "" {
		saveUploadInfoCache(cacheKey, info)
	}
	return info, nil
}

func (c *Client) RapidUpload(ctx context.Context, opts RapidUploadOptions) (UploadInitResult, error) {
	opts.Name = strings.TrimSpace(opts.Name)
	opts.SHA1 = strings.ToUpper(strings.TrimSpace(opts.SHA1))
	if opts.Name == "" {
		return UploadInitResult{}, errors.New("秒传文件名为空")
	}
	if opts.Size <= 0 {
		return UploadInitResult{}, errors.New("秒传文件大小为空")
	}
	if len(opts.SHA1) != 40 {
		return UploadInitResult{}, errors.New("秒传文件 SHA1 无效")
	}
	info, err := c.UploadInfo(ctx)
	if err != nil {
		return UploadInitResult{}, err
	}
	payload := rapidUploadPayload(info, opts, "", "")
	result, err := c.uploadInit(ctx, payload)
	if err != nil {
		return result, err
	}
	if result.Status == 7 {
		if opts.ReadRangeSHA1 == nil {
			return result, errors.New("秒传需要二次校验但缺少 Range 读取器")
		}
		if result.SignKey == "" || result.SignCheck == "" {
			return result, errors.New("秒传二次校验缺少 sign_key/sign_check")
		}
		signVal, err := opts.ReadRangeSHA1(ctx, result.SignCheck)
		if err != nil {
			return result, fmt.Errorf("秒传二次校验读取失败: %w", err)
		}
		payload = rapidUploadPayload(info, opts, result.SignKey, strings.ToUpper(strings.TrimSpace(signVal)))
		result, err = c.uploadInit(ctx, payload)
		if err != nil {
			return result, err
		}
	}
	if !result.Reuse {
		return result, fmt.Errorf("小号秒传未命中 status=%d", result.Status)
	}
	c.clearCookieListCacheCID(opts.TargetCID)
	return result, nil
}

func uploadInfoCacheKey(cookieText string) string {
	uid := UserIDFromCookieString(cookieText)
	if uid == 0 {
		return ""
	}
	return strconv.FormatInt(uid, 10)
}

func cachedUploadInfo(key string) (UploadInfo, bool) {
	uploadInfoCache.Lock()
	defer uploadInfoCache.Unlock()
	cached, ok := uploadInfoCache.items[key]
	if !ok {
		return UploadInfo{}, false
	}
	if time.Now().After(cached.expiresAt) {
		delete(uploadInfoCache.items, key)
		return UploadInfo{}, false
	}
	return cached.info, true
}

func saveUploadInfoCache(key string, info UploadInfo) {
	if key == "" || info.UserID == 0 || strings.TrimSpace(info.UserKey) == "" {
		return
	}
	uploadInfoCache.Lock()
	uploadInfoCache.items[key] = uploadInfoCacheEntry{
		info:      info,
		expiresAt: time.Now().Add(uploadInfoCacheTTL),
	}
	uploadInfoCache.Unlock()
}

func rapidUploadPayload(info UploadInfo, opts RapidUploadOptions, signKey string, signVal string) map[string]any {
	return map[string]any{
		"appid":      0,
		"appversion": uploadAppVersion,
		"fileid":     strings.ToUpper(opts.SHA1),
		"preid":      strings.ToUpper(strings.TrimSpace(opts.PreID)),
		"filename":   opts.Name,
		"filesize":   opts.Size,
		"sign_key":   strings.TrimSpace(signKey),
		"sign_val":   strings.ToUpper(strings.TrimSpace(signVal)),
		"target":     "U_1_" + strconv.FormatInt(opts.TargetCID, 10),
		"topupload":  "true",
		"userid":     info.UserID,
		"userkey":    info.UserKey,
	}
}

func (c *Client) uploadInit(ctx context.Context, payload map[string]any) (UploadInitResult, error) {
	query, encrypted, err := makeEncryptedUploadPayload(payload)
	if err != nil {
		return UploadInitResult{}, err
	}
	reqURL, err := url.Parse(uploadInitURL)
	if err != nil {
		return UploadInitResult{}, err
	}
	reqURL.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL.String(), bytes.NewReader(encrypted))
	if err != nil {
		return UploadInitResult{}, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "https://uplb.115.com")
	req.Header.Set("User-Agent", uploadUserAgent)
	release, err := c.acquireRequestSlot(ctx, reqURL)
	if err != nil {
		return UploadInitResult{}, err
	}
	defer release()
	recordAPIRequest(c.statsLabel, http.MethodPost, reqURL.String())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return UploadInitResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return UploadInitResult{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return UploadInitResult{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	plain, err := decryptUploadResponse(body)
	if err != nil {
		return UploadInitResult{}, err
	}
	var parsed map[string]any
	if err := json.Unmarshal(plain, &parsed); err != nil {
		return UploadInitResult{}, fmt.Errorf("上传初始化响应格式错误: %w", err)
	}
	if err := checkResponse(parsed); err != nil {
		return parseUploadInitResult(parsed), err
	}
	return parseUploadInitResult(parsed), nil
}

func parseUploadInitResult(resp map[string]any) UploadInitResult {
	result := UploadInitResult{Response: resp, Reuse: boolValue(resp, "reuse")}
	data, _ := getMap(resp, "data")
	if data != nil {
		result.Status = firstInt64(data, "status", "statuscode")
		result.SignKey = FirstString(data, "sign_key")
		result.SignCheck = FirstString(data, "sign_check")
		result.FileID = firstInt64(data, "file_id", "fid", "id")
		result.Pickcode = FirstString(data, "pick_code", "pickcode", "pc")
		result.Bucket = FirstString(data, "bucket")
		result.Object = FirstString(data, "object")
		result.UploadURL = FirstString(data, "url")
		result.Callback = openUploadCallback(data)
		if !result.Reuse {
			result.Reuse = boolValue(data, "reuse") || result.Status == 2
		}
	}
	if result.Status == 0 {
		result.Status = firstInt64(resp, "status", "statuscode")
	}
	if !result.Reuse && result.Status == 2 {
		result.Reuse = true
	}
	if result.SignKey == "" {
		result.SignKey = FirstString(resp, "sign_key", "signkey")
	}
	if result.SignCheck == "" {
		result.SignCheck = FirstString(resp, "sign_check", "signcheck")
	}
	if result.FileID == 0 {
		result.FileID = firstInt64(resp, "file_id", "fid", "id")
	}
	if result.Pickcode == "" {
		result.Pickcode = FirstString(resp, "pick_code", "pickcode", "pc")
	}
	if result.Bucket == "" {
		result.Bucket = FirstString(resp, "bucket")
	}
	if result.Object == "" {
		result.Object = FirstString(resp, "object")
	}
	if result.UploadURL == "" {
		result.UploadURL = FirstString(resp, "url")
	}
	if len(result.Callback) == 0 {
		result.Callback = openUploadCallback(resp)
	}
	return result
}

func makeEncryptedUploadPayload(payload map[string]any) (url.Values, []byte, error) {
	payload = cloneUploadPayload(payload)
	now := time.Now().Unix()
	payload["t"] = now
	userKey := fmt.Sprint(payload["userkey"])
	fileID := fmt.Sprint(payload["fileid"])
	target := fmt.Sprint(payload["target"])
	userID := fmt.Sprint(payload["userid"])
	fileSize := fmt.Sprint(payload["filesize"])
	signKey := fmt.Sprint(payload["sign_key"])
	signVal := fmt.Sprint(payload["sign_val"])
	appVersion := fmt.Sprint(payload["appversion"])

	innerSHA1 := sha1.Sum([]byte(userID + fileID + target + "0"))
	sigSHA1 := sha1.New()
	sigSHA1.Write([]byte(userKey))
	sigSHA1.Write([]byte(hex.EncodeToString(innerSHA1[:])))
	sigSHA1.Write([]byte("000000"))
	payload["sig"] = strings.ToUpper(hex.EncodeToString(sigSHA1.Sum(nil)))

	userMD5 := md5.Sum([]byte(userID))
	tokenMD5 := md5.New()
	tokenMD5.Write(uploadMD5Salt)
	tokenMD5.Write([]byte(fileID + fileSize + signKey + signVal + userID + strconv.FormatInt(now, 10)))
	tokenMD5.Write([]byte(hex.EncodeToString(userMD5[:])))
	tokenMD5.Write([]byte(appVersion))
	payload["token"] = hex.EncodeToString(tokenMD5.Sum(nil))

	encoded := encodeSortedTruthy(payload)
	encrypted, err := uploadAESEncrypt([]byte(encoded))
	if err != nil {
		return nil, nil, err
	}
	return url.Values{"k_ec": {ecdhUploadToken(now)}}, encrypted, nil
}

func cloneUploadPayload(payload map[string]any) map[string]any {
	cloned := maps.Clone(payload)
	if cloned == nil {
		return map[string]any{}
	}
	return cloned
}

func encodeSortedTruthy(payload map[string]any) string {
	keys := make([]string, 0, len(payload))
	for key, value := range payload {
		if uploadTruthy(value) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	values := url.Values{}
	for _, key := range keys {
		values.Add(key, fmt.Sprint(payload[key]))
	}
	return values.Encode()
}

func uploadTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return typed != ""
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case bool:
		return typed
	default:
		return fmt.Sprint(value) != ""
	}
}

func ecdhUploadToken(timestamp int64) string {
	token := make([]byte, 0, 52)
	token = append(token, uploadPubKey[:15]...)
	token = append(token, 0x00, 0x73, 0x00, 0x00, 0x00)
	token = binary.LittleEndian.AppendUint32(token, uint32(timestamp))
	token = append(token, uploadPubKey[15:]...)
	token = append(token, 0x00, 0x01, 0x00, 0x00, 0x00)
	crcInput := append(append([]byte{}, uploadCRCSalt...), token...)
	token = binary.LittleEndian.AppendUint32(token, crc32.ChecksumIEEE(crcInput))
	return base64.StdEncoding.EncodeToString(token)
}

func uploadAESEncrypt(data []byte) ([]byte, error) {
	block, err := aes.NewCipher(uploadAESKey)
	if err != nil {
		return nil, err
	}
	padded := uploadPad(data)
	encrypted := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, uploadAESIV).CryptBlocks(encrypted, padded)
	return encrypted, nil
}

func uploadAESDecrypt(data []byte) ([]byte, error) {
	block, err := aes.NewCipher(uploadAESKey)
	if err != nil {
		return nil, err
	}
	size := len(data) &^ (aes.BlockSize - 1)
	if size == 0 {
		return nil, errors.New("上传初始化响应为空")
	}
	decrypted := make([]byte, size)
	cipher.NewCBCDecrypter(block, uploadAESIV).CryptBlocks(decrypted, data[:size])
	return uploadUnpad(decrypted), nil
}

func uploadPad(data []byte) []byte {
	pad := -len(data) & (aes.BlockSize - 1)
	if pad == 0 {
		return append([]byte{}, data...)
	}
	out := make([]byte, 0, len(data)+pad)
	out = append(out, data...)
	for i := 0; i < pad; i++ {
		out = append(out, byte(pad))
	}
	return out
}

func uploadUnpad(data []byte) []byte {
	if len(data) == 0 {
		return data
	}
	pad := int(data[len(data)-1])
	if pad <= 0 || pad >= aes.BlockSize || pad > len(data) {
		return data
	}
	for _, value := range data[len(data)-pad:] {
		if int(value) != pad {
			return data
		}
	}
	return data[:len(data)-pad]
}

func decryptUploadResponse(data []byte) ([]byte, error) {
	decrypted, err := uploadAESDecrypt(data)
	if err != nil {
		return nil, err
	}
	if plain, ok := uploadPlainJSONResponse(decrypted); ok {
		return plain, nil
	}
	return uploadLZ4Decompress(decrypted)
}

func uploadPlainJSONResponse(data []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(bytes.TrimRight(data, "\x00"))
	if len(trimmed) == 0 {
		return nil, false
	}
	switch trimmed[0] {
	case '{', '[', '"':
		if json.Valid(trimmed) {
			return append([]byte{}, trimmed...), true
		}
	}
	return nil, false
}

func uploadLZ4Decompress(source []byte) ([]byte, error) {
	var out []byte
	for len(source) >= 2 {
		size := int(source[0]) | int(source[1])<<8
		if size == 0 {
			return out, nil
		}
		if len(source) < size+2 {
			return nil, errors.New("LZ4 响应块长度错误")
		}
		block, err := uploadLZ4BlockDecompress(source[2:size+2], uploadBlockMaxSize)
		if err != nil {
			return nil, err
		}
		out = append(out, block...)
		source = source[size+2:]
	}
	if len(source) != 0 && len(bytes.Trim(source, "\x00")) == 0 {
		return out, nil
	}
	if len(source) != 0 {
		return nil, errors.New("LZ4 响应尾部长度错误")
	}
	return out, nil
}

func uploadLZ4BlockDecompress(source []byte, capacityHint int) ([]byte, error) {
	out := make([]byte, 0, capacityHint)
	for i := 0; i < len(source); {
		token := source[i]
		i++
		literalLen := int(token >> 4)
		if literalLen == 15 {
			for {
				if i >= len(source) {
					return nil, errors.New("LZ4 literal 长度错误")
				}
				value := int(source[i])
				i++
				literalLen += value
				if value != 255 {
					break
				}
			}
		}
		if i+literalLen > len(source) {
			return nil, errors.New("LZ4 literal 越界")
		}
		out = append(out, source[i:i+literalLen]...)
		i += literalLen
		if i >= len(source) {
			break
		}
		if i+2 > len(source) {
			return nil, errors.New("LZ4 offset 越界")
		}
		offset := int(source[i]) | int(source[i+1])<<8
		i += 2
		if offset <= 0 || offset > len(out) {
			return nil, errors.New("LZ4 offset 无效")
		}
		matchLen := int(token & 0x0f)
		if matchLen == 15 {
			for {
				if i >= len(source) {
					return nil, errors.New("LZ4 match 长度错误")
				}
				value := int(source[i])
				i++
				matchLen += value
				if value != 255 {
					break
				}
			}
		}
		matchLen += 4
		matchPos := len(out) - offset
		for copied := 0; copied < matchLen; copied++ {
			out = append(out, out[matchPos+copied])
		}
	}
	return out, nil
}
