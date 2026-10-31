package p115

import (
	"bytes"
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCookieUploadFileResumeSkipsConfirmedParts(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.LoadCookieString("UID=1_A1_1; CID=fixture"); err != nil {
		t.Fatal(err)
	}
	content := append(bytes.Repeat([]byte("a"), int(cookieUploadMinPartSize)), []byte("newpart")...)
	file := filepath.Join(t.TempDir(), "resume.bin")
	if err = os.WriteFile(file, content, 0600); err != nil {
		t.Fatal(err)
	}
	c.uploadToken = openUploadToken{Endpoint: "https://oss-cn-shenzhen.aliyuncs.com", AccessKeyID: "fixture", AccessKeySecret: "fixture", SecurityToken: "fixture"}
	c.uploadTokenExpiresAt = time.Now().Add(time.Hour)
	resume, list, put, complete := 0, 0, 0, 0
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := ""
		status := 200
		header := make(http.Header)
		switch {
		case req.URL.Path == "/3.0/resumeupload.php":
			resume++
			body = `{"state":true,"bucket":"fixture-bucket","object":"object","pickcode":"fixture-pc","callback":{"callback":"fixture-callback","callback_var":"fixture-vars"}}`
		case req.URL.Host == "fixture-bucket.oss-cn-shenzhen.aliyuncs.com" && req.Method == http.MethodGet:
			list++
			if req.URL.Query().Get("uploadId") != "existing-upload" {
				t.Fatal("new upload ID")
			}
			body = fmt.Sprintf(`<ListPartsResult><IsTruncated>false</IsTruncated><Part><PartNumber>1</PartNumber><ETag>"old"</ETag><Size>%d</Size></Part></ListPartsResult>`, cookieUploadMinPartSize)
		case req.URL.Host == "fixture-bucket.oss-cn-shenzhen.aliyuncs.com" && req.Method == http.MethodPut:
			put++
			b, _ := io.ReadAll(req.Body)
			if string(b) != "newpart" || req.URL.Query().Get("partNumber") != "2" {
				t.Fatal("confirmed bytes resent", len(b), req.URL)
			}
			header.Set("ETag", fmt.Sprintf(`"%x"`, md5.Sum(b)))
		case req.URL.Host == "fixture-bucket.oss-cn-shenzhen.aliyuncs.com" && req.Method == http.MethodPost && req.URL.Query().Get("uploadId") == "existing-upload":
			complete++
			body = `{"state":true,"file_id":"501","pick_code":"fixture-pc"}`
		default:
			t.Fatalf("unexpected fresh-init/request %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	var last CookieUploadState
	r, err := c.CookieUploadFile(context.Background(), CookieUploadOptions{LocalPath: file, Name: "resume.bin", TargetCID: 10, PartSize: cookieUploadMinPartSize, UploadID: "existing-upload", Pickcode: "fixture-pc", Callback: map[string]string{"callback": "fixture-callback", "callback_var": "fixture-vars"}, State: func(s CookieUploadState) { last = s }})
	if err != nil {
		t.Fatal(err)
	}
	if resume != 1 || list != 1 || put != 1 || complete != 1 || r.FileID != 501 || last.UploadID != "existing-upload" || last.Uploaded != int64(len(content)) {
		t.Fatal(resume, list, put, complete, r, last)
	}
	t.Log("SDK_MULTIPART_RESUME fresh_init=0 resume=1 list_parts=1 confirmed_bytes_resent=0 new_bytes=7 complete=1 same_upload_id=YES")
}
