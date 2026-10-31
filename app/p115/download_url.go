package p115

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const cookieDownloadWindowsURL = openAPIBaseURL + "/os_windows/2.0/ufile/downurl"

type downloadHTTPError struct {
	StatusCode int
}

func (err *downloadHTTPError) Error() string {
	return fmt.Sprintf("HTTP %d", err.StatusCode)
}

func (c *Client) cookieDownloadURLWindows(ctx context.Context, pickcode string, userAgent string) (string, error) {
	pickcode, err := normalizeWindowsDownloadPickcode(pickcode)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(struct {
		Pickcode string `json:"pickcode"`
		UserID   int64  `json:"user_id"`
	}{
		Pickcode: pickcode,
		UserID:   UserIDFromCookieString(c.SaveCookieString()),
	})
	if err != nil {
		return "", err
	}
	resp, err := c.requestECDHJSON(
		ctx,
		http.MethodPost,
		cookieDownloadWindowsURL,
		url.Values{"data": {rsaEncrypt115(payload)}},
		downloadURLHeaders(userAgent),
	)
	if err != nil {
		return "", err
	}
	return parseCookieDownloadResponse(resp)
}

func (c *Client) cookieDownloadURLAndroid(ctx context.Context, pickcode string, userAgent string) (string, error) {
	payload, err := json.Marshal(struct {
		Pickcode string `json:"pick_code"`
		UserID   int64  `json:"user_id"`
	}{
		Pickcode: strings.TrimSpace(pickcode),
		UserID:   UserIDFromCookieString(c.SaveCookieString()),
	})
	if err != nil {
		return "", err
	}
	resp, err := c.requestJSONMaybeEncrypted(
		ctx,
		http.MethodPost,
		cookieDownloadURL,
		nil,
		url.Values{"data": {rsaEncrypt115(payload)}},
		downloadURLHeaders(userAgent),
	)
	if err != nil {
		return "", err
	}
	return parseCookieDownloadResponse(resp)
}

func downloadURLHeaders(userAgent string) map[string]string {
	return map[string]string{"User-Agent": strings.TrimSpace(userAgent)}
}

func (c *Client) requestECDHJSON(ctx context.Context, method string, rawURL string, form url.Values, headers map[string]string) (map[string]any, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	query := parsed.Query()
	query.Set("k_ec", ecdhUploadToken(0))
	parsed.RawQuery = query.Encode()
	body, err := uploadAESEncrypt([]byte(form.Encode() + "&"))
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, parsed.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", parsed.Scheme+"://"+parsed.Host)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	release, err := c.acquireRequestSlot(ctx, parsed)
	if err != nil {
		return nil, err
	}
	defer release()
	recordAPIRequest(c.statsLabel, method, parsed.String())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return nil, &downloadHTTPError{StatusCode: resp.StatusCode}
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return decodeMaybeEncryptedJSON(body)
}

func decodeMaybeEncryptedJSON(body []byte) (map[string]any, error) {
	payload, jsonErr := decodeJSONMap(body)
	if jsonErr == nil {
		return payload, nil
	}
	plain, err := decryptUploadResponse(body)
	if err != nil {
		return nil, fmt.Errorf("JSON decode error: %v; ECDH decrypt error: %w", jsonErr, err)
	}
	payload, err = decodeJSONMap(plain)
	if err != nil {
		return nil, fmt.Errorf("ECDH response JSON decode error: %w", err)
	}
	return payload, nil
}

func decodeJSONMap(body []byte) (map[string]any, error) {
	var payload map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func parseCookieDownloadResponse(resp map[string]any) (string, error) {
	if err := checkResponse(resp); err != nil {
		return "", err
	}
	var data map[string]any
	switch value := resp["data"].(type) {
	case string:
		if value == "" {
			return "", missingDownloadURLError(resp)
		}
		decrypted, err := rsaDecrypt115(value)
		if err != nil {
			return "", err
		}
		data, err = decodeJSONMap(decrypted)
		if err != nil {
			return "", err
		}
	case map[string]any:
		data = value
	default:
		return "", missingDownloadURLError(resp)
	}
	if rawURL := downloadURLFromDownloadData(data); rawURL != "" {
		return rawURL, nil
	}
	return "", missingDownloadURLError(resp)
}

func missingDownloadURLError(resp map[string]any) error {
	return &APIError{
		Code:     50015,
		Message:  "文件不存在、是目录或者不支持此操作",
		Response: resp,
	}
}

func downloadURLFromDownloadData(data map[string]any) string {
	for _, value := range data {
		item, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if urlData, ok := item["url"].(map[string]any); ok {
			if rawURL := stringValue(urlData, "url"); isHTTPDownloadURL(rawURL) {
				return rawURL
			}
		}
	}
	if rawURL := downloadURLFromPayload(data); isHTTPDownloadURL(rawURL) {
		return rawURL
	}
	return ""
}

func isHTTPDownloadURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

func shouldFallbackCookieDownload(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || IsFileNotFoundError(err) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var httpErr *downloadHTTPError
	if errors.As(err, &httpErr) && httpErr != nil {
		return httpErr.StatusCode >= 500 || httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusMethodNotAllowed
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		switch apiErr.Code {
		case 911, 50028, 50038, 590075, 70004, 990001, 40101009, 40101010, 40101017:
			return false
		}
	}
	return true
}

func IsFileNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		switch apiErr.Code {
		case 20018, 31003, 50003, 50015, 70005, 70008, 90008, 430004, 4100026:
			return true
		}
		if isFileNotFoundText(apiErr.Message) {
			return true
		}
	}
	return isFileNotFoundText(err.Error())
}

func isFileNotFoundText(text string) bool {
	return strings.Contains(text, "文件不存在") ||
		strings.Contains(text, "不存在或已删除") ||
		strings.Contains(text, "不存在或已经删除") ||
		strings.Contains(text, "文件已删除")
}

func normalizeWindowsDownloadPickcode(pickcode string) (string, error) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if !strings.HasPrefix(pickcode, "f") {
		return pickcode, nil
	}
	if len(pickcode) < 7 {
		return "", errors.New("f 前缀 pickcode 长度不正确")
	}
	sourceTable, ok := pickcodeToIDTables[pickcode[:2]]
	if !ok {
		return "", errors.New("f 前缀 pickcode 不受支持")
	}
	targetTable := pickcodeToIDTables["a"]
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	out := make([]byte, len(pickcode)-1)
	out[0] = 'a'
	for index := 2; index < len(pickcode); index++ {
		cipherIndex := strings.IndexByte(alphabet, pickcode[index])
		if cipherIndex < 0 {
			return "", errors.New("pickcode 包含无效字符")
		}
		plain := sourceTable[cipherIndex]
		targetIndex := strings.IndexByte(targetTable, plain)
		if targetIndex < 0 {
			return "", errors.New("pickcode 转换失败")
		}
		out[index-1] = alphabet[targetIndex]
	}
	return string(out), nil
}
