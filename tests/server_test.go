package tests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/server"
)

func TestCoreConfigEndpoint(t *testing.T) {
	tempDir := t.TempDir()
	handler, err := server.New(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/config/core", nil)
	req.AddCookie(testAuthCookie(t, handler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码不正确: %d", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if int(payload["code"].(float64)) != 200 {
		t.Fatalf("接口返回异常: %v", payload)
	}
}

func TestLocalDirsEndpoint(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(tempDir, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler, err := server.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/local/dirs?path="+tempDir, nil)
	req.AddCookie(testAuthCookie(t, handler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码不正确: %d", rec.Code)
	}
	var payload struct {
		Code int `json:"code"`
		Data struct {
			Items []struct {
				Name     string `json:"name"`
				Type     string `json:"type"`
				IsDir    bool   `json:"is_dir"`
				Size     int64  `json:"size"`
				SizeText string `json:"size_text"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Code != 200 || len(payload.Data.Items) != 2 || payload.Data.Items[0].Name != "child" || !payload.Data.Items[0].IsDir {
		t.Fatalf("目录列表异常: %+v", payload)
	}
	if payload.Data.Items[1].Name != "file.txt" || payload.Data.Items[1].Type != "file" || payload.Data.Items[1].Size != 1 || payload.Data.Items[1].SizeText == "" {
		t.Fatalf("目录列表异常: %+v", payload)
	}
}

func testAuthCookie(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	body := `{"username":"admin","password":"test-password"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth setup status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "flowpan_session" {
			return cookie
		}
	}
	t.Fatal("auth setup did not return session cookie")
	return nil
}
