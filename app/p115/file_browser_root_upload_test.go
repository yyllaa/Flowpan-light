package p115

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestFileBrowserRootUploadValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "root.bin")
	if e := os.WriteFile(path, []byte("root-upload"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, open := range []bool{false, true} {
		t.Run(map[bool]string{false: "cookie", true: "open"}[open], func(t *testing.T) {
			c, e := NewClient()
			if e != nil {
				t.Fatal(e)
			}
			calls := 0
			sentinel := errors.New("fixture-network-reached")
			c.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { calls++; return nil, sentinel })
			for _, cid := range []int64{0, -1} {
				calls = 0
				if open {
					_, e = c.OpenUploadFile(context.Background(), "fixture", OpenUploadOptions{LocalPath: path, TargetCID: cid})
				} else {
					_, e = c.CookieUploadFile(context.Background(), CookieUploadOptions{LocalPath: path, TargetCID: cid})
				}
				if cid == 0 && (calls != 1 || !errors.Is(e, sentinel)) {
					t.Fatalf("root rejected before upload: requests=%d error=%v", calls, e)
				}
				if cid < 0 && (calls != 0 || e == nil) {
					t.Fatal("negative parent accepted")
				}
			}
		})
	}
	if cookieUploadTarget(0) != "U_1_0" {
		t.Fatal("root resume target lost")
	}
	payload := rapidUploadPayload(UploadInfo{UserID: 1, UserKey: "fixture"}, RapidUploadOptions{Name: "root.bin", TargetCID: 0}, "", "")
	if payload["target"] != "U_1_0" {
		t.Fatal("root target not encoded")
	}
	t.Log("ROOT_UPLOAD_OK cookie_root=network open_root=network negative=rejected root_target=U_1_0 real_cloud_requests=0")
}
