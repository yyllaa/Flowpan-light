package p115

import (
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPointsSignToken(t *testing.T) {
	userID := int64(123456)
	tokenTime := int64(1783000000)
	want := fmt.Sprintf("%x", sha1.Sum([]byte("123456-Points_Sign@#115-1783000000")))
	if got := pointsSignToken(userID, tokenTime); got != want {
		t.Fatalf("pointsSignToken()=%q, want %q", got, want)
	}
}

func TestNormalizePointsSignResult(t *testing.T) {
	got := normalizePointsSignResult(map[string]any{
		"data": map[string]any{
			"continuous_days": float64(7),
			"points_num":      "5",
			"message":         "ok",
		},
	})
	if !got.Signed || got.Message != "ok" || got.SignCount != 7 || got.Points != 5 {
		t.Fatalf("normalizePointsSignResult()=%+v", got)
	}
}

func TestPointsSignAppForDevice(t *testing.T) {
	tests := []struct {
		device string
		app    string
	}{
		{device: "os_mac", app: "android"},
		{device: "qipad", app: "ios"},
		{device: "android", app: "android"},
	}
	for _, tt := range tests {
		app, _, err := pointsSignAppForDevice(tt.device)
		if err != nil {
			t.Fatalf("pointsSignAppForDevice(%q) error=%v", tt.device, err)
		}
		if app != tt.app {
			t.Fatalf("pointsSignAppForDevice(%q) app=%q, want %q", tt.device, app, tt.app)
		}
	}
}

func TestPointsSignWithDeviceFallsBackToAndroidWhenIOSNeedsLogin(t *testing.T) {
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	postDone := false
	var paths []string
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.Method+" "+request.URL.Path)
		body := `{"state":true,"data":{"is_sign_today":false}}`
		if strings.Contains(request.URL.Path, "/ios/") {
			body = `{"state":false,"code":99,"msg":"请重新登录"}`
		} else if request.Method == http.MethodPost {
			postDone = true
			body = `{"state":true,"msg":"签到成功","data":{"points_num":12,"continuous_days":7}}`
		} else if postDone {
			body = `{"state":true,"data":{"is_sign_today":true,"continuous_days":7}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    request,
		}, nil
	})

	result, err := client.PointsSignWithDevice(context.Background(), "ipad")
	if err != nil {
		t.Fatal(err)
	}
	if result.Device != "android" || result.App != "android" || !result.Verified || result.SignCount != 7 || result.Points != 12 {
		t.Fatalf("fallback result mismatch: %+v", result)
	}
	want := []string{
		"GET /ios/2.0/user/points_sign",
		"GET /android/2.0/user/points_sign",
		"POST /android/2.0/user/points_sign",
		"GET /android/2.0/user/points_sign",
	}
	if strings.Join(paths, "\n") != strings.Join(want, "\n") {
		t.Fatalf("request paths mismatch:\n%s", strings.Join(paths, "\n"))
	}
}
