package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

type audiobookshelfSocketTestHandshake struct {
	SID          string   `json:"sid"`
	Upgrades     []string `json:"upgrades"`
	PingInterval int64    `json:"pingInterval"`
	PingTimeout  int64    `json:"pingTimeout"`
}

func TestAudiobookshelfSocketEngineIOV4Handshake(t *testing.T) {
	_, _, _, client, endpoint := newAudiobookshelfSocketTestServer(t)
	handshake := audiobookshelfSocketTestHandshakeRequest(t, client, endpoint)

	if handshake.SID == "" {
		t.Fatal("Engine.IO handshake did not return a sid")
	}
	if handshake.PingInterval != 25_000 || handshake.PingTimeout != 20_000 {
		t.Fatalf("heartbeat interval=%d timeout=%d", handshake.PingInterval, handshake.PingTimeout)
	}
	if !containsString(handshake.Upgrades, "websocket") {
		t.Fatalf("websocket upgrade missing: %#v", handshake.Upgrades)
	}
}

func TestAudiobookshelfSocketInvalidAuth(t *testing.T) {
	_, _, _, client, endpoint := newAudiobookshelfSocketTestServer(t)
	pollURL := audiobookshelfSocketTestConnect(t, client, endpoint)

	status, body := audiobookshelfSocketTestRequest(t, client, http.MethodPost, pollURL, `42["auth","invalid"]`)
	if status != http.StatusOK {
		t.Fatalf("auth POST code=%d body=%s", status, body)
	}
	body = audiobookshelfSocketTestPoll(t, client, pollURL, `"auth_failed"`, `"Invalid token"`)
	if !enginePayloadHasPacket(body, "41") && !enginePayloadHasPacket(body, "1") {
		status, next := audiobookshelfSocketTestRequest(t, client, http.MethodGet, pollURL, "")
		if status == http.StatusOK {
			body += "\x1e" + next
		}
	}
	if !enginePayloadHasPacket(body, "41") && !enginePayloadHasPacket(body, "1") {
		t.Fatalf("auth failure did not disconnect the socket: %q", body)
	}
}

func TestAudiobookshelfSocketBasePathHandler(t *testing.T) {
	_, _, _, client, endpoint := newAudiobookshelfSocketTestServer(t)
	if handshake := audiobookshelfSocketTestHandshakeRequest(t, client, endpoint); handshake.SID == "" {
		t.Fatal("base path handshake did not return a sid")
	}

	rootEndpoint := strings.Replace(endpoint, audiobookshelfSocketPath, "/socket.io/", 1)
	if handshake := audiobookshelfSocketTestHandshakeRequest(t, client, rootEndpoint); handshake.SID == "" {
		t.Fatal("root path handshake did not return a sid")
	}

	status, body := audiobookshelfSocketTestRequest(t, client, http.MethodGet, endpoint+"socket.io.js", "")
	if status != http.StatusNotFound {
		t.Fatalf("Socket.IO client asset code=%d body=%q", status, body)
	}
}

func TestAudiobookshelfSocketUserRoomEvents(t *testing.T) {
	sockets, auth, cfg, client, endpoint := newAudiobookshelfSocketTestServer(t)
	pollURL := audiobookshelfSocketTestConnect(t, client, endpoint)
	token := auth.issueToken(cfg, audiobookshelfAccessPurpose, auth.now().Add(time.Hour))

	status, body := audiobookshelfSocketTestRequest(t, client, http.MethodPost, pollURL, `42["auth","`+token+`"]`)
	if status != http.StatusOK {
		t.Fatalf("auth POST code=%d body=%s", status, body)
	}
	userID := audiobookshelfUserID(cfg.AuthUsername)
	_ = audiobookshelfSocketTestPoll(t, client, pollURL, `"user_online"`, `"init"`, userID)

	if err := sockets.EmitProgress(userID, map[string]any{"id": "progress-1"}); err != nil {
		t.Fatal(err)
	}
	if err := sockets.EmitUserUpdated(userID, map[string]any{
		"id": userID, "mediaProgress": []any{map[string]any{"libraryItemId": "book-1"}},
		"bookmarks": []any{map[string]any{"libraryItemId": "book-1", "time": 1.25}},
	}); err != nil {
		t.Fatal(err)
	}
	audiobookshelfSocketTestPoll(t, client, pollURL, `"user_item_progress_updated"`, `"user_updated"`, `"mediaProgress"`, `"bookmarks"`)
}

func newAudiobookshelfSocketTestServer(t *testing.T) (*audiobookshelfSocket, *audiobookshelfAuth, core.Config, *http.Client, string) {
	t.Helper()
	auth, cfg := newAudiobookshelfTestAuth(t)
	sockets := newAudiobookshelfSocket(auth)
	mux := http.NewServeMux()
	mux.Handle(audiobookshelfRootSocketPath, http.HandlerFunc(sockets.ServeRootHTTP))
	mux.Handle(audiobookshelfSocketPath, sockets)
	server := httptest.NewServer(mux)
	client := server.Client()
	client.Timeout = 2 * time.Second
	t.Cleanup(func() {
		sockets.Close()
		server.Close()
	})
	return sockets, auth, cfg, client, server.URL + audiobookshelfSocketPath
}

func audiobookshelfSocketTestHandshakeRequest(t *testing.T, client *http.Client, endpoint string) audiobookshelfSocketTestHandshake {
	t.Helper()
	status, body := audiobookshelfSocketTestRequest(t, client, http.MethodGet, endpoint+"?EIO=4&transport=polling", "")
	if status != http.StatusOK || !strings.HasPrefix(body, "0") {
		t.Fatalf("Engine.IO handshake code=%d body=%q", status, body)
	}
	var handshake audiobookshelfSocketTestHandshake
	if err := json.Unmarshal([]byte(body[1:]), &handshake); err != nil {
		t.Fatalf("decode Engine.IO handshake: %v body=%q", err, body)
	}
	return handshake
}

func audiobookshelfSocketTestConnect(t *testing.T, client *http.Client, endpoint string) string {
	t.Helper()
	handshake := audiobookshelfSocketTestHandshakeRequest(t, client, endpoint)
	pollURL := endpoint + "?EIO=4&transport=polling&sid=" + handshake.SID
	status, body := audiobookshelfSocketTestRequest(t, client, http.MethodPost, pollURL, "40")
	if status != http.StatusOK {
		t.Fatalf("Socket.IO connect POST code=%d body=%q", status, body)
	}
	status, body = audiobookshelfSocketTestRequest(t, client, http.MethodGet, pollURL, "")
	if status != http.StatusOK || !strings.Contains(body, "40") {
		t.Fatalf("Socket.IO connect poll code=%d body=%q", status, body)
	}
	return pollURL
}

func audiobookshelfSocketTestRequest(t *testing.T, client *http.Client, method string, target string, body string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		request.Header.Set("Content-Type", "text/plain; charset=UTF-8")
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(payload)
}

func audiobookshelfSocketTestPoll(t *testing.T, client *http.Client, pollURL string, required ...string) string {
	t.Helper()
	var payload strings.Builder
	for attempt := 0; attempt < len(required)+2; attempt++ {
		status, packet := audiobookshelfSocketTestRequest(t, client, http.MethodGet, pollURL, "")
		if status != http.StatusOK {
			t.Fatalf("Socket.IO poll code=%d body=%q", status, packet)
		}
		if payload.Len() > 0 {
			payload.WriteByte('\x1e')
		}
		payload.WriteString(packet)
		combined := payload.String()
		complete := true
		for _, target := range required {
			if !strings.Contains(combined, target) {
				complete = false
				break
			}
		}
		if complete {
			return combined
		}
	}
	t.Fatalf("Socket.IO poll missing %q in %q", required, payload.String())
	return ""
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func enginePayloadHasPacket(payload string, target string) bool {
	for _, packet := range strings.Split(payload, "\x1e") {
		if packet == target {
			return true
		}
	}
	return false
}
