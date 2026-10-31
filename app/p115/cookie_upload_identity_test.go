package p115

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crypto/md5"
)

// The upload-session pickcode differs from the final download pickcode.
// Numeric file IDs are larger than float64's exact integer range.
func TestCookieUploadCallbackFinalIdentity(t *testing.T) {
	for _, multipart := range []bool{false, true} {
		t.Run(fmt.Sprintf("multipart=%t", multipart), func(t *testing.T) {
			c, err := NewClient()
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "payload.bin")
			content := []byte("identity-regression")
			if err = os.WriteFile(file, content, 0600); err != nil {
				t.Fatal(err)
			}
			c.uploadToken = openUploadToken{Endpoint: "https://oss-cn-shenzhen.aliyuncs.com", AccessKeyID: "fixture", AccessKeySecret: "fixture", SecurityToken: "fixture"}
			c.uploadTokenExpiresAt = time.Now().Add(time.Hour)
			c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body := ""
				headers := make(http.Header)
				switch {
				case req.URL.Path == "/3.0/resumeupload.php":
					body = `{"state":true,"bucket":"fixture-bucket","object":"object","pickcode":"temporary-session-pc","callback":{"callback":"fixture","callback_var":"fixture"}}`
				case req.Method == http.MethodGet:
					body = `<ListPartsResult><IsTruncated>false</IsTruncated></ListPartsResult>`
				case req.Method == http.MethodPut && multipart:
					b, _ := io.ReadAll(req.Body)
					headers.Set("ETag", fmt.Sprintf(`"%x"`, md5.Sum(b)))
				case req.Method == http.MethodPut || req.Method == http.MethodPost:
					body = `{"state":true,"data":{"file_id":3547622739063866457,"pick_code":"permanent-download-pc"}}`
				default:
					t.Fatal("unexpected request")
				}
				return &http.Response{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})
			o := CookieUploadOptions{LocalPath: file, Name: "payload.bin", TargetCID: 10, Pickcode: "temporary-session-pc", Callback: map[string]string{"callback": "fixture", "callback_var": "fixture"}}
			if multipart {
				o.UploadID = "existing-session"
			}
			var last CookieUploadState
			o.State = func(s CookieUploadState) { last = s }
			r, err := c.CookieUploadFile(context.Background(), o)
			if err != nil {
				t.Fatal(err)
			}
			if r.FileID != 3547622739063866457 || r.Pickcode != "permanent-download-pc" || last.Pickcode != r.Pickcode {
				t.Fatalf("final identity not preserved: file_id=%d final_pickcode=%t terminal_state_pickcode=%t", r.FileID, r.Pickcode == "permanent-download-pc", last.Pickcode == "permanent-download-pc")
			}
			t.Logf("CALLBACK_IDENTITY multipart=%t nested_ID=EXACT final_pickcode=PASS terminal_receipt=PASS", multipart)
		})
	}
}

func TestCookieUploadPickcodeFillsMissingParent(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	pc := "ecjq9ichwfvczcypt"
	id := FileIDFromPickcode(pc)
	if id <= 0 {
		t.Fatal("fixture pickcode")
	}
	requests := 0
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		body := ""
		switch req.URL.Path {
		case "/files/file":
			body = fmt.Sprintf(`{"state":true,"data":[{"file_id":"%d","file_name":"lost.bin","file_size":"310217","sha1":"%s","pick_code":"%s"}]}`, id, strings.Repeat("a", 40), pc)
		case "/category/get":
			body = fmt.Sprintf(`{"state":true,"data":{"file_id":"%d","file_name":"lost.bin","parent_id":"1234567890123456789","is_dir":false,"sha1":"%s"}}`, id, strings.Repeat("a", 40))
		default:
			t.Fatal("unexpected directory scan")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	e, err := c.WebInfoByPickcode(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || e.ParentID != 1234567890123456789 || e.Size != 310217 || e.ID != id || e.IsDir {
		t.Fatalf("targeted identity incorrect: requests=%d parent=%d size=%d id_match=%t dir=%t", requests, e.ParentID, e.Size, e.ID == id, e.IsDir)
	}
	t.Log("PICKCODE_IDENTITY skim=1 targeted_info=1 directory_lists=0 exact_byte_size=PASS parent=PASS")
}
