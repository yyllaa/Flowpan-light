package p115

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoginStatusWithBaseURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Fatalf("path=%q", r.URL.Path)
		}
		if got := r.URL.Query().Get("ct"); got != "guide" {
			t.Fatalf("ct=%q", got)
		}
		if got := r.URL.Query().Get("ac"); got != "status" {
			t.Fatalf("ac=%q", got)
		}
		_, _ = w.Write([]byte(`{"state":true}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true

	ok, err := client.loginStatusWithBaseURL(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected logged in status")
	}
}

func TestLoginRenewalWithBaseURLUsesSafeAppPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/app/1.0/web/1.0/login/renewal"; r.URL.Path != want {
			t.Fatalf("path=%q want=%q", r.URL.Path, want)
		}
		_, _ = w.Write([]byte(`{"state":true}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true

	ok, err := client.loginRenewalWithBaseURL(context.Background(), "web/../../bad", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected renewal check to report an active session")
	}
}

func TestLoginDevicesWithBaseURLUsesAppPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/app/1.0/ipad/1.0/login_log/login_devices"; r.URL.Path != want {
			t.Fatalf("path=%q want=%q", r.URL.Path, want)
		}
		_, _ = w.Write([]byte(`{"state":true,"data":{"list":[]}}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true

	resp, err := client.loginDevicesWithBaseURL(context.Background(), "ipad", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !boolValue(resp, "state") {
		t.Fatal("expected state=true")
	}
}

func TestLoginLogWithBaseURLClampsPagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/app/1.0/web/1.0/login_log/log"; r.URL.Path != want {
			t.Fatalf("path=%q want=%q", r.URL.Path, want)
		}
		if got := r.URL.Query().Get("start"); got != "0" {
			t.Fatalf("start=%q", got)
		}
		if got := r.URL.Query().Get("limit"); got != "100" {
			t.Fatalf("limit=%q", got)
		}
		_, _ = w.Write([]byte(`{"state":true,"data":{"list":[]}}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true

	if _, err := client.loginLogWithBaseURL(context.Background(), "web/../../bad", -1, 1000, server.URL); err != nil {
		t.Fatal(err)
	}
}
