package server

import (
	"net/http"
	"sync"
	"time"

	"flowpan/app/core"

	enginetypes "github.com/zishang520/engine.io/v2/types"
	"github.com/zishang520/socket.io/v2/socket"
)

const audiobookshelfSocketPath = audiobookshelfBasePath + "/socket.io/"
const audiobookshelfRootSocketPath = "/socket.io/"

type audiobookshelfSocket struct {
	auth      *audiobookshelfAuth
	io        *socket.Server
	handler   http.Handler
	closeOnce sync.Once
}

func newAudiobookshelfSocket(auth *audiobookshelfAuth) *audiobookshelfSocket {
	opts := socket.DefaultServerOptions()
	opts.SetPath(audiobookshelfSocketPath)
	opts.SetServeClient(false)
	opts.SetAllowEIO3(false)
	opts.SetTransports(enginetypes.NewSet("polling", "websocket"))
	opts.SetPingInterval(25 * time.Second)
	opts.SetPingTimeout(20 * time.Second)

	io := socket.NewServer(nil, opts)
	server := &audiobookshelfSocket{auth: auth, io: io}
	_ = io.On("connection", server.onConnection)
	server.handler = io.ServeHandler(nil)
	return server
}

func (s *audiobookshelfSocket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != audiobookshelfSocketPath {
		http.NotFound(w, r)
		return
	}
	s.handler.ServeHTTP(w, r)
}

func (s *audiobookshelfSocket) ServeRootHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != audiobookshelfRootSocketPath {
		http.NotFound(w, r)
		return
	}
	request := r.Clone(r.Context())
	request.URL.Path = audiobookshelfSocketPath
	request.RequestURI = audiobookshelfSocketPath
	if request.URL.RawQuery != "" {
		request.RequestURI += "?" + request.URL.RawQuery
	}
	s.handler.ServeHTTP(w, request)
}

func (s *audiobookshelfSocket) onConnection(args ...any) {
	if len(args) == 0 {
		return
	}
	client, ok := args[0].(*socket.Socket)
	if !ok {
		return
	}
	_ = client.On("auth", func(args ...any) {
		s.authenticate(client, args...)
	})
}

func (s *audiobookshelfSocket) authenticate(client *socket.Socket, args ...any) {
	if len(args) == 0 {
		s.reject(client)
		return
	}
	token, ok := args[0].(string)
	if !ok || token == "" {
		s.reject(client)
		return
	}

	cfg, err := core.LoadConfig(s.auth.paths)
	if err != nil || !authConfigured(cfg) || s.auth.validateToken(cfg, token, audiobookshelfAccessPurpose) != nil {
		s.reject(client)
		return
	}

	userID := audiobookshelfUserID(cfg.AuthUsername)
	client.Join(socket.Room(userID))
	user := audiobookshelfSocketUser(cfg)
	onlineUser := audiobookshelfSocketUser(cfg)
	onlineUser["connections"] = 1
	_ = s.io.To(socket.Room(userID)).Emit("user_online", user)
	_ = client.Emit("init", map[string]any{
		"userId":      userID,
		"username":    cfg.AuthUsername,
		"usersOnline": []any{onlineUser},
	})
}

func (s *audiobookshelfSocket) reject(client *socket.Socket) {
	_ = client.Emit("auth_failed", map[string]any{"message": "Invalid token"})
	client.Disconnect(true)
}

func (s *audiobookshelfSocket) EmitProgress(userID string, payload any) error {
	return s.io.To(socket.Room(userID)).Emit("user_item_progress_updated", payload)
}

func (s *audiobookshelfSocket) EmitUserUpdated(userID string, payload any) error {
	return s.io.To(socket.Room(userID)).Emit("user_updated", payload)
}

func (s *audiobookshelfSocket) Close() {
	s.closeOnce.Do(func() {
		s.io.Close(nil)
	})
}

func audiobookshelfSocketUser(cfg core.Config) map[string]any {
	return map[string]any{
		"id":       audiobookshelfUserID(cfg.AuthUsername),
		"username": cfg.AuthUsername,
		"type":     "root",
		"isActive": true,
	}
}
