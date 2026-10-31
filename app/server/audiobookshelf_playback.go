package server

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

const audiobookshelfLibraryID = "flowpan-audiobooks"

const (
	maxSeekableAudiobookArchiveTracks = 500
	maxSeekableAudiobookArchiveBytes  = int64(8 << 30)
)

var errAudiobookshelfInvalidProgress = errors.New("invalid progress")

type audiobookshelfPlayback struct {
	cloudURL       func(context.Context, audiobook.Track) (string, error)
	auth           *audiobookshelfAuth
	open           func() (*audiobook.Store, error)
	logf           func(string, string, ...any)
	storeMu        sync.Mutex
	store          *audiobook.Store
	now            func() time.Time
	onProgress     func(string, any)
	onUserUpdated  func(string, any)
	archiveSlots   chan struct{}
	sessionTrackMu sync.RWMutex
	sessionTracks  map[string]audiobookshelfSessionTrackIndex
}

type audiobookshelfSessionTrackIndex struct {
	boundaries []audiobook.TrackBoundary
	expiresAt  time.Time
}

type audiobookshelfPlayRequest struct {
	DeviceInfo         map[string]any     `json:"deviceInfo"`
	ForceDirectPlay    audiobookshelfFlag `json:"forceDirectPlay"`
	ForceTranscode     audiobookshelfFlag `json:"forceTranscode"`
	SupportedMimeTypes []string           `json:"supportedMimeTypes"`
	MediaPlayer        string             `json:"mediaPlayer"`
}

type audiobookshelfFlag bool

func (f *audiobookshelfFlag) UnmarshalJSON(data []byte) error {
	switch strings.ToLower(strings.TrimSpace(string(data))) {
	case "true", "1", `"1"`, `"true"`:
		*f = true
	case "false", "0", "null", `""`, `"0"`, `"false"`:
		*f = false
	default:
		return fmt.Errorf("invalid playback flag")
	}
	return nil
}

type audiobookshelfProgressRequest struct {
	LibraryItemID                 string   `json:"libraryItemId,omitempty"`
	EpisodeID                     string   `json:"episodeId,omitempty"`
	Duration                      *float64 `json:"duration"`
	Progress                      *float64 `json:"progress"`
	CurrentTime                   *float64 `json:"currentTime"`
	IsFinished                    *bool    `json:"isFinished"`
	HideFromContinueListening     *bool    `json:"hideFromContinueListening"`
	LastUpdate                    *int64   `json:"lastUpdate"`
	MarkAsFinishedTimeRemaining   *float64 `json:"markAsFinishedTimeRemaining"`
	MarkAsFinishedPercentComplete *float64 `json:"markAsFinishedPercentComplete"`
}

type audiobookshelfBookmarkRequest struct {
	Time  *float64 `json:"time"`
	Title string   `json:"title"`
}

type audiobookshelfSessionSyncRequest struct {
	CurrentTime  *float64 `json:"currentTime"`
	TimeListened *float64 `json:"timeListened"`
	Duration     *float64 `json:"duration"`
}

type audiobookshelfLocalSession struct {
	ID            string         `json:"id"`
	UserID        string         `json:"userId"`
	LibraryItemID string         `json:"libraryItemId"`
	TrackID       string         `json:"trackId"`
	CurrentTime   float64        `json:"currentTime"`
	Duration      float64        `json:"duration"`
	MediaPlayer   string         `json:"mediaPlayer"`
	DeviceInfo    map[string]any `json:"deviceInfo"`
	StartedAt     int64          `json:"startedAt"`
	UpdatedAt     int64          `json:"updatedAt"`
}

func newAudiobookshelfPlayback(auth *audiobookshelfAuth, store *audiobook.Store) *audiobookshelfPlayback {
	playback := &audiobookshelfPlayback{
		auth: auth, store: store, now: time.Now, archiveSlots: make(chan struct{}, 1),
		sessionTracks: make(map[string]audiobookshelfSessionTrackIndex),
	}
	if auth != nil && auth.now != nil {
		playback.now = auth.now
	}
	return playback
}

// newAudiobookshelfPlaybackHandler returns one handler that can be mounted both
// under the stripped Audiobookshelf mux and at the public session path.
func (s *server) newAudiobookshelfPlaybackHandler() *audiobookshelfPlayback {
	handler := newAudiobookshelfPlayback(s.audiobookshelfAuth, nil)
	handler.open = s.audiobookService
	handler.cloudURL = func(ctx context.Context, track audiobook.Track) (string, error) {
		f, err := s.flowpanService()
		if err != nil {
			return "", err
		}
		return f.AudiobookCloudURL(ctx, track)
	}
	handler.logf = s.appendRuntimeLogThrottled
	handler.onProgress = func(userID string, payload any) {
		if s.audiobookshelfSocket != nil {
			_ = s.audiobookshelfSocket.EmitProgress(userID, payload)
		}
	}
	handler.onUserUpdated = func(userID string, payload any) {
		if s.audiobookshelfSocket != nil {
			_ = s.audiobookshelfSocket.EmitUserUpdated(userID, payload)
		}
	}
	return handler
}

func (p *audiobookshelfPlayback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestPath := audiobookshelfRoutePath(r.URL.Path)
	if isAudiobookshelfAuthRoute(requestPath) {
		p.auth.ServeHTTP(w, r)
		return
	}
	parts := audiobookshelfPathParts(requestPath)
	if len(parts) == 5 && parts[0] == "public" && parts[1] == "session" && parts[3] == "track" {
		if err := p.ensureStore(); err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		p.handlePublicTrack(w, r, parts[2], parts[4])
		return
	}
	if len(parts) == 4 && parts[0] == "api" && parts[1] == "items" && parts[3] == "cover" &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if err := p.ensureStore(); err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		p.handleCover(w, r, parts[2])
		return
	}
	if p.auth == nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	cfg, token, ok := p.auth.authenticateAccess(w, r)
	if !ok {
		return
	}
	userID := audiobookshelfUserID(cfg.AuthUsername)
	if len(parts) == 2 && parts[0] == "api" && parts[1] == "me" {
		p.handleMe(w, r, cfg, token)
		return
	}
	if len(parts) == 3 && parts[0] == "api" && parts[1] == "me" {
		switch parts[2] {
		case "listening-sessions":
			p.handleListeningSessions(w, r)
			return
		case "listening-stats":
			p.handleListeningStats(w, r)
			return
		}
	}
	if err := p.ensureStore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	switch {
	case len(parts) == 3 && parts[0] == "api" && parts[1] == "me" && parts[2] == "items-in-progress":
		p.handleItemsInProgress(w, r, userID)
	case len(parts) >= 4 && parts[0] == "api" && parts[1] == "items":
		p.handleItemRoute(w, r, userID, parts)
	case len(parts) >= 3 && parts[0] == "api" && parts[1] == "session":
		p.handleSessionRoute(w, r, userID, parts)
	case len(parts) == 5 && parts[0] == "api" && parts[1] == "me" && parts[2] == "progress" &&
		parts[3] == "batch" && parts[4] == "update":
		p.handleProgressBatch(w, r, cfg, token, userID)
	case len(parts) == 5 && parts[0] == "api" && parts[1] == "me" && parts[2] == "progress" &&
		parts[4] == "remove-from-continue-listening":
		p.handleRemoveFromContinueListening(w, r, cfg, token, userID, parts[3])
	case len(parts) == 4 && parts[0] == "api" && parts[1] == "me" && parts[2] == "progress":
		p.handleProgress(w, r, cfg, token, userID, parts[3])
	case len(parts) >= 5 && parts[0] == "api" && parts[1] == "me" && parts[2] == "item" && parts[4] == "bookmark":
		p.handleBookmark(w, r, cfg, token, userID, parts)
	default:
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
	}
}

func (p *audiobookshelfPlayback) handleListeningSessions(w http.ResponseWriter, r *http.Request) {
	if !allowAudiobookshelfMethods(w, r, http.MethodGet) {
		return
	}
	itemsPerPage := audiobookshelfPositiveQueryInt(r, "itemsPerPage", 10, 100)
	page := audiobookshelfPositiveQueryInt(r, "page", 0, 1_000_000)
	writeJSON(w, http.StatusOK, map[string]any{
		"total": 0, "numPages": 0, "page": page,
		"itemsPerPage": itemsPerPage, "sessions": []any{},
	})
}

func (p *audiobookshelfPlayback) handleListeningStats(w http.ResponseWriter, r *http.Request) {
	if !allowAudiobookshelfMethods(w, r, http.MethodGet) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totalTime": float64(0), "items": map[string]any{}, "days": map[string]any{},
		"dayOfWeek": map[string]any{}, "today": float64(0), "recentSessions": []any{},
	})
}

func audiobookshelfPositiveQueryInt(r *http.Request, key string, fallback, maximum int) int {
	value := strings.TrimSpace(r.URL.Query().Get(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return fallback
	}
	if parsed > maximum {
		return maximum
	}
	return parsed
}

func isAudiobookshelfAuthRoute(path string) bool {
	switch path {
	case "/status", "/init", "/ping", "/login", "/auth/refresh", "/api/authorize":
		return true
	default:
		return false
	}
}

func audiobookshelfPathParts(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

func (p *audiobookshelfPlayback) handleItemRoute(w http.ResponseWriter, r *http.Request, userID string, parts []string) {
	bookID := parts[2]
	switch {
	case len(parts) == 4 && parts[3] == "play":
		p.handleDirectPlay(w, r, userID, bookID)
	case len(parts) == 4 && parts[3] == "cover":
		p.handleCover(w, r, bookID)
	case len(parts) == 4 && parts[3] == "download":
		p.handleItemDownload(w, r, bookID)
	case len(parts) == 5 && parts[3] == "file":
		p.handleTrackFile(w, r, bookID, parts[4], false)
	case len(parts) == 6 && parts[3] == "file" && parts[5] == "download":
		p.handleTrackFile(w, r, bookID, parts[4], true)
	default:
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
	}
}

func (p *audiobookshelfPlayback) handleDirectPlay(w http.ResponseWriter, r *http.Request, userID, bookID string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodPost) {
		return
	}
	var request audiobookshelfPlayRequest
	if _, ok := decodeOptionalAudiobookshelfJSON(w, r, &request); !ok {
		p.logClient("audiobook-play-rejected:"+bookID, "[audiobook][client] play rejected book=%s reason=invalid-request-body ua=%s", bookID, r.UserAgent())
		return
	}
	if bool(request.ForceTranscode) && !bool(request.ForceDirectPlay) {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Transcoding is not supported"})
		return
	}
	ctx := r.Context()
	book, found, err := p.store.GetBook(ctx, bookID)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
		return
	}
	tracks, err := p.store.AllTracks(ctx, book.ID)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	if len(tracks) == 0 {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "No audio tracks"})
		return
	}
	positionMS := int64(0)
	if progress, progressFound, err := p.store.GetProgress(ctx, userID, book.ID); err != nil {
		p.writeStoreError(w, err)
		return
	} else if progressFound && !progress.Completed {
		positionMS = progress.PositionMS
	}
	trackIndex := audiobookTrackBoundaries(tracks)
	trackID := trackIDFromBoundaries(trackIndex, positionMS)
	now := p.currentTime()
	client := strings.TrimSpace(request.MediaPlayer)
	if name, ok := request.DeviceInfo["clientName"].(string); ok && strings.TrimSpace(name) != "" {
		if client != "" {
			client += "/"
		}
		client += strings.TrimSpace(name)
	}
	session, err := p.store.CreateSession(ctx, audiobook.Session{
		UserID: userID, BookID: book.ID, TrackID: trackID, PositionMS: positionMS, Client: client,
		CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
		ExpiresAt: now.Add(audiobook.DefaultSessionTTL).Format(time.RFC3339Nano),
	})
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	p.rememberSessionTracks(session, trackIndex)
	p.logClient("audiobook-play-ready:"+session.ID, "[audiobook][client] play ready book=%s session=%s tracks=%d player=%s", book.ID, session.ID, len(tracks), request.MediaPlayer)
	writeJSON(w, http.StatusOK, p.playbackSessionPayload(session, book, tracks, request.MediaPlayer, request.DeviceInfo))
}

func (p *audiobookshelfPlayback) handlePublicTrack(w http.ResponseWriter, r *http.Request, sessionID, indexText string) {
	if err := p.ensureStore(); err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if !allowAudiobookshelfMethods(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	index, err := strconv.Atoi(indexText)
	if err != nil || index < 1 {
		http.NotFound(w, r)
		return
	}
	session, err := p.store.GetPublicSession(r.Context(), sessionID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var track audiobook.Track
	var file *os.File
	if trackID, found := p.cachedSessionTrackIDAtIndex(sessionID, index); found {
		track, file, err = p.store.OpenTrackFile(r.Context(), session.BookID, trackID)
	} else {
		track, file, err = p.store.OpenTrackAt(r.Context(), session.BookID, index)
	}
	if err != nil {
		p.logClient("audiobook-stream-missing:"+sessionID, "[audiobook][client] stream failed session=%s track=%s err=%v", sessionID, indexText, err)
		http.NotFound(w, r)
		return
	}
	p.logClient("audiobook-stream:"+sessionID, "[audiobook][client] stream session=%s track=%s method=%s range=%s ua=%s", sessionID, indexText, r.Method, r.Header.Get("Range"), r.UserAgent())
	p.serveTrack(w, r, file, track, false)
}

func (p *audiobookshelfPlayback) handleTrackFile(w http.ResponseWriter, r *http.Request, bookID, trackID string, download bool) {
	if err := p.ensureStore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	if !allowAudiobookshelfMethods(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	track, file, err := p.store.OpenTrackFile(r.Context(), bookID, trackID)
	if err != nil {
		p.logClient("audiobook-file-missing:"+bookID+":"+strconv.FormatBool(download), "[audiobook][client] file failed book=%s track=%s download=%t err=%v", bookID, trackID, download, err)
		p.writeStoreError(w, err)
		return
	}
	p.logClient("audiobook-file:"+bookID+":"+strconv.FormatBool(download), "[audiobook][client] file book=%s track=%s download=%t method=%s range=%s ua=%s", bookID, trackID, download, r.Method, r.Header.Get("Range"), r.UserAgent())
	p.serveTrack(w, r, file, track, download)
}

func (p *audiobookshelfPlayback) logClient(key, format string, args ...any) {
	if p.logf != nil {
		p.logf(key, format, args...)
	}
}

func (p *audiobookshelfPlayback) handleCover(w http.ResponseWriter, r *http.Request, bookID string) {
	if err := p.ensureStore(); err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	if !allowAudiobookshelfMethods(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	book, file, err := p.store.OpenCover(r.Context(), bookID)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	serveAudiobookshelfFile(w, r, file, filepath.Base(book.CoverPath), imageMimeType(book.CoverPath), false)
}

func (p *audiobookshelfPlayback) handleItemDownload(w http.ResponseWriter, r *http.Request, bookID string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	ctx := r.Context()
	book, found, err := p.store.GetBook(ctx, bookID)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
		return
	}
	tracks, err := p.store.AllTracks(ctx, book.ID)
	if err != nil || len(tracks) == 0 {
		if err == nil {
			err = audiobook.ErrTrackNotFound
		}
		p.writeStoreError(w, err)
		return
	}
	if len(tracks) == 1 {
		track, file, err := p.store.OpenTrackFile(ctx, book.ID, tracks[0].ID)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		p.serveTrack(w, r, file, track, true)
		return
	}
	select {
	case p.archiveSlots <- struct{}{}:
		defer func() { <-p.archiveSlots }()
	default:
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusTooManyRequests, audiobookshelfError{Error: "Another audiobook archive is being prepared"})
		return
	}
	filename := safeDownloadName(book.Title) + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	if r.Method == http.MethodHead {
		w.Header().Set("Accept-Ranges", "none")
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Header.Get("Range") == "" {
		w.Header().Set("Accept-Ranges", "none")
		if err := p.writeBookArchive(ctx, w, book, tracks); err != nil {
			return
		}
		return
	}
	var archiveBytes int64
	for _, track := range tracks {
		archiveBytes += track.Size
	}
	if len(tracks) > maxSeekableAudiobookArchiveTracks || archiveBytes > maxSeekableAudiobookArchiveBytes {
		w.Header().Del("Content-Type")
		w.Header().Del("Content-Disposition")
		http.Error(w, "Range download is unavailable for large audiobook archives; retry without Range", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	for _, track := range tracks {
		if audiobook.IsSTRM(track.Filename) || track.CloudAccountID > 0 {
			w.Header().Set("Accept-Ranges", "none")
			http.Error(w, "STRM archive requires a sequential download", http.StatusRequestedRangeNotSatisfiable)
			return
		}
	}
	archive, err := p.buildBookArchive(ctx, book, tracks)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	name := archive.Name()
	defer func() { _ = os.Remove(name) }()
	serveAudiobookshelfFile(w, r, archive, filename, "application/zip", true)
}

func (p *audiobookshelfPlayback) buildBookArchive(ctx context.Context, book audiobook.Book, tracks []audiobook.Track) (*os.File, error) {
	temp, err := os.CreateTemp("", "flowpan-audiobook-*.zip")
	if err != nil {
		return nil, err
	}
	remove := true
	defer func() {
		if remove {
			name := temp.Name()
			_ = temp.Close()
			_ = os.Remove(name)
		}
	}()
	if err := p.writeBookArchive(ctx, temp, book, tracks); err != nil {
		return nil, err
	}
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	remove = false
	return temp, nil
}

func (p *audiobookshelfPlayback) writeBookArchive(ctx context.Context, output io.Writer, book audiobook.Book, tracks []audiobook.Track) error {
	writer := zip.NewWriter(output)
	for _, item := range tracks {
		if err := ctx.Err(); err != nil {
			_ = writer.Close()
			return err
		}

		if item.CloudAccountID > 0 {
			if p.cloudURL == nil {
				writer.Close()
				return fmt.Errorf("cloud audio resolver missing")
			}
			url, err := p.cloudURL(ctx, item)
			if err != nil {
				writer.Close()
				return err
			}
			response, err := openAudiobookSTRM(ctx, strings.NewReader(url), nil)
			if err != nil {
				writer.Close()
				return fmt.Errorf("cloud audio source unavailable")
			}
			if response.StatusCode != http.StatusOK {
				response.Body.Close()
				writer.Close()
				return fmt.Errorf("cloud audio status %d", response.StatusCode)
			}
			target, err := writer.CreateHeader(&zip.FileHeader{Name: strconv.FormatInt(item.CloudFileID, 10) + "-" + safeDownloadName(item.Filename), Method: zip.Store})
			if err == nil {
				_, err = io.Copy(target, response.Body)
			}
			response.Body.Close()
			if err != nil {
				writer.Close()
				return err
			}
			continue
		}
		source, err := audiobook.OpenBookTrack(book, item)
		if err != nil {
			_ = writer.Close()
			return err
		}
		info, err := source.Stat()
		if err != nil {
			_ = source.Close()
			_ = writer.Close()
			return err
		}
		relative, err := filepath.Rel(book.Path, item.Path)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			_ = source.Close()
			_ = writer.Close()
			return audiobook.ErrUnsafeMediaPath
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			_ = source.Close()
			_ = writer.Close()
			return err
		}
		var reader io.Reader = source
		var remoteBody io.ReadCloser
		if audiobook.IsSTRM(item.Filename) {
			response, openErr := openAudiobookSTRM(ctx, source, nil)
			if openErr != nil {
				source.Close()
				writer.Close()
				return fmt.Errorf("audio source unavailable")
			}
			if response.StatusCode != http.StatusOK {
				response.Body.Close()
				source.Close()
				writer.Close()
				return fmt.Errorf("audio source status %d", response.StatusCode)
			}
			remoteBody = response.Body
			reader = remoteBody
			relative = strings.TrimSuffix(relative, filepath.Ext(relative)) + audiobookSTRMExtension(item)
			header.UncompressedSize64 = 0
		}
		header.Name = filepath.ToSlash(relative)
		header.Method = zip.Store
		target, err := writer.CreateHeader(header)
		if err == nil {
			_, err = io.Copy(target, reader)
		}
		if remoteBody != nil {
			_ = remoteBody.Close()
		}
		_ = source.Close()
		if err != nil {
			_ = writer.Close()
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return nil
}

func (p *audiobookshelfPlayback) handleSessionRoute(w http.ResponseWriter, r *http.Request, userID string, parts []string) {
	if len(parts) == 3 && parts[2] == "local" {
		p.handleLocalSession(w, r, userID)
		return
	}
	if len(parts) == 3 && parts[2] == "local-all" {
		p.handleLocalSessions(w, r, userID)
		return
	}
	if len(parts) == 3 {
		if !allowAudiobookshelfMethods(w, r, http.MethodGet) {
			return
		}
		session, err := p.store.GetSession(r.Context(), parts[2], userID)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		p.writeExpandedSession(w, r, session)
		return
	}
	if len(parts) != 4 || (parts[3] != "sync" && parts[3] != "close") {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
		return
	}
	if !allowAudiobookshelfMethods(w, r, http.MethodPost) {
		return
	}
	var body audiobookshelfSessionSyncRequest
	present, ok := decodeOptionalAudiobookshelfJSON(w, r, &body)
	if !ok {
		return
	}
	var err error
	update := audiobook.SessionSync{}
	if present {
		if body.CurrentTime != nil {
			update.PositionMS, err = secondsToMilliseconds(*body.CurrentTime)
		}
		if err == nil && body.Duration != nil {
			update.DurationMS, err = secondsToMilliseconds(*body.Duration)
		}
		if err == nil && body.TimeListened != nil {
			update.TimeListenedMS, err = secondsToMilliseconds(*body.TimeListened)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid session sync"})
			return
		}
	}
	if body.CurrentTime == nil && (parts[3] == "sync" || present) {
		current, err := p.store.GetSession(r.Context(), parts[2], userID)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		update.PositionMS = current.PositionMS
		update.TrackID = current.TrackID
	}
	if update.TrackID == "" {
		if trackID, found := p.cachedSessionTrackID(parts[2], update.PositionMS); found {
			update.TrackID = trackID
		} else if parts[3] == "sync" {
			current, err := p.store.GetSession(r.Context(), parts[2], userID)
			if err != nil {
				p.writeStoreError(w, err)
				return
			}
			boundaries, err := p.store.TrackBoundaries(r.Context(), current.BookID)
			if err != nil {
				p.writeStoreError(w, err)
				return
			}
			p.rememberSessionTracks(current, boundaries)
			update.TrackID = trackIDFromBoundaries(boundaries, update.PositionMS)
		}
	}
	if parts[3] == "sync" {
		session, err := p.store.SyncSession(r.Context(), parts[2], userID, update)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		p.touchSessionTracks(session)
		p.emitCurrentProgress(r.Context(), userID, session.BookID, session.ID, session.Client)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, http.StatusText(http.StatusOK))
		return
	}
	var session audiobook.Session
	if !present {
		session, err = p.store.CloseSession(r.Context(), parts[2], userID, nil)
	} else {
		session, err = p.store.CloseSession(r.Context(), parts[2], userID, &update)
	}
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	p.forgetSessionTracks(session.ID)
	p.emitCurrentProgress(r.Context(), userID, session.BookID, session.ID, session.Client)
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (p *audiobookshelfPlayback) handleMe(w http.ResponseWriter, r *http.Request, cfg core.Config, token string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodGet) {
		return
	}
	payload, err := p.auth.loginPayload(r.Context(), cfg, token, "", false, false)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	user, _ := payload["user"].(map[string]any)
	writeJSON(w, http.StatusOK, user)
}

func (p *audiobookshelfPlayback) handleItemsInProgress(w http.ResponseWriter, r *http.Request, userID string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodGet) {
		return
	}
	limit := requestLimit(r)
	progress, err := p.store.ListRecentProgressWithBooks(r.Context(), userID, limit)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	api := newAudiobookLibraryAPI(nil, nil)
	items := make([]any, 0, len(progress))
	for _, item := range progress {
		bookPayload := api.absBookDTO(r.Context(), item.Book, nil)
		bookPayload["userMediaProgress"] = audiobookshelfProgressPayload(item.Progress)
		bookPayload["progressLastUpdate"] = timestampMilliseconds(item.Progress.UpdatedAt)
		items = append(items, bookPayload)
	}
	writeJSON(w, http.StatusOK, map[string]any{"libraryItems": items})
}

func (p *audiobookshelfPlayback) writeExpandedSession(w http.ResponseWriter, r *http.Request, session audiobook.Session) {
	book, found, err := p.store.GetBook(r.Context(), session.BookID)
	if err != nil || !found {
		if err == nil {
			err = audiobook.ErrBookNotFound
		}
		p.writeStoreError(w, err)
		return
	}
	tracks, err := p.store.AllTracks(r.Context(), book.ID)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	p.rememberSessionTracks(session, audiobookTrackBoundaries(tracks))
	writeJSON(w, http.StatusOK, p.playbackSessionPayload(session, book, tracks, session.Client, nil))
}

func audiobookTrackBoundaries(tracks []audiobook.Track) []audiobook.TrackBoundary {
	boundaries := make([]audiobook.TrackBoundary, 0, len(tracks))
	var offsetMS int64
	for _, track := range tracks {
		if track.DurationMS > 0 {
			offsetMS += track.DurationMS
		}
		boundaries = append(boundaries, audiobook.TrackBoundary{ID: track.ID, EndMS: offsetMS})
	}
	return boundaries
}

func trackIDFromBoundaries(boundaries []audiobook.TrackBoundary, positionMS int64) string {
	if len(boundaries) == 0 {
		return ""
	}
	index := sort.Search(len(boundaries), func(index int) bool {
		return boundaries[index].EndMS > positionMS
	})
	if index < len(boundaries) {
		return boundaries[index].ID
	}
	if positionMS == 0 {
		return boundaries[0].ID
	}
	return boundaries[len(boundaries)-1].ID
}

func (p *audiobookshelfPlayback) rememberSessionTracks(session audiobook.Session, boundaries []audiobook.TrackBoundary) {
	expiresAt, err := time.Parse(time.RFC3339Nano, session.ExpiresAt)
	if err != nil || len(boundaries) == 0 {
		return
	}
	p.sessionTrackMu.Lock()
	defer p.sessionTrackMu.Unlock()
	if p.sessionTracks == nil {
		p.sessionTracks = make(map[string]audiobookshelfSessionTrackIndex)
	}
	now := p.currentTime()
	for sessionID, cached := range p.sessionTracks {
		if !cached.expiresAt.After(now) {
			delete(p.sessionTracks, sessionID)
		}
	}
	p.sessionTracks[session.ID] = audiobookshelfSessionTrackIndex{boundaries: boundaries, expiresAt: expiresAt}
}

func (p *audiobookshelfPlayback) cachedSessionTrackID(sessionID string, positionMS int64) (string, bool) {
	p.sessionTrackMu.RLock()
	cached, found := p.sessionTracks[sessionID]
	p.sessionTrackMu.RUnlock()
	if !found {
		return "", false
	}
	trackID := trackIDFromBoundaries(cached.boundaries, positionMS)
	return trackID, trackID != ""
}

func (p *audiobookshelfPlayback) cachedSessionTrackIDAtIndex(sessionID string, index int) (string, bool) {
	if index < 1 {
		return "", false
	}
	p.sessionTrackMu.RLock()
	cached, found := p.sessionTracks[sessionID]
	p.sessionTrackMu.RUnlock()
	if !found || index > len(cached.boundaries) {
		return "", false
	}
	return cached.boundaries[index-1].ID, true
}

func (p *audiobookshelfPlayback) touchSessionTracks(session audiobook.Session) {
	expiresAt, err := time.Parse(time.RFC3339Nano, session.ExpiresAt)
	if err != nil {
		return
	}
	p.sessionTrackMu.Lock()
	if cached, found := p.sessionTracks[session.ID]; found {
		cached.expiresAt = expiresAt
		p.sessionTracks[session.ID] = cached
	}
	p.sessionTrackMu.Unlock()
}

func (p *audiobookshelfPlayback) forgetSessionTracks(sessionID string) {
	p.sessionTrackMu.Lock()
	delete(p.sessionTracks, sessionID)
	p.sessionTrackMu.Unlock()
}

func (p *audiobookshelfPlayback) handleProgress(w http.ResponseWriter, r *http.Request, cfg core.Config, token, userID, bookID string) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		progress, found, err := p.store.GetProgress(ctx, userID, bookID)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		if !found {
			writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
			return
		}
		writeJSON(w, http.StatusOK, audiobookshelfProgressPayload(progress))
	case http.MethodPatch:
		var request audiobookshelfProgressRequest
		if !decodeAudiobookshelfJSON(w, r, &request) {
			return
		}
		stored, _, err := p.updateProgress(ctx, userID, bookID, request)
		if err != nil {
			p.writeProgressError(w, err)
			return
		}
		p.emitProgressUpdate(userID, stored, "", "Audiobookshelf")
		writeJSON(w, http.StatusOK, audiobookshelfProgressPayload(stored))
	case http.MethodDelete:
		deleted, err := p.store.DeleteProgress(ctx, userID, bookID)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		if !deleted {
			writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
			return
		}
		p.emitUserUpdated(ctx, cfg, token, userID)
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	default:
		allowAudiobookshelfMethods(w, r, http.MethodGet, http.MethodPatch, http.MethodDelete)
	}
}

func (p *audiobookshelfPlayback) updateProgress(ctx context.Context, userID, bookID string, request audiobookshelfProgressRequest) (audiobook.Progress, bool, error) {
	book, found, err := p.store.GetBook(ctx, bookID)
	if err != nil {
		return audiobook.Progress{}, false, err
	}
	if !found {
		return audiobook.Progress{}, false, audiobook.ErrBookNotFound
	}

	progress := audiobook.Progress{UserID: userID, BookID: book.ID, DurationMS: book.DurationMS}
	existing, exists, err := p.store.GetProgress(ctx, userID, book.ID)
	if err != nil {
		return audiobook.Progress{}, false, err
	}
	if exists {
		progress = existing
	}

	if request.Duration != nil {
		progress.DurationMS, err = secondsToMilliseconds(*request.Duration)
		if err != nil {
			return audiobook.Progress{}, false, errAudiobookshelfInvalidProgress
		}
	}

	wasCompleted := progress.Completed
	resetCompleted := request.IsFinished != nil && !*request.IsFinished && exists && wasCompleted
	positionChanged := false
	if !resetCompleted {
		if request.Progress != nil {
			if !isFinite(*request.Progress) || *request.Progress < 0 || *request.Progress > 1 {
				return audiobook.Progress{}, false, errAudiobookshelfInvalidProgress
			}
			progress.PositionMS = int64(math.Round(float64(progress.DurationMS) * *request.Progress))
			positionChanged = true
		}
		if request.CurrentTime != nil {
			progress.PositionMS, err = secondsToMilliseconds(*request.CurrentTime)
			if err != nil {
				return audiobook.Progress{}, false, errAudiobookshelfInvalidProgress
			}
			positionChanged = true
		}
	} else {
		progress.PositionMS = 0
	}

	if progress.DurationMS > 0 && progress.PositionMS > progress.DurationMS {
		progress.PositionMS = progress.DurationMS
	}
	shouldFinish, err := shouldFinishAudiobookshelfProgress(progress.PositionMS, progress.DurationMS, request)
	if err != nil {
		return audiobook.Progress{}, false, errAudiobookshelfInvalidProgress
	}
	switch {
	case resetCompleted:
		progress.Completed = false
	case request.IsFinished != nil && *request.IsFinished:
		progress.Completed = true
	case request.IsFinished != nil && !*request.IsFinished:
		progress.Completed = shouldFinish && (positionChanged || request.Duration != nil)
	case positionChanged || request.Duration != nil:
		progress.Completed = shouldFinish
	}

	if request.LastUpdate != nil {
		if *request.LastUpdate <= 0 {
			return audiobook.Progress{}, false, errAudiobookshelfInvalidProgress
		}
		progress.UpdatedAt = time.UnixMilli(*request.LastUpdate).UTC().Format(time.RFC3339Nano)
	} else {
		progress.UpdatedAt = ""
	}
	if request.HideFromContinueListening != nil {
		progress.HideFromContinueListening = *request.HideFromContinueListening
	} else if positionChanged || resetCompleted {
		progress.HideFromContinueListening = false
	}
	return p.store.UpsertProgress(ctx, progress)
}

func shouldFinishAudiobookshelfProgress(positionMS, durationMS int64, request audiobookshelfProgressRequest) (bool, error) {
	if durationMS <= 0 {
		return false, nil
	}
	if request.MarkAsFinishedPercentComplete != nil {
		percent := *request.MarkAsFinishedPercentComplete
		if !isFinite(percent) || percent < 0 || percent > 100 {
			return false, errAudiobookshelfInvalidProgress
		}
		if percent > 0 {
			return float64(positionMS)/float64(durationMS) > percent/100, nil
		}
	}
	thresholdMS := int64(10 * time.Second / time.Millisecond)
	if request.MarkAsFinishedTimeRemaining != nil {
		var err error
		thresholdMS, err = secondsToMilliseconds(*request.MarkAsFinishedTimeRemaining)
		if err != nil {
			return false, errAudiobookshelfInvalidProgress
		}
	}
	return durationMS-positionMS < thresholdMS, nil
}

func (p *audiobookshelfPlayback) writeProgressError(w http.ResponseWriter, err error) {
	if errors.Is(err, errAudiobookshelfInvalidProgress) {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid progress"})
		return
	}
	p.writeStoreError(w, err)
}

func (p *audiobookshelfPlayback) handleProgressBatch(w http.ResponseWriter, r *http.Request, cfg core.Config, token, userID string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodPatch) {
		return
	}
	var requests []audiobookshelfProgressRequest
	if !decodeAudiobookshelfJSON(w, r, &requests) {
		return
	}
	if len(requests) == 0 {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid progress"})
		return
	}
	updated := false
	for _, request := range requests {
		bookID := strings.TrimSpace(request.LibraryItemID)
		if bookID == "" || strings.TrimSpace(request.EpisodeID) != "" {
			continue
		}
		stored, applied, err := p.updateProgress(r.Context(), userID, bookID, request)
		if err != nil {
			continue
		}
		if applied {
			updated = true
			p.emitProgressUpdate(userID, stored, "", "Audiobookshelf")
		}
	}
	if updated {
		p.emitUserUpdated(r.Context(), cfg, token, userID)
	}
	w.WriteHeader(http.StatusOK)
}

func (p *audiobookshelfPlayback) handleRemoveFromContinueListening(w http.ResponseWriter, r *http.Request, cfg core.Config, token, userID, bookID string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodGet) {
		return
	}
	progress, found, err := p.store.GetProgress(r.Context(), userID, bookID)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
		return
	}
	progress.HideFromContinueListening = true
	progress.UpdatedAt = ""
	stored, _, err := p.store.UpsertProgress(r.Context(), progress)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	p.emitProgressUpdate(userID, stored, "", "Audiobookshelf")
	p.emitUserUpdated(r.Context(), cfg, token, userID)
	payload, err := p.auth.loginPayload(r.Context(), cfg, token, "", false, false)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	user, ok := payload["user"].(map[string]any)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (p *audiobookshelfPlayback) handleBookmark(w http.ResponseWriter, r *http.Request, cfg core.Config, token, userID string, parts []string) {
	bookID := parts[3]
	ctx := r.Context()
	if len(parts) == 5 && r.Method == http.MethodGet {
		items, err := p.store.ListBookmarks(ctx, userID, bookID)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		payload := make([]any, 0, len(items))
		for _, item := range items {
			payload = append(payload, audiobookshelfBookmarkPayload(item))
		}
		writeJSON(w, http.StatusOK, payload)
		return
	}
	if len(parts) == 5 && (r.Method == http.MethodPost || r.Method == http.MethodPatch) {
		var request audiobookshelfBookmarkRequest
		if !decodeAudiobookshelfJSON(w, r, &request) {
			return
		}
		if request.Time == nil {
			writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid bookmark"})
			return
		}
		positionMS, err := secondsToMilliseconds(*request.Time)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid bookmark"})
			return
		}
		var bookmark audiobook.Bookmark
		if r.Method == http.MethodPost {
			bookmark, err = p.store.CreateBookmark(ctx, userID, bookID, positionMS, request.Title)
		} else {
			var found bool
			bookmark, found, err = p.store.UpdateBookmark(ctx, userID, bookID, positionMS, request.Title)
			if err == nil && !found {
				writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
				return
			}
		}
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		p.emitUserUpdated(ctx, cfg, token, userID)
		writeJSON(w, http.StatusOK, audiobookshelfBookmarkPayload(bookmark))
		return
	}
	if len(parts) == 6 && r.Method == http.MethodDelete {
		seconds, err := strconv.ParseFloat(parts[5], 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid bookmark"})
			return
		}
		positionMS, err := secondsToMilliseconds(seconds)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid bookmark"})
			return
		}
		deleted, err := p.store.DeleteBookmark(ctx, userID, bookID, positionMS)
		if err != nil {
			p.writeStoreError(w, err)
			return
		}
		if !deleted {
			writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
			return
		}
		p.emitUserUpdated(ctx, cfg, token, userID)
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
		return
	}
	allowAudiobookshelfMethods(w, r, http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete)
}

func (p *audiobookshelfPlayback) handleLocalSession(w http.ResponseWriter, r *http.Request, userID string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodPost) {
		return
	}
	var request audiobookshelfLocalSession
	if !decodeAudiobookshelfJSON(w, r, &request) {
		return
	}
	if request.UserID != "" && strings.TrimSpace(request.UserID) != userID {
		writeJSON(w, http.StatusForbidden, audiobookshelfError{Error: "Forbidden"})
		return
	}
	offline, err := p.offlineSession(request)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid local session"})
		return
	}
	result, err := p.store.SyncOfflineSession(r.Context(), userID, offline)
	if err != nil {
		p.writeStoreError(w, err)
		return
	}
	p.emitCurrentProgress(r.Context(), userID, offline.BookID, offline.ID, offline.Client)
	writeJSON(w, http.StatusOK, result)
}

func (p *audiobookshelfPlayback) handleLocalSessions(w http.ResponseWriter, r *http.Request, userID string) {
	if !allowAudiobookshelfMethods(w, r, http.MethodPost) {
		return
	}
	var request struct {
		Sessions []audiobookshelfLocalSession `json:"sessions"`
	}
	if !decodeAudiobookshelfJSON(w, r, &request) {
		return
	}
	if request.Sessions == nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid local sessions"})
		return
	}
	results := make([]audiobook.OfflineSyncResult, 0, len(request.Sessions))
	for _, item := range request.Sessions {
		offline, err := p.offlineSession(item)
		result := audiobook.OfflineSyncResult{ID: strings.TrimSpace(item.ID)}
		if err == nil {
			result, err = p.store.SyncOfflineSession(r.Context(), userID, offline)
		}
		if err != nil {
			result.Error = err.Error()
		} else {
			p.emitCurrentProgress(r.Context(), userID, offline.BookID, offline.ID, offline.Client)
		}
		results = append(results, result)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (p *audiobookshelfPlayback) offlineSession(request audiobookshelfLocalSession) (audiobook.OfflineSession, error) {
	if request.UpdatedAt <= 0 || request.StartedAt < 0 {
		return audiobook.OfflineSession{}, fmt.Errorf("local session timestamp is required")
	}
	positionMS, err := secondsToMilliseconds(request.CurrentTime)
	if err != nil {
		return audiobook.OfflineSession{}, err
	}
	durationMS, err := secondsToMilliseconds(request.Duration)
	if err != nil {
		return audiobook.OfflineSession{}, err
	}
	client := strings.TrimSpace(request.MediaPlayer)
	if name, ok := request.DeviceInfo["clientName"].(string); ok && strings.TrimSpace(name) != "" {
		if client != "" {
			client += "/"
		}
		client += strings.TrimSpace(name)
	}
	offline := audiobook.OfflineSession{
		ID: request.ID, UserID: request.UserID, BookID: request.LibraryItemID, TrackID: request.TrackID,
		PositionMS: positionMS, DurationMS: durationMS, Client: client,
	}
	if request.StartedAt > 0 {
		offline.StartedAt = time.UnixMilli(request.StartedAt).UTC().Format(time.RFC3339Nano)
	}
	offline.UpdatedAt = time.UnixMilli(request.UpdatedAt).UTC().Format(time.RFC3339Nano)
	return offline, nil
}

func (p *audiobookshelfPlayback) playbackSessionPayload(session audiobook.Session, book audiobook.Book, tracks []audiobook.Track, mediaPlayer string, deviceInfo map[string]any) map[string]any {
	audioTracks := make([]any, 0, len(tracks))
	audioFiles := make([]any, 0, len(tracks))
	libraryFiles := make([]any, 0, len(tracks))
	var offsetMS, size int64
	for index, track := range tracks {
		metadata := audiobookshelfTrackMetadata(track)
		trackPayload := map[string]any{
			"index":       index + 1,
			"startOffset": millisecondsToSeconds(offsetMS),
			"duration":    millisecondsToSeconds(track.DurationMS),
			"title":       track.Title,
			"contentUrl":  "/public/session/" + url.PathEscape(session.ID) + "/track/" + strconv.Itoa(index+1),
			"mimeType":    audiobookTrackMIME(track),
			"metadata":    metadata,
		}
		audioTracks = append(audioTracks, trackPayload)
		audioFiles = append(audioFiles, map[string]any{
			"ino": track.ID, "index": index + 1, "duration": millisecondsToSeconds(track.DurationMS),
			"mimeType": audiobookTrackMIME(track), "metadata": metadata,
		})
		libraryFiles = append(libraryFiles, map[string]any{
			"ino": track.ID, "metadata": metadata, "addedAt": timestampMilliseconds(track.CreatedAt),
			"updatedAt": timestampMilliseconds(track.UpdatedAt), "fileType": "audio",
		})
		offsetMS += track.DurationMS
		size += audiobookTrackSize(track)
	}
	durationMS := book.DurationMS
	if durationMS <= 0 {
		durationMS = offsetMS
	}
	created := parseTimestamp(session.CreatedAt)
	if deviceInfo == nil {
		deviceInfo = map[string]any{"clientName": session.Client}
	}
	if strings.TrimSpace(mediaPlayer) == "" {
		mediaPlayer = "unknown"
	}
	metadata := audiobookshelfBookMetadata(book)
	coverPath := any(nil)
	if book.CoverPath != "" {
		coverPath = audiobookshelfBasePath + "/api/items/" + url.PathEscape(book.ID) + "/cover"
	}
	media := map[string]any{
		"libraryItemId": book.ID, "metadata": metadata, "coverPath": coverPath,
		"tags": []any{}, "audioFiles": audioFiles, "chapters": []any{}, "ebookFile": nil,
		"duration": millisecondsToSeconds(durationMS), "size": size, "tracks": audioTracks,
	}
	virtualPath := "/" + strings.TrimLeft(filepath.ToSlash(book.RelPath), "/")
	libraryItem := map[string]any{
		"id": book.ID, "ino": book.ID, "libraryId": audiobookshelfLibraryID, "folderId": audiobookshelfLibraryID,
		"path": virtualPath, "relPath": strings.TrimLeft(filepath.ToSlash(book.RelPath), "/"), "isFile": false,
		"mtimeMs": timestampMilliseconds(book.UpdatedAt), "ctimeMs": timestampMilliseconds(book.CreatedAt),
		"birthtimeMs": timestampMilliseconds(book.CreatedAt), "addedAt": timestampMilliseconds(book.CreatedAt),
		"updatedAt": timestampMilliseconds(book.UpdatedAt), "lastScan": timestampMilliseconds(book.UpdatedAt),
		"scanVersion": "flowpan-1", "isMissing": false, "isInvalid": false, "mediaType": "book",
		"media": media, "libraryFiles": libraryFiles, "size": size,
	}
	return map[string]any{
		"id": session.ID, "userId": session.UserID, "libraryId": audiobookshelfLibraryID,
		"libraryItemId": book.ID, "episodeId": nil, "mediaType": "book", "mediaMetadata": metadata,
		"chapters": []any{}, "displayTitle": book.Title, "displayAuthor": book.Author, "coverPath": coverPath,
		"duration": millisecondsToSeconds(durationMS), "playMethod": 0, "mediaPlayer": mediaPlayer,
		"deviceInfo": deviceInfo, "serverVersion": audiobookshelfServerVersion,
		"date": created.Format("2006-01-02"), "dayOfWeek": created.Weekday().String(),
		"timeListening": 0, "startTime": millisecondsToSeconds(session.PositionMS),
		"currentTime": millisecondsToSeconds(session.PositionMS), "startedAt": created.UnixMilli(),
		"updatedAt": timestampMilliseconds(session.UpdatedAt), "audioTracks": audioTracks,
		"videoTrack": nil, "libraryItem": libraryItem,
	}
}

func audiobookshelfBookMetadata(book audiobook.Book) map[string]any {
	authors := make([]any, 0, 1)
	if strings.TrimSpace(book.Author) != "" {
		authors = append(authors, map[string]any{"id": "author_" + book.ID, "name": book.Author})
	}
	narrators := make([]string, 0, 1)
	if strings.TrimSpace(book.Narrator) != "" {
		narrators = append(narrators, book.Narrator)
	}
	series := make([]any, 0, 1)
	if strings.TrimSpace(book.Series) != "" {
		var sequence any
		if book.SeriesIndex > 0 {
			sequence = strconv.FormatFloat(book.SeriesIndex, 'f', -1, 64)
		}
		series = append(series, map[string]any{"id": "series_" + book.ID, "name": book.Series, "sequence": sequence})
	}
	publishedYear := book.PublishedYear
	if publishedYear == 0 {
		publishedYear = book.Year
	}
	var publishedYearValue any
	if publishedYear > 0 {
		publishedYearValue = strconv.Itoa(publishedYear)
	}
	genres := book.Genres
	if genres == nil {
		genres = []string{}
	}
	return map[string]any{
		"title": book.Title, "titleIgnorePrefix": book.Title, "subtitle": nilIfEmpty(book.Subtitle),
		"authors": authors, "narrators": narrators, "series": series, "genres": genres,
		"publishedYear": publishedYearValue, "publisher": nilIfEmpty(book.Publisher),
		"description": nilIfEmpty(book.Description), "isbn": nilIfEmpty(book.ISBN), "asin": nilIfEmpty(book.ASIN),
		"language": nilIfEmpty(book.Language), "explicit": false,
	}
}

func audiobookshelfTrackMetadata(track audiobook.Track) map[string]any {
	ext := strings.ToLower(filepath.Ext(track.Filename))
	size := audiobookTrackSize(track)
	if audiobook.IsSTRM(track.Filename) {
		ext = audiobookSTRMExtension(track)
		size = track.SourceSize
	}
	return map[string]any{
		"filename": track.Filename, "ext": ext,
		"path":    "/" + strings.TrimLeft(filepath.ToSlash(track.RelPath), "/"),
		"relPath": strings.TrimLeft(filepath.ToSlash(track.RelPath), "/"), "size": size,
		"mtimeMs": track.ModTimeNS / int64(time.Millisecond), "ctimeMs": track.ModTimeNS / int64(time.Millisecond),
		"birthtimeMs": track.ModTimeNS / int64(time.Millisecond),
	}
}

func audiobookshelfProgressPayload(progress audiobook.Progress) map[string]any {
	ratio := float64(0)
	if progress.Completed {
		ratio = 1
	} else if progress.DurationMS > 0 {
		ratio = float64(progress.PositionMS) / float64(progress.DurationMS)
	}
	updated := parseTimestamp(progress.UpdatedAt)
	var finished any
	if progress.Completed {
		finished = updated.UnixMilli()
	}
	return map[string]any{
		"id": progress.BookID, "userId": progress.UserID,
		"libraryItemId": progress.BookID, "episodeId": nil,
		"mediaItemId": progress.BookID, "mediaItemType": "book",
		"duration": millisecondsToSeconds(progress.DurationMS), "progress": ratio,
		"currentTime": millisecondsToSeconds(progress.PositionMS), "isFinished": progress.Completed,
		"hideFromContinueListening": progress.HideFromContinueListening, "lastUpdate": updated.UnixMilli(),
		"ebookLocation": nil, "ebookProgress": float64(0),
		"startedAt": updated.UnixMilli(), "finishedAt": finished,
	}
}

func audiobookshelfBookmarkPayload(bookmark audiobook.Bookmark) map[string]any {
	return map[string]any{
		"libraryItemId": bookmark.BookID, "title": bookmark.Note,
		"time": millisecondsToSeconds(bookmark.PositionMS), "createdAt": timestampMilliseconds(bookmark.CreatedAt),
	}
}

func (p *audiobookshelfPlayback) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, audiobook.ErrSessionForbidden):
		writeJSON(w, http.StatusForbidden, audiobookshelfError{Error: "Forbidden"})
	case errors.Is(err, audiobook.ErrBookNotFound), errors.Is(err, audiobook.ErrTrackNotFound),
		errors.Is(err, audiobook.ErrSessionNotFound), errors.Is(err, audiobook.ErrUnsafeMediaPath), errors.Is(err, os.ErrNotExist):
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
	default:
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
	}
}

func (p *audiobookshelfPlayback) currentTime() time.Time {
	if p.now == nil {
		return time.Now().UTC()
	}
	return p.now().UTC()
}

func (p *audiobookshelfPlayback) emitCurrentProgress(ctx context.Context, userID, bookID, sessionID, device string) {
	progress, found, err := p.store.GetProgress(ctx, userID, bookID)
	if err == nil && found {
		p.emitProgressUpdate(userID, progress, sessionID, device)
	}
}

func (p *audiobookshelfPlayback) emitProgressUpdate(userID string, progress audiobook.Progress, sessionID, device string) {
	if p.onProgress == nil {
		return
	}
	p.onProgress(userID, audiobookshelfProgressEvent(progress, sessionID, device))
}

func (p *audiobookshelfPlayback) emitUserUpdated(ctx context.Context, cfg core.Config, token, userID string) {
	if p.onUserUpdated == nil || p.auth == nil {
		return
	}
	payload, err := p.auth.loginPayload(ctx, cfg, token, "", false, false)
	if err != nil {
		return
	}
	user, ok := payload["user"].(map[string]any)
	if ok {
		p.onUserUpdated(userID, user)
	}
}

func audiobookshelfProgressEvent(progress audiobook.Progress, sessionID, device string) map[string]any {
	return map[string]any{
		"id": progress.BookID, "sessionId": sessionID, "deviceDescription": device,
		"data": audiobookshelfProgressPayload(progress),
	}
}

func (p *audiobookshelfPlayback) ensureStore() error {
	p.storeMu.Lock()
	defer p.storeMu.Unlock()
	if p.store != nil {
		return nil
	}
	if p.open == nil {
		return errors.New("audiobook store is unavailable")
	}
	store, err := p.open()
	if err != nil {
		return err
	}
	p.store = store
	return nil
}

func allowAudiobookshelfMethods(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, method := range methods {
		if r.Method == method {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeJSON(w, http.StatusMethodNotAllowed, audiobookshelfError{Error: "Method not allowed"})
	return false
}

func decodeOptionalAudiobookshelfJSON(w http.ResponseWriter, r *http.Request, target any) (bool, bool) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	err := decoder.Decode(target)
	if err == io.EOF {
		return false, true
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid request body"})
		return false, false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid request body"})
		return false, false
	}
	return true, true
}

func serveAudiobookshelfFile(w http.ResponseWriter, r *http.Request, file *os.File, filename, contentType string, attachment bool) {
	if audiobook.IsSTRM(filename) {
		serveAudiobookSTRM(w, r, file, filename, contentType, attachment)
		return
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	if attachment {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	}
	http.ServeContent(w, r, filename, info.ModTime(), file)
}

func audioMimeType(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a", ".m4b", ".mp4":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".flac":
		return "audio/flac"
	case ".ogg", ".oga", ".opus":
		return "audio/ogg"
	case ".webm":
		return "audio/webm"
	case ".wma":
		return "audio/x-ms-wma"
	default:
		return "application/octet-stream"
	}
}

func imageMimeType(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return mime.TypeByExtension(filepath.Ext(filename))
	}
}

func secondsToMilliseconds(seconds float64) (int64, error) {
	if !isFinite(seconds) || seconds < 0 || seconds > float64(math.MaxInt64)/1000 {
		return 0, fmt.Errorf("invalid seconds")
	}
	return int64(math.Round(seconds * 1000)), nil
}

func millisecondsToSeconds(milliseconds int64) float64 {
	return float64(milliseconds) / 1000
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func timestampMilliseconds(value string) int64 {
	return parseTimestamp(value).UnixMilli()
}

func parseTimestamp(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Unix(0, 0).UTC()
	}
	return parsed.UTC()
}

func safeDownloadName(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			return '_'
		default:
			return r
		}
	}, value)
	if value == "" {
		return "audiobook"
	}
	return value
}

func nilIfEmpty(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func (p *audiobookshelfPlayback) serveTrack(w http.ResponseWriter, r *http.Request, file *os.File, track audiobook.Track, attachment bool) {
	if track.CloudAccountID > 0 {
		if file != nil {
			file.Close()
		}
		if p.cloudURL == nil {
			http.Error(w, "Audio source unavailable", http.StatusBadGateway)
			return
		}
		url, err := p.cloudURL(r.Context(), track)
		if err != nil {
			http.Error(w, "Audio source unavailable", http.StatusBadGateway)
			return
		}
		serveAudiobookPointer(w, r, strings.NewReader(url), track.Filename, audiobookTrackMIME(track), attachment)
		return
	}
	serveAudiobookshelfFile(w, r, file, track.Filename, audiobookTrackMIME(track), attachment)
}
