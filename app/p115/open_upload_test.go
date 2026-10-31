package p115

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenUploadCallbackReadsNestedResponseShapes(t *testing.T) {
	got := openUploadCallback(map[string]any{
		"data": map[string]any{
			"callback": map[string]any{
				"callback":     "callback-body",
				"callback_var": "callback-vars",
			},
		},
	})
	if got["callback"] != "callback-body" || got["callback_var"] != "callback-vars" {
		t.Fatalf("nested callback = %#v", got)
	}

	got = openUploadCallback(map[string]any{
		"callback":     "callback-body",
		"callback_var": "callback-vars",
	})
	if got["callback"] != "callback-body" || got["callback_var"] != "callback-vars" {
		t.Fatalf("flat callback = %#v", got)
	}
}

func TestOpenUploadResumeUsesPickcodeFromCallback(t *testing.T) {
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			t.Fatal(err)
		}
		if got := form.Get("pick_code"); got != "pc-from-callback" {
			t.Fatalf("pick_code=%q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"callback":{"callback":"body","callback_var":"vars"}}}`)),
			Request:    request,
		}, nil
	})}}
	_, err := client.openUploadResume(context.Background(), "access-token", url.Values{
		"file_size": {"10"},
		"target":    {"U_1_1"},
		"fileid":    {strings.Repeat("A", 40)},
	}, openUploadData{
		Callback: map[string]string{
			"callback_var": `{"x:pick_code":"pc-from-callback"}`,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenUploadCompleteUsesMultipartUploadIDAndQuotedETag(t *testing.T) {
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		if got := request.URL.Query().Get("uploadId"); got != "upload-id" {
			t.Fatalf("uploadId=%q", got)
		}
		if !strings.Contains(string(body), `<ETag>"etag"</ETag>`) {
			t.Fatalf("complete body=%s", body)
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
	resp, err := client.openUploadComplete(context.Background(), openUploadToken{
		Endpoint:        "https://oss-cn-shenzhen.aliyuncs.com",
		AccessKeyID:     "access-key",
		AccessKeySecret: "access-secret",
		SecurityToken:   "security-token",
	}, openUploadData{
		Bucket: "actual-bucket",
		Object: "object-key",
		Callback: map[string]string{
			"callback":     "callback-body",
			"callback_var": "callback-vars",
		},
	}, []openUploadPart{{PartNumber: 1, ETag: `"etag"`, UploadID: "upload-id"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp["pick_code"] != "pc1" {
		t.Fatalf("resp=%#v", resp)
	}
}

func TestOpenUploadBridgeUsesOpenUploadURLFromInit(t *testing.T) {
	var initMultipartCalls int
	var initPreID string
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body []byte
		if request.Body != nil {
			body, _ = io.ReadAll(request.Body)
		}
		response := &http.Response{Header: make(http.Header), Request: request}
		switch {
		case request.URL.Host == "proapi.115.com" && request.URL.Path == "/open/upload/init":
			form, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatal(err)
			}
			initPreID = form.Get("preid")
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"data":{"status":1,"pick_code":"pc1","url":"https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/fresh-object","callback":{"callback":"callback-body","callback_var":"callback-vars"}}}`))
			return response, nil
		case request.URL.Host == "proapi.115.com" && request.URL.Path == "/open/upload/get_token":
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"data":{"endpoint":"https://oss-cn-shenzhen.aliyuncs.com","AccessKeyId":"open-access-key","AccessKeySecret":"open-access-secret","SecurityToken":"open-security-token"}}`))
			return response, nil
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPost && request.URL.Path == "/fresh-object" && request.URL.Query().Get("uploads") == "1":
			initMultipartCalls++
			if got := request.Header.Get("x-oss-security-token"); got != "open-security-token" {
				t.Fatalf("security token=%q", got)
			}
			if got := request.URL.Query().Get("sequential"); got != "1" {
				t.Fatalf("sequential=%q", got)
			}
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`<InitiateMultipartUploadResult><UploadId>upload-id</UploadId></InitiateMultipartUploadResult>`))
			return response, nil
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			return nil, nil
		}
	})}}
	session, err := client.OpenUploadBridgeInit(context.Background(), "open-access-token", OpenUploadBridgeInitOptions{
		Name:      "example.mp4",
		Size:      10,
		SHA1:      strings.Repeat("A", 40),
		PreID:     strings.Repeat("B", 40),
		TargetCID: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if session.UploadURL != "https://actual-bucket.oss-cn-shenzhen.aliyuncs.com/fresh-object" || session.Bucket != "" || session.Object != "" {
		t.Fatalf("session upload metadata not preserved: %#v", session)
	}
	if initPreID != strings.Repeat("B", 40) {
		t.Fatalf("preid=%q", initPreID)
	}
	primed, err := client.OpenUploadBridgeStartMultipart(context.Background(), "open-access-token", session)
	if err != nil {
		t.Fatal(err)
	}
	if initMultipartCalls != 1 || primed.UploadID != "upload-id" {
		t.Fatalf("initMultipartCalls=%d primed=%#v", initMultipartCalls, primed)
	}
}

func TestOpenUploadBridgeUsesBoundOpenUploadToken(t *testing.T) {
	var getTokenCalls int
	var initMultipartCalls int
	var completeCalls int
	var seenAuth string
	var seenOpenAuth string
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Body != nil {
			_, _ = io.Copy(io.Discard, request.Body)
		}
		response := &http.Response{Header: make(http.Header), Request: request}
		switch {
		case request.URL.Host == "proapi.115.com" && request.URL.Path == "/open/upload/get_token":
			getTokenCalls++
			seenOpenAuth = request.Header.Get("Authorization")
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"data":{"endpoint":"https://oss-cn-shenzhen.aliyuncs.com","AccessKeyId":"open-access-key","AccessKeySecret":"open-access-secret","SecurityToken":"open-security-token"}}`))
			return response, nil
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPost && request.URL.Query().Get("uploads") != "":
			initMultipartCalls++
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`<InitiateMultipartUploadResult><UploadId>upload-id</UploadId></InitiateMultipartUploadResult>`))
			return response, nil
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPost && request.URL.Query().Get("uploadId") == "upload-id":
			completeCalls++
			seenAuth = request.Header.Get("Authorization")
			if got := request.Header.Get("x-oss-security-token"); got != "open-security-token" {
				t.Fatalf("security token=%q", got)
			}
			if got := request.Header.Get("x-oss-callback"); got != base64.StdEncoding.EncodeToString([]byte("callback-body")) {
				t.Fatalf("callback header=%q", got)
			}
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"pick_code":"pc1"}`))
			return response, nil
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			return nil, nil
		}
	})}}
	session := OpenUploadBridgeSession{
		Name:      "example.mp4",
		Size:      10,
		SHA1:      strings.Repeat("A", 40),
		TargetCID: 1,
		Target:    "U_1_1",
		Pickcode:  "pc1",
		Bucket:    "actual-bucket",
		Object:    "fresh-object",
		Callback: map[string]string{
			"callback":     "callback-body",
			"callback_var": "callback-vars",
		},
		PartSize: 10,
	}
	session, err := client.rememberOpenBridgeSession(session)
	if err != nil {
		t.Fatal(err)
	}
	primed, err := client.OpenUploadBridgeStartMultipart(context.Background(), "open-access-token", session)
	if err != nil {
		t.Fatal(err)
	}
	client.uploadToken = openUploadToken{
		AccessKeyID:     "cookie-access-key",
		AccessKeySecret: "cookie-access-secret",
		SecurityToken:   "cookie-security-token",
	}
	client.uploadTokenExpiresAt = time.Now().Add(time.Hour)
	result, err := client.OpenUploadBridgeComplete(context.Background(), "open-access-token", primed, []OpenUploadPart{{PartNumber: 1, ETag: `"etag"`, Size: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if getTokenCalls != 1 || initMultipartCalls != 1 || completeCalls != 1 {
		t.Fatalf("calls get_token=%d init=%d complete=%d", getTokenCalls, initMultipartCalls, completeCalls)
	}
	if seenOpenAuth != "Bearer open-access-token" {
		t.Fatalf("open authorization=%q", seenOpenAuth)
	}
	if strings.Contains(seenAuth, "cookie") || !strings.Contains(seenAuth, "open-access-key") {
		t.Fatalf("authorization=%q", seenAuth)
	}
	if result.Uploaded != result.Size || result.Pickcode != "pc1" {
		t.Fatalf("result=%#v", result)
	}
}

func TestSignOpenOSSHeadersIncludesP115OSSDefaults(t *testing.T) {
	headers := signOpenOSSHeaders(openUploadToken{
		AccessKeyID:     "id",
		AccessKeySecret: "secret",
		SecurityToken:   "token",
	}, http.MethodPut, "https://fhnfile.oss-cn-shenzhen.aliyuncs.com/object?partNumber=1&uploadId=u", "fhnfile", nil)
	if _, ok := headers["content-md5"]; !ok {
		t.Fatalf("content-md5 missing: %#v", headers)
	}
	if _, ok := headers["content-type"]; !ok {
		t.Fatalf("content-type missing: %#v", headers)
	}
	if headers["content-md5"] != "" || headers["content-type"] != "" {
		t.Fatalf("unexpected default headers: %#v", headers)
	}
}

func TestOpenUploadOSSObjectURLUsesHTTPSForOpenEndpoint(t *testing.T) {
	objectURL, bucket, err := openUploadOSSObjectURL("http://oss-cn-shenzhen.aliyuncs.com", openUploadData{
		Bucket: "fhnfile",
		Object: "object-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	if bucket != "fhnfile" || objectURL != "https://fhnfile.oss-cn-shenzhen.aliyuncs.com/object-key" {
		t.Fatalf("bucket=%q objectURL=%q", bucket, objectURL)
	}
}

func TestOpenUploadFileDoesNotCallResumeForFreshUpload(t *testing.T) {
	var initCalls int
	var resumeCalls int
	var tokenCalls int
	var partCalls int
	var completeCalls int
	var initMultipartCalls int
	var initPreID string
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body []byte
		if request.Body != nil {
			body, _ = io.ReadAll(request.Body)
			if request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPut {
				partCalls++
				sum := md5.Sum(body)
				response := &http.Response{Header: make(http.Header), Request: request}
				response.StatusCode = http.StatusOK
				response.Header.Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
				response.Body = io.NopCloser(strings.NewReader(""))
				return response, nil
			}
		}
		response := &http.Response{Header: make(http.Header), Request: request}
		switch {
		case request.URL.Host == "proapi.115.com" && request.URL.Path == "/open/upload/init":
			initCalls++
			form, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatal(err)
			}
			initPreID = form.Get("preid")
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"data":{"status":1,"pick_code":"pc1","bucket":"actual-bucket","object":"object-key","callback":{"callback":"callback-body","callback_var":"callback-vars"}}}`))
			return response, nil
		case request.URL.Host == "proapi.115.com" && request.URL.Path == "/open/upload/resume":
			resumeCalls++
			t.Fatalf("resume should not be called for fresh upload")
			return nil, nil
		case request.URL.Host == "proapi.115.com" && request.URL.Path == "/open/upload/get_token":
			tokenCalls++
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"data":{"endpoint":"https://oss-cn-shenzhen.aliyuncs.com","AccessKeyId":"open-access-key","AccessKeySecret":"open-access-secret","SecurityToken":"open-security-token"}}`))
			return response, nil
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPost && request.URL.Query().Get("uploads") == "1":
			initMultipartCalls++
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`<InitiateMultipartUploadResult><UploadId>upload-id</UploadId></InitiateMultipartUploadResult>`))
			return response, nil
		case request.URL.Host == "actual-bucket.oss-cn-shenzhen.aliyuncs.com" && request.Method == http.MethodPost && request.URL.Query().Get("uploadId") == "upload-id":
			completeCalls++
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"state":true,"pick_code":"pc1"}`))
			return response, nil
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			return nil, nil
		}
	})}}
	tmp := t.TempDir()
	path := filepath.Join(tmp, "sample.bin")
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), 10*1024*1024+1), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := client.OpenUploadFile(context.Background(), "open-access-token", OpenUploadOptions{
		LocalPath: path,
		TargetCID: 1,
		PartSize:  10 * 1024 * 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	if initCalls != 1 || resumeCalls != 0 || tokenCalls != 1 || initMultipartCalls != 1 || completeCalls != 1 || partCalls != 2 {
		t.Fatalf("calls init=%d resume=%d token=%d multipart=%d part=%d complete=%d", initCalls, resumeCalls, tokenCalls, initMultipartCalls, partCalls, completeCalls)
	}
	if result.Pickcode != "pc1" || result.Size != int64(10*1024*1024+1) {
		t.Fatalf("result=%#v", result)
	}
	expectedPreID := sha1.Sum(bytes.Repeat([]byte("a"), int(openUploadPreIDSize)))
	if initPreID != strings.ToUpper(hex.EncodeToString(expectedPreID[:])) {
		t.Fatalf("preid=%q", initPreID)
	}
}

func TestOpenUploadTokenCachedByAccessToken(t *testing.T) {
	var tokenCalls int
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Body != nil {
			_, _ = io.Copy(io.Discard, request.Body)
		}
		if request.URL.Host == "proapi.115.com" && request.URL.Path == "/open/upload/get_token" {
			tokenCalls++
			response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"state":true,"data":{"endpoint":"https://oss-cn-shenzhen.aliyuncs.com","AccessKeyId":"open-access-key","AccessKeySecret":"open-access-secret","SecurityToken":"open-security-token"}}`)), Request: request}
			return response, nil
		}
		t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
		return nil, nil
	})}}
	first, err := client.openUploadTokenCached(context.Background(), "token-a")
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.openUploadTokenCached(context.Background(), "token-a")
	if err != nil {
		t.Fatal(err)
	}
	third, err := client.openUploadTokenCached(context.Background(), "token-b")
	if err != nil {
		t.Fatal(err)
	}
	if tokenCalls != 2 {
		t.Fatalf("token calls=%d", tokenCalls)
	}
	if first.AccessKeyID != second.AccessKeyID || third.AccessKeyID != first.AccessKeyID {
		t.Fatalf("unexpected tokens: %#v %#v %#v", first, second, third)
	}
}
