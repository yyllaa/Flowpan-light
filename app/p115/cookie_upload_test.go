package p115

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseCookieOSSListParts(t *testing.T) {
	body := []byte(`<ListPartsResult>
<Bucket>fhnfile</Bucket>
<Key>object-key</Key>
<UploadId>upload-id</UploadId>
<NextPartNumberMarker>2</NextPartNumberMarker>
<IsTruncated>false</IsTruncated>
<Part><PartNumber>1</PartNumber><LastModified>2026-08-09T00:00:00.000Z</LastModified><ETag>"abc"</ETag><HashCrc64ecma>1</HashCrc64ecma><Size>102400</Size></Part>
<Part><PartNumber>2</PartNumber><LastModified>2026-08-09T00:00:01.000Z</LastModified><ETag>"def"</ETag><HashCrc64ecma>2</HashCrc64ecma><Size>204800</Size></Part>
</ListPartsResult>`)
	parsed, err := parseCookieOSSListParts(body)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.IsTruncated || parsed.NextPartNumberMarker != 2 || len(parsed.Parts) != 2 {
		t.Fatalf("parsed parts = %#v", parsed)
	}
	if parsed.Parts[0].PartNumber != 1 || parsed.Parts[0].ETag != `"abc"` || parsed.Parts[0].Size != 102400 {
		t.Fatalf("first part = %#v", parsed.Parts[0])
	}
}

func TestCookieUsablePartsStopsAtGapAndSmallNonFinalPart(t *testing.T) {
	parts := []cookieOSSPart{
		{PartNumber: 1, Size: cookieUploadMinPartSize},
		{PartNumber: 2, Size: cookieUploadMinPartSize - 1},
		{PartNumber: 3, Size: cookieUploadMinPartSize},
	}
	usable, uploaded := cookieUsableParts(parts, cookieUploadMinPartSize*3)
	if len(usable) != 1 || uploaded != cookieUploadMinPartSize {
		t.Fatalf("usable=%#v uploaded=%d", usable, uploaded)
	}

	parts = []cookieOSSPart{
		{PartNumber: 1, Size: cookieUploadMinPartSize},
		{PartNumber: 3, Size: cookieUploadMinPartSize},
	}
	usable, uploaded = cookieUsableParts(parts, cookieUploadMinPartSize*3)
	if len(usable) != 1 || uploaded != cookieUploadMinPartSize {
		t.Fatalf("gap usable=%#v uploaded=%d", usable, uploaded)
	}
}

func TestCookieUploadCallbackVarHelpers(t *testing.T) {
	callback := map[string]string{
		"callback_var": `{"x:pick_code":"abc123","x:target":"U_1_456","x:user_id":"789"}`,
	}
	if got := cookiePickcodeFromCallback(callback); got != "abc123" {
		t.Fatalf("pickcode=%q", got)
	}
	if got := cookieTargetFromCallback(callback); got != "U_1_456" {
		t.Fatalf("target=%q", got)
	}
}

func TestParseUploadInitResultReadsCookieUploadFields(t *testing.T) {
	result := parseUploadInitResult(map[string]any{
		"status":   1,
		"pickcode": "pc1",
		"bucket":   "fhnfile",
		"object":   "obj",
		"callback": map[string]any{
			"callback":     "callback-body",
			"callback_var": "callback-vars",
		},
	})
	if result.Status != 1 || result.Pickcode != "pc1" || result.Bucket != "fhnfile" || result.Object != "obj" {
		t.Fatalf("result=%#v", result)
	}
	if result.Callback["callback"] != "callback-body" || result.Callback["callback_var"] != "callback-vars" {
		t.Fatalf("callback=%#v", result.Callback)
	}
}

func TestParseCookieUploadTokenResponse(t *testing.T) {
	now := time.Date(2026, time.August, 11, 6, 0, 0, 0, time.UTC)
	token, expiresAt, err := parseCookieUploadTokenResponse(map[string]any{
		"StatusCode":      "200",
		"endpoint":        "https://oss-cn-shenzhen.aliyuncs.com",
		"AccessKeyId":     "access-key",
		"AccessKeySecret": "access-secret",
		"SecurityToken":   "security-token",
		"Expiration":      "2026-08-11T07:00:00Z",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if token.AccessKeyID != "access-key" || token.SecurityToken != "security-token" {
		t.Fatalf("token=%#v", token)
	}
	if !expiresAt.Equal(time.Date(2026, time.August, 11, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("expiresAt=%s", expiresAt)
	}
	if !cookieUploadTokenUsable(token, expiresAt, now) {
		t.Fatal("fresh token should be usable")
	}
	if cookieUploadTokenUsable(token, expiresAt, expiresAt.Add(-30*time.Second)) {
		t.Fatal("near-expired token should be refreshed")
	}
}

func TestCookieOSSObjectURLUsesURLBucket(t *testing.T) {
	rawURL := "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/object-key"
	gotURL, bucket, err := cookieOSSObjectURL("", cookieUploadData{
		Bucket:    "stale-bucket",
		UploadURL: rawURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotURL != rawURL || bucket != "actual-bucket" {
		t.Fatalf("url=%q bucket=%q", gotURL, bucket)
	}
}

func TestCookieOSSHTTPErrorPreservesDiagnosticFields(t *testing.T) {
	err := newCookieOSSHTTPError("multipart complete", 403, []byte(`<Error><Code>SignatureDoesNotMatch</Code><Message>signature mismatch</Message><RequestId>request-123</RequestId></Error>`))
	if !isCookieOSSErrorCode(err, "SignatureDoesNotMatch") {
		t.Fatalf("unexpected error: %v", err)
	}
	message := err.Error()
	if !strings.Contains(message, "request-123") || !strings.Contains(message, "SignatureDoesNotMatch") {
		t.Fatalf("error=%q", message)
	}
}

func TestCookieOSSMultipartCompleteMatchesP115OSSBody(t *testing.T) {
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		if got := request.URL.Query().Get("uploadId"); got != "upload-id" {
			t.Fatalf("uploadId=%q", got)
		}
		if !strings.Contains(string(body), `<ETag>"etag"</ETag>`) {
			t.Fatalf("complete body=%s", body)
		}
		if request.Header.Get("Content-Type") != "text/xml" {
			t.Fatalf("content-type=%q", request.Header.Get("Content-Type"))
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true,"pick_code":"pc1"}`)),
			Request:    request,
		}, nil
	})}}
	resp, err := client.cookieOSSMultipartComplete(context.Background(), openUploadToken{
		AccessKeyID:     "access-key",
		AccessKeySecret: "access-secret",
		SecurityToken:   "security-token",
	}, "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/object-key", "actual-bucket", "upload-id", map[string]string{
		"callback":     "callback-body",
		"callback_var": "callback-vars",
	}, []cookieOSSPart{{PartNumber: 1, ETag: `etag`}})
	if err != nil {
		t.Fatal(err)
	}
	if resp["pick_code"] != "pc1" {
		t.Fatalf("resp=%#v", resp)
	}
}

func TestOSSSingleUploadUsesCallbackHeaders(t *testing.T) {
	temp := t.TempDir()
	file := filepath.Join(temp, "small.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	var progress []int64
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		if request.Method != http.MethodPut || request.URL.String() != "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/object-key" {
			t.Fatalf("request=%s %s", request.Method, request.URL)
		}
		if string(body) != "hello" {
			t.Fatalf("body=%q", body)
		}
		if got := request.Header.Get("x-oss-callback"); got != base64.StdEncoding.EncodeToString([]byte("callback-body")) {
			t.Fatalf("callback header=%q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true,"pick_code":"pc1"}`)),
			Request:    request,
		}, nil
	})}}
	resp, err := client.ossSingleUpload(context.Background(), openUploadToken{
		AccessKeyID:     "access-key",
		AccessKeySecret: "access-secret",
		SecurityToken:   "security-token",
	}, "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/object-key", "actual-bucket", map[string]string{
		"callback":     "callback-body",
		"callback_var": "callback-vars",
	}, file, 5, func(uploaded int64, _ int64) {
		progress = append(progress, uploaded)
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp["pick_code"] != "pc1" {
		t.Fatalf("resp=%#v", resp)
	}
	if len(progress) == 0 || progress[len(progress)-1] != 5 {
		t.Fatalf("progress=%v", progress)
	}
}

func TestCookieUploadPartsToInternalNormalizesPluginETag(t *testing.T) {
	parts := cookieUploadPartsToInternal([]CookieUploadPart{{PartNumber: 1, ETag: "etag", Size: 5}})
	if len(parts) != 1 || parts[0].ETag != `"etag"` {
		t.Fatalf("parts=%#v", parts)
	}
}

func TestCookieUploadTokenCacheIsPerClientAndClearedByLogin(t *testing.T) {
	now := time.Now()
	first, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	first.uploadToken = openUploadToken{AccessKeyID: "first", AccessKeySecret: "secret", SecurityToken: "token"}
	first.uploadTokenExpiresAt = now.Add(time.Hour)
	second.uploadToken = openUploadToken{AccessKeyID: "second", AccessKeySecret: "secret", SecurityToken: "token"}
	second.uploadTokenExpiresAt = now.Add(time.Hour)
	if err := first.LoadCookieString("UID=1_A1_1; CID=first"); err != nil {
		t.Fatal(err)
	}
	if first.uploadToken.AccessKeyID != "" || !first.uploadTokenExpiresAt.IsZero() {
		t.Fatalf("first token was not cleared: %#v", first.uploadToken)
	}
	if second.uploadToken.AccessKeyID != "second" {
		t.Fatalf("second client cache was changed: %#v", second.uploadToken)
	}
}

func TestCookieOSSMultipartCompleteRefreshesSignatureOnce(t *testing.T) {
	var completeCalls int
	var tokenCalls int
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		_, _ = io.Copy(io.Discard, request.Body)
		response := &http.Response{Header: make(http.Header), Request: request}
		switch {
		case request.URL.Host == "uplb.115.com" && request.URL.Path == "/3.0/gettoken.php":
			tokenCalls++
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"StatusCode":"200","endpoint":"https://oss-cn-shenzhen.aliyuncs.com","AccessKeyId":"new-access-key","AccessKeySecret":"new-access-secret","SecurityToken":"new-security-token","Expiration":"2099-08-11T07:00:00Z"}`))
			return response, nil
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPost:
			completeCalls++
			if completeCalls == 1 {
				response.StatusCode = http.StatusForbidden
				response.Body = io.NopCloser(strings.NewReader(`<Error><Code>SignatureDoesNotMatch</Code><Message>signature mismatch</Message><RequestId>first-request</RequestId></Error>`))
				return response, nil
			}
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"pick_code":"pc1"}`))
			return response, nil
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			return nil, nil
		}
	})}}
	client.uploadToken = openUploadToken{
		AccessKeyID:     "access-key",
		AccessKeySecret: "access-secret",
		SecurityToken:   "security-token",
	}
	client.uploadTokenExpiresAt = time.Now().Add(time.Hour)

	data := cookieUploadData{
		UploadURL: "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/object-key",
		Callback: map[string]string{
			"callback":     "callback-body",
			"callback_var": "callback-vars",
		},
	}
	result, err := client.cookieOSSMultipartCompleteWithRefresh(context.Background(), data, "upload-id", []cookieOSSPart{{PartNumber: 1, ETag: `"etag"`}})
	if err != nil {
		t.Fatal(err)
	}
	if completeCalls != 2 || tokenCalls != 1 {
		t.Fatalf("complete calls=%d token calls=%d", completeCalls, tokenCalls)
	}
	if result["pick_code"] != "pc1" || client.uploadToken.AccessKeyID != "new-access-key" {
		t.Fatalf("result=%#v token=%#v", result, client.uploadToken)
	}
}

func TestCookieUploadBridgeCompleteUsesBoundUploadToken(t *testing.T) {
	var completeCalls int
	var listCalls int
	var seenSecurityToken string
	client, newErr := NewClient()
	if newErr != nil {
		t.Fatal(newErr)
	}
	if err := client.LoadCookieString("UID=1_A1_1; CID=test"); err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Body != nil {
			_, _ = io.Copy(io.Discard, request.Body)
		}
		response := &http.Response{Header: make(http.Header), Request: request}
		switch {
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodGet:
			listCalls++
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`<ListPartsResult><IsTruncated>false</IsTruncated><Part><PartNumber>1</PartNumber><ETag>"etag"</ETag><Size>10</Size></Part></ListPartsResult>`))
			return response, nil
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPost:
			completeCalls++
			seenSecurityToken = request.Header.Get("x-oss-security-token")
			if got := request.Header.Get("x-oss-callback"); got != base64.StdEncoding.EncodeToString([]byte("fresh-callback")) {
				t.Fatalf("callback header=%q", got)
			}
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"pick_code":"pc1"}`))
			return response, nil
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			return nil, nil
		}
	})
	session := CookieUploadBridgeSession{
		Name:      "example.mp4",
		Size:      10,
		SHA1:      strings.Repeat("A", 40),
		TargetCID: 1,
		Target:    "U_1_1",
		Pickcode:  "pc1",
		Bucket:    "actual-bucket",
		Object:    "fresh-object",
		UploadURL: "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/fresh-object",
		Callback: map[string]string{
			"callback":     "fresh-callback",
			"callback_var": "fresh-vars",
		},
		UploadID: "upload-id",
		PartSize: 10,
	}
	session, err := client.rememberCookieBridgeSession(session)
	if err != nil {
		t.Fatal(err)
	}
	client.uploadToken = openUploadToken{
		AccessKeyID:     "bound-access-key",
		AccessKeySecret: "bound-access-secret",
		SecurityToken:   "bound-security-token",
	}
	client.uploadTokenExpiresAt = time.Now().Add(time.Hour)
	primed, err := client.CookieUploadBridgeStartMultipart(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	client.uploadToken = openUploadToken{
		AccessKeyID:     "new-access-key",
		AccessKeySecret: "new-access-secret",
		SecurityToken:   "new-security-token",
	}
	client.uploadTokenExpiresAt = time.Now().Add(time.Hour)
	result, err := client.CookieUploadBridgeComplete(context.Background(), primed, []CookieUploadPart{{PartNumber: 1, ETag: `"etag"`, Size: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if completeCalls != 1 || listCalls != 1 {
		t.Fatalf("complete=%d list=%d", completeCalls, listCalls)
	}
	if result.Uploaded != result.Size || result.UploadURL != "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/fresh-object" {
		t.Fatalf("result=%#v", result)
	}
	if result.Callback["callback"] != "fresh-callback" || len(result.Parts) != 1 {
		t.Fatalf("callback=%#v parts=%#v", result.Callback, result.Parts)
	}
	if seenSecurityToken != "bound-security-token" {
		t.Fatalf("security token=%q", seenSecurityToken)
	}
}
