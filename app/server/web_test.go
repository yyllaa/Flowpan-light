package server

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
)

func TestObsoleteWebAssetIsRemovedAndRejected(t *testing.T) {
	webDir := t.TempDir()
	assetsDir := filepath.Join(webDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"subscription-panel.js", "sub115-account.js"} {
		if err := os.WriteFile(filepath.Join(assetsDir, name), []byte("obsolete"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	removeObsoleteWebAssets(webDir)
	for _, requestPath := range obsoleteWebAssetPaths {
		assetPath := filepath.Join(webDir, filepath.FromSlash(requestPath[1:]))
		if _, err := os.Stat(assetPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("废弃前端资源未删除 path=%s: %v", requestPath, err)
		}

		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, requestPath, nil)
		(&server{paths: core.Paths{WebDir: webDir}}).handleWeb(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("废弃前端资源状态码=%d，期望=%d path=%s", recorder.Code, http.StatusNotFound, requestPath)
		}
	}
}

func TestWebAssetPathsIncludePWAResources(t *testing.T) {
	for _, requestPath := range []string{"/manifest.webmanifest", "/service-worker.js", "/assets/pwa/icon-192.png"} {
		if !isWebAssetPath(requestPath) {
			t.Fatalf("PWA 资源未识别为静态文件: %s", requestPath)
		}
	}
}

func TestWebUsesRuntimeDiskAssetsByDefault(t *testing.T) {
	t.Setenv("FLOWPAN_WEB_DIR", "")
	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("disk-index"), 0o644); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	(&server{paths: core.Paths{WebDir: webDir}}).handleWeb(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d", recorder.Code)
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte("disk-index")) {
		t.Fatal("runtime disk web directory was ignored")
	}
}

func TestWebDiskOverrideIsExplicit(t *testing.T) {
	webDir := t.TempDir()
	runtimeWebDir := t.TempDir()
	t.Setenv("FLOWPAN_WEB_DIR", webDir)
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("disk-index"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeWebDir, "index.html"), []byte("runtime-index"), 0o644); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	(&server{paths: core.Paths{WebDir: runtimeWebDir}}).handleWeb(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d", recorder.Code)
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte("disk-index")) {
		t.Fatal("explicit disk web override was ignored")
	}
}
