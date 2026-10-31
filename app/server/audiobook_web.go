package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

type audiobookWebProgressRequest struct {
	BookID     string `json:"book_id"`
	TrackID    string `json:"track_id"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Completed  bool   `json:"completed"`
	UpdatedAt  string `json:"updated_at"`
}

func (s *server) audiobookWebHandler() http.Handler {
	library, _ := s.audiobookLibraryHandlers(s.audiobookProgressLookup)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimSuffix(r.URL.Path, "/")
		switch path {
		case "/api/audiobooks/cloud/sync":
			s.handleAudiobookCloudSync(w, r)
		case "/api/audiobooks/status":
			s.handleAudiobookStatus(w, r)
		case "/api/audiobooks/scan":
			s.handleAudiobookScan(w, r)
		case "/api/audiobooks/scan/stop":
			s.handleAudiobookScanStop(w, r)
		case "/api/audiobooks/logs":
			s.rewriteAudiobookLibraryPath(w, r, library, "/api/audiobooks/scan/logs")
		case "/api/audiobooks/listening":
			s.handleAudiobookListening(w, r)
		case "/api/audiobooks/progress":
			s.handleAudiobookProgress(w, r)
		default:
			if bookID, trackID, action, ok := audiobookWebMediaRoute(path); ok {
				if action != "cover" || r.Method == http.MethodGet || r.Method == http.MethodHead {
					s.handleAudiobookWebMedia(w, r, bookID, trackID, action)
					return
				}
			}
			library.ServeHTTP(w, r)
		}
	})
}

func (s *server) rewriteAudiobookLibraryPath(w http.ResponseWriter, r *http.Request, handler http.Handler, path string) {
	copy := r.Clone(r.Context())
	copy.URL.Path = path
	handler.ServeHTTP(w, copy)
}

func (s *server) handleAudiobookStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	store, err := s.audiobookService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	status := s.audiobookScan.Status()
	stats, err := store.LibraryStats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if status.LatestRun == nil {
		if run, found, runErr := store.LatestCatalogScanRun(r.Context(), ""); runErr == nil && found {
			status.LatestRun = &run
		}
	}
	cloud := map[string]any{}
	if f, e := s.flowpanService(); e == nil {
		state := f.AudiobookCloudStatus()
		state.Running = state.Running || s.strmTaskSnapshot()["audiobook_cloud_sync"]
		cloud["state"] = state
	}
	nextRun := s.audiobookSchedulerNextRun()
	writeAPIOK(w, map[string]any{
		"cloud":   cloud["state"],
		"running": status.Running, "status": status.Phase, "phase": status.Phase,
		"current": status.Current, "processed": status.Processed, "total": status.Total,
		"last_error": status.LastError, "latest_run": status.LatestRun, "library": stats,
		"next_run_at": nextRun,
	})
}

func (s *server) handleAudiobookScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	root := strings.TrimSpace(cfg.AudiobookRoot)
	if root == "" {
		writeAPIBadRequest(w, "请先选择有声书目录")
		return
	}
	store, err := s.audiobookService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !s.audiobookScan.Start(s.runtime.context(), root, store) {
		writeAPIBadRequest(w, "有声书扫描正在运行")
		return
	}
	s.appendRuntimeLog("[audiobook] scan started root=%s", root)
	writeAPIOK(w, s.audiobookScan.Status(), "有声书扫描已启动")
}

func (s *server) handleAudiobookScanStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	if !s.audiobookScan.Stop() {
		writeAPIBadRequest(w, "当前没有正在运行的有声书扫描")
		return
	}
	writeAPIOK(w, s.audiobookScan.Status(), "正在停止有声书扫描")
}

func (s *server) handleAudiobookListening(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	store, err := s.audiobookService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	pageSize := requestLimit(r)
	pageNumber, offset := audiobookListeningPagination(r, pageSize)
	progressPage, err := store.ListRecentProgressWithBooksPage(r.Context(), s.audiobookWebUserID(r), audiobook.RecentProgressListOptions{
		Query: firstQuery(r, "query", "q"), Limit: pageSize, Offset: offset,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	progress := progressPage.Items
	bookIDs := make([]string, 0, len(progress))
	for _, item := range progress {
		bookIDs = append(bookIDs, item.Progress.BookID)
	}
	offsets, err := store.TrackOffsets(r.Context(), bookIDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	items := make([]any, 0, len(progress))
	for _, item := range progress {
		payload := flowpanAudiobookBookDTO(item.Book)
		trackOffset, ok := offsets[item.Progress.BookID][item.Progress.TrackID]
		payload["progress"] = flowpanAudiobookProgressDTOWithOffset(item.Progress, trackOffset, ok)
		items = append(items, payload)
	}
	writeAPIOK(w, map[string]any{
		"items": items, "total": progressPage.Total, "page": pageNumber, "page_size": pageSize,
	})
}

func audiobookListeningPagination(r *http.Request, pageSize int) (page, offset int) {
	if pageSize < 1 {
		pageSize = audiobook.DefaultPageSize
	}
	page = 1
	if value, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page"))); err == nil && value > 0 {
		page = value
	}
	maxInt := int(^uint(0) >> 1)
	if page-1 > maxInt/pageSize {
		offset = maxInt
	} else {
		offset = (page - 1) * pageSize
	}
	if value := strings.TrimSpace(r.URL.Query().Get("offset")); value != "" {
		if explicitOffset, err := strconv.Atoi(value); err == nil && explicitOffset >= 0 {
			offset = explicitOffset
			page = offset/pageSize + 1
		}
	}
	return page, offset
}

func (s *server) handleAudiobookProgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var input audiobookWebProgressRequest
	if !decodeRequestJSON(w, r, &input) {
		return
	}
	store, err := s.audiobookService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	book, found, err := store.GetBook(r.Context(), input.BookID)
	if err != nil || !found {
		if err == nil {
			writeAPIBadRequest(w, "有声书不存在")
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	position := input.PositionMS
	trackOffset := audiobook.TrackOffset{}
	hasTrackOffset := false
	if input.TrackID != "" {
		if offset, ok := audiobookTrackOffset(store, r.Context(), book.ID, input.TrackID); ok {
			trackOffset, hasTrackOffset = offset, true
			position += trackOffset.OffsetMS
		}
	}
	progress := audiobook.Progress{
		UserID: s.audiobookWebUserID(r), BookID: book.ID, TrackID: input.TrackID,
		PositionMS: position, DurationMS: book.DurationMS, Completed: input.Completed,
		UpdatedAt: input.UpdatedAt,
	}
	stored, _, err := store.UpsertProgress(r.Context(), progress)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if (!hasTrackOffset || stored.TrackID != input.TrackID) && stored.TrackID != "" {
		trackOffset, hasTrackOffset = audiobookTrackOffset(store, r.Context(), book.ID, stored.TrackID)
	}
	payload := flowpanAudiobookProgressDTOWithOffset(stored, trackOffset, hasTrackOffset)
	_ = s.audiobookshelfSocket.EmitProgress(progress.UserID, audiobookshelfProgressEvent(stored, "", "Flowpan Web"))
	writeAPIOK(w, payload)
}

func (s *server) audiobookProgressLookup(ctx context.Context, bookID string) (any, error) {
	store, err := s.audiobookService()
	if err != nil {
		return nil, err
	}
	progress, found, err := store.GetProgress(ctx, s.audiobookConfigUserID(), bookID)
	if err != nil || !found {
		return nil, err
	}
	return audiobookProgressViews{
		Flowpan: flowpanAudiobookProgressDTO(ctx, store, progress),
		ABS:     audiobookshelfProgressPayload(progress),
	}, nil
}

func (s *server) audiobookWebUserID(r *http.Request) string {
	if username, ok := s.currentAuth(r); ok && strings.TrimSpace(username) != "" {
		return audiobookshelfUserID(username)
	}
	return s.audiobookConfigUserID()
}

func (s *server) audiobookConfigUserID() string {
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		return audiobookshelfUserID("admin")
	}
	return audiobookshelfUserID(cfg.AuthUsername)
}

func audiobookWebMediaRoute(path string) (bookID, trackID, action string, ok bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/api/audiobooks/books/"), "/")
	if !strings.HasPrefix(path, "/api/audiobooks/books/") || len(parts) < 2 {
		return "", "", "", false
	}
	bookID, err := url.PathUnescape(parts[0])
	if err != nil || bookID == "" {
		return "", "", "", false
	}
	switch {
	case len(parts) == 2 && parts[1] == "cover":
		return bookID, "", "cover", true
	case len(parts) == 3 && parts[1] == "file":
		trackID, err = url.PathUnescape(parts[2])
		return bookID, trackID, "file", err == nil && trackID != ""
	default:
		return "", "", "", false
	}
}

func (s *server) handleAudiobookWebMedia(w http.ResponseWriter, r *http.Request, bookID, trackID, action string) {
	if action == "cover" {
		s.audiobookshelfPlayback.handleCover(w, r, bookID)
		return
	}
	s.audiobookshelfPlayback.handleTrackFile(w, r, bookID, trackID, false)
}

func flowpanAudiobookProgressDTO(ctx context.Context, store *audiobook.Store, progress audiobook.Progress) map[string]any {
	position := progress.PositionMS
	if progress.TrackID != "" {
		if offset, ok := audiobookTrackOffset(store, ctx, progress.BookID, progress.TrackID); ok && position >= offset.OffsetMS {
			return flowpanAudiobookProgressDTOWithOffset(progress, offset, true)
		}
	}
	return flowpanAudiobookProgressDTOWithOffset(progress, audiobook.TrackOffset{}, false)
}

func flowpanAudiobookProgressDTOWithOffset(progress audiobook.Progress, offset audiobook.TrackOffset, hasOffset bool) map[string]any {
	position := progress.PositionMS
	if hasOffset && position >= offset.OffsetMS {
		position -= offset.OffsetMS
	}
	percent := float64(0)
	if progress.DurationMS > 0 {
		percent = float64(progress.PositionMS) / float64(progress.DurationMS) * 100
	}
	payload := map[string]any{
		"book_id": progress.BookID, "track_id": progress.TrackID,
		"position_ms": position, "position_seconds": float64(position) / 1000,
		"duration_ms": progress.DurationMS, "duration_seconds": float64(progress.DurationMS) / 1000,
		"percent": percent, "completed": progress.Completed, "updated_at": progress.UpdatedAt,
	}
	if hasOffset {
		payload["chapter_index"] = offset.Index
	}
	return payload
}

func audiobookTrackOffset(store *audiobook.Store, ctx context.Context, bookID, trackID string) (audiobook.TrackOffset, bool) {
	offset, found, err := store.TrackOffset(ctx, bookID, trackID)
	if err != nil || !found {
		return audiobook.TrackOffset{}, false
	}
	return offset, true
}

func (s *server) startAudiobookScheduler() {
	s.runtime.goRun(func(ctx context.Context) {
		// Open and migrate the lightweight SQLite index before the first page request.
		// This never scans the audiobook directory; scans remain explicit/scheduled.
		if _, err := s.audiobookService(); err != nil {
			s.appendRuntimeLog("[audiobook] index warmup unavailable: %v", err)
		}
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.runAudiobookSchedulerTick(now)
			}
		}
	})
}

func (s *server) runAudiobookSchedulerTick(now time.Time) {
	cfg, err := core.LoadConfig(s.paths)
	if err != nil || !cfg.AudiobookEnabled || strings.TrimSpace(cfg.AudiobookRoot) == "" {
		s.audiobookSchedule.mu.Lock()
		s.audiobookSchedule.minutes = 0
		s.audiobookSchedule.nextRun = time.Time{}
		s.audiobookSchedule.mu.Unlock()
		return
	}
	minutes := core.NormalizeAudiobookScanInterval(cfg.AudiobookScanIntervalMinutes)
	s.audiobookSchedule.mu.Lock()
	if s.audiobookSchedule.minutes != minutes || s.audiobookSchedule.nextRun.IsZero() {
		s.audiobookSchedule.minutes = minutes
		s.audiobookSchedule.nextRun = now.Add(time.Duration(minutes) * time.Minute)
	}
	if now.Before(s.audiobookSchedule.nextRun) {
		s.audiobookSchedule.mu.Unlock()
		return
	}
	s.audiobookSchedule.nextRun = now.Add(time.Duration(minutes) * time.Minute)
	s.audiobookSchedule.mu.Unlock()
	store, err := s.audiobookService()
	if err != nil {
		s.appendRuntimeLog("[audiobook] scheduled scan unavailable: %v", err)
		return
	}
	if s.audiobookScan.Start(s.runtime.context(), strings.TrimSpace(cfg.AudiobookRoot), store) {
		s.appendRuntimeLog("[audiobook] scheduled scan started root=%s", cfg.AudiobookRoot)
	}
}

func (s *server) audiobookSchedulerNextRun() string {
	s.audiobookSchedule.mu.Lock()
	defer s.audiobookSchedule.mu.Unlock()
	if s.audiobookSchedule.nextRun.IsZero() {
		return ""
	}
	return s.audiobookSchedule.nextRun.UTC().Format(time.RFC3339)
}
