package p115

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestOpenVideoReadEndpointsUseOfficialPaths(t *testing.T) {
	var paths []string
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet || request.URL.Host != "proapi.115.com" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			if got := request.Header.Get("Authorization"); got != "Bearer token-1" {
				t.Fatalf("Authorization=%q, want Bearer token-1", got)
			}
			if got := request.URL.Query().Get("pick_code"); got != "pc-1" {
				t.Fatalf("pick_code=%q, want pc-1", got)
			}
			paths = append(paths, request.URL.Path)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{}}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenVideoPlay(context.Background(), " token-1 ", " pc-1 "); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenVideoSubtitle(context.Background(), "token-1", "pc-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenVideoHistory(context.Background(), "token-1", "pc-1"); err != nil {
		t.Fatal(err)
	}
	want := []string{"/open/video/play", "/open/video/subtitle", "/open/video/history"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths=%v, want %v", paths, want)
	}
}

func TestOpenVideoWriteEndpointsUseOfficialForms(t *testing.T) {
	type seenRequest struct {
		path string
		form url.Values
	}
	var seen []seenRequest
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost || request.URL.Host != "proapi.115.com" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			if got := request.Header.Get("Authorization"); got != "Bearer token-1" {
				t.Fatalf("Authorization=%q, want Bearer token-1", got)
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			form, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("parse request body: %v", err)
			}
			seen = append(seen, seenRequest{path: request.URL.Path, form: form})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":[]}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenVideoSaveHistory(context.Background(), "token-1", OpenVideoHistoryOptions{
		Pickcode: " pc-1 ",
		Time:     12,
		WatchEnd: 9,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenVideoPush(context.Background(), "token-1", OpenVideoPushOptions{
		Pickcode: "pc-1",
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 {
		t.Fatalf("requests=%d, want 2", len(seen))
	}
	if seen[0].path != "/open/video/history" ||
		seen[0].form.Get("pick_code") != "pc-1" ||
		seen[0].form.Get("time") != "12" ||
		seen[0].form.Get("watch_end") != "1" {
		t.Fatalf("unexpected history request: %+v", seen[0])
	}
	if seen[1].path != "/open/video/video_push" ||
		seen[1].form.Get("pick_code") != "pc-1" ||
		seen[1].form.Get("op") != "vip_push" {
		t.Fatalf("unexpected push request: %+v", seen[1])
	}
}
