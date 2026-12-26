package wopan

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRenameVersionReceipts(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	encrypted, err := aesEncrypt(`{"version":6}`, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		data any
		want string
	}{
		{"number", 2, "2"},
		{"quoted", "2", "2"},
		{"quotedLonger", "12", "12"},
		{"object", map[string]any{"fileVersion": "5"}, "5"},
		{"encrypted", encrypted, "6"},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"RSP": map[string]any{"RSP_CODE": "0000", "DATA": test.data}})
			}))
			defer srv.Close()
			client := New(Config{BaseURL: srv.URL, AccessToken: token})
			version, err := client.Rename(t.Context(), SpacePersonal, "fid", "new", false, "", "", "1")
			if err != nil || version != test.want {
				t.Fatalf("version=%q, want %q, err=%v", version, test.want, err)
			}
		})
	}
}

func TestReadRejectsPlainStringReceipt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"RSP":{"RSP_CODE":"0000","DATA":"12"}}`))
	}))
	defer srv.Close()
	client := New(Config{BaseURL: srv.URL, AccessToken: "0123456789abcdef0123456789abcdef"})
	if _, err := client.dispatcher(t.Context(), "wohome", "QueryAllFiles", nil, true); err == nil {
		t.Fatal("list accepted a plain version string")
	}
}
