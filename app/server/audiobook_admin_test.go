package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAudiobookConfigEndpoint(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/audiobooks/config", strings.NewReader(`{"enabled":false,"root":"","scan_interval_minutes":30,"show_authors":false}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.handleAudiobookConfig(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected POST status %d: %s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	s.handleAudiobookConfig(recorder, httptest.NewRequest(http.MethodGet, "/api/audiobooks/config", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"scan_interval_minutes":30`) || !strings.Contains(recorder.Body.String(), `"show_authors":false`) {
		t.Fatalf("unexpected GET response %d: %s", recorder.Code, recorder.Body.String())
	}
}
