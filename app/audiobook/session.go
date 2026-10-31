package audiobook

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const DefaultSessionTTL = 24 * time.Hour

const progressFinishTimeRemainingMS int64 = 10 * 1000

// IsProgressFinished follows Audiobookshelf's default completion rule: less
// than ten seconds remaining counts as finished.
func IsProgressFinished(positionMS, durationMS int64) bool {
	return durationMS > 0 && durationMS-positionMS < progressFinishTimeRemainingMS
}

var (
	ErrSessionNotFound  = errors.New("audiobook session not found")
	ErrSessionForbidden = errors.New("audiobook session belongs to another user")
	ErrUnsafeMediaPath  = errors.New("unsafe audiobook media path")
)

const sessionColumns = `id, user_id, book_id, track_id, position_ms, client, expires_at, created_at, updated_at`

type Session struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	BookID     string `json:"book_id"`
	TrackID    string `json:"track_id,omitempty"`
	PositionMS int64  `json:"position_ms"`
	Client     string `json:"client,omitempty"`
	ExpiresAt  string `json:"expires_at"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type SessionSync struct {
	TrackID        string `json:"track_id,omitempty"`
	PositionMS     int64  `json:"position_ms"`
	DurationMS     int64  `json:"duration_ms"`
	TimeListenedMS int64  `json:"time_listened_ms,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type OfflineSession struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id,omitempty"`
	BookID     string `json:"book_id"`
	TrackID    string `json:"track_id,omitempty"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Client     string `json:"client,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type OfflineSyncResult struct {
	ID             string `json:"id"`
	Success        bool   `json:"success"`
	ProgressSynced bool   `json:"progressSynced"`
	Error          string `json:"error,omitempty"`
}

func (s *Store) CreateSession(ctx context.Context, session Session) (Session, error) {
	if err := s.ready(); err != nil {
		return Session{}, err
	}
	session.UserID = strings.TrimSpace(session.UserID)
	session.BookID = strings.TrimSpace(session.BookID)
	session.TrackID = strings.TrimSpace(session.TrackID)
	session.Client = strings.TrimSpace(session.Client)
	if session.UserID == "" || session.BookID == "" || session.PositionMS < 0 {
		return Session{}, fmt.Errorf("invalid session")
	}
	if len(session.Client) > 1024 {
		return Session{}, fmt.Errorf("session client is too long")
	}
	if session.ID == "" {
		var err error
		session.ID, err = newID("play")
		if err != nil {
			return Session{}, err
		}
	} else {
		session.ID = strings.TrimSpace(session.ID)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := activeBook(ctx, tx, session.BookID); err != nil {
		return Session{}, err
	}
	if session.TrackID == "" {
		session.TrackID, err = trackIDAtPosition(ctx, tx, session.BookID, session.PositionMS)
	} else {
		err = activeTrack(ctx, tx, session.BookID, session.TrackID)
	}
	if err != nil {
		return Session{}, err
	}
	createdAt, createdTime, err := s.normalizedTimestamp(session.CreatedAt)
	if err != nil {
		return Session{}, err
	}
	session.CreatedAt = createdAt
	if strings.TrimSpace(session.UpdatedAt) == "" {
		session.UpdatedAt = session.CreatedAt
	} else if session.UpdatedAt, _, err = s.normalizedTimestamp(session.UpdatedAt); err != nil {
		return Session{}, err
	}
	if strings.TrimSpace(session.ExpiresAt) == "" {
		session.ExpiresAt = createdTime.Add(DefaultSessionTTL).Format(time.RFC3339Nano)
	} else {
		var expires time.Time
		if session.ExpiresAt, expires, err = s.normalizedTimestamp(session.ExpiresAt); err != nil {
			return Session{}, err
		}
		if !expires.After(createdTime) {
			return Session{}, fmt.Errorf("session expiry must be after creation")
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO sessions(id, user_id, book_id, track_id, position_ms, client, expires_at, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, session.ID, session.UserID, session.BookID, session.TrackID, session.PositionMS,
		session.Client, session.ExpiresAt, session.CreatedAt, session.UpdatedAt)
	if err != nil {
		return Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, err
	}
	return session, nil
}

func (s *Store) GetSession(ctx context.Context, sessionID, userID string) (Session, error) {
	if err := s.ready(); err != nil {
		return Session{}, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return Session{}, ErrSessionForbidden
	}
	return s.getOpenSession(ctx, strings.TrimSpace(sessionID), userID)
}

func (s *Store) GetPublicSession(ctx context.Context, sessionID string) (Session, error) {
	if err := s.ready(); err != nil {
		return Session{}, err
	}
	return s.getOpenSession(ctx, strings.TrimSpace(sessionID), "")
}

func (s *Store) getOpenSession(ctx context.Context, sessionID, userID string) (Session, error) {
	if sessionID == "" {
		return Session{}, ErrSessionNotFound
	}
	session, err := scanSession(s.db.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE id = ?", sessionID))
	if err == sql.ErrNoRows {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if userID != "" && session.UserID != userID {
		return Session{}, ErrSessionForbidden
	}
	if !s.sessionIsOpen(session) {
		return Session{}, ErrSessionNotFound
	}
	return session, nil
}

func (s *Store) SyncSession(ctx context.Context, sessionID, userID string, update SessionSync) (Session, error) {
	if err := s.ready(); err != nil {
		return Session{}, err
	}
	if update.PositionMS < 0 || update.DurationMS < 0 || update.TimeListenedMS < 0 {
		return Session{}, fmt.Errorf("invalid session sync")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer func() { _ = tx.Rollback() }()
	session, err := s.openSessionTx(ctx, tx, sessionID, userID)
	if err != nil {
		return Session{}, err
	}
	session, update, stale, err := s.applySessionUpdate(ctx, tx, session, update)
	if err != nil {
		return Session{}, err
	}
	if stale {
		if err := tx.Commit(); err != nil {
			return Session{}, err
		}
		return session, nil
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE sessions SET track_id = ?, position_ms = ?, expires_at = ?, updated_at = ? WHERE id = ?
	`, session.TrackID, session.PositionMS, session.ExpiresAt, session.UpdatedAt, session.ID)
	if err != nil {
		return Session{}, err
	}
	if _, _, err := s.upsertProgressTx(ctx, tx, s.progressFromSession(ctx, tx, session, update)); err != nil {
		return Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, err
	}
	return session, nil
}

func (s *Store) CloseSession(ctx context.Context, sessionID, userID string, update *SessionSync) (Session, error) {
	if err := s.ready(); err != nil {
		return Session{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer func() { _ = tx.Rollback() }()
	session, err := s.openSessionTx(ctx, tx, sessionID, userID)
	if err != nil {
		return Session{}, err
	}
	sync := SessionSync{PositionMS: session.PositionMS, TrackID: session.TrackID}
	if update != nil {
		if update.PositionMS < 0 || update.DurationMS < 0 || update.TimeListenedMS < 0 {
			return Session{}, fmt.Errorf("invalid session sync")
		}
		sync = *update
	}
	session, sync, stale, err := s.applySessionUpdate(ctx, tx, session, sync)
	if err != nil {
		return Session{}, err
	}
	if !stale {
		if _, _, err := s.upsertProgressTx(ctx, tx, s.progressFromSession(ctx, tx, session, sync)); err != nil {
			return Session{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", session.ID); err != nil {
		return Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, err
	}
	return session, nil
}

// SyncOfflineSession records an offline session without allowing an older client
// timestamp to overwrite newer server progress.
func (s *Store) SyncOfflineSession(ctx context.Context, userID string, offline OfflineSession) (OfflineSyncResult, error) {
	result := OfflineSyncResult{ID: strings.TrimSpace(offline.ID)}
	if err := s.ready(); err != nil {
		return result, err
	}
	userID = strings.TrimSpace(userID)
	offline.UserID = strings.TrimSpace(offline.UserID)
	offline.BookID = strings.TrimSpace(offline.BookID)
	offline.TrackID = strings.TrimSpace(offline.TrackID)
	offline.Client = strings.TrimSpace(offline.Client)
	if result.ID == "" || userID == "" || offline.BookID == "" || offline.PositionMS < 0 || offline.DurationMS < 0 || strings.TrimSpace(offline.UpdatedAt) == "" {
		return result, fmt.Errorf("invalid offline session")
	}
	if offline.UserID != "" && offline.UserID != userID {
		return result, ErrSessionForbidden
	}
	if len(offline.Client) > 1024 {
		return result, fmt.Errorf("session client is too long")
	}
	updatedAt, updatedTime, err := s.normalizedTimestamp(offline.UpdatedAt)
	if err != nil {
		return result, err
	}
	createdAt := updatedAt
	if strings.TrimSpace(offline.StartedAt) != "" {
		createdAt, _, err = s.normalizedTimestamp(offline.StartedAt)
		if err != nil {
			return result, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := activeBook(ctx, tx, offline.BookID); err != nil {
		return result, err
	}
	if offline.DurationMS == 0 {
		if book, found, err := lookupBookByID(ctx, tx, offline.BookID); err != nil {
			return result, err
		} else if found {
			offline.DurationMS = book.DurationMS
		}
	}
	if offline.TrackID == "" {
		offline.TrackID, err = trackIDAtPosition(ctx, tx, offline.BookID, offline.PositionMS)
	} else {
		err = activeTrack(ctx, tx, offline.BookID, offline.TrackID)
	}
	if err != nil {
		return result, err
	}
	existing, err := scanSession(tx.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE id = ?", result.ID))
	if err != nil && err != sql.ErrNoRows {
		return result, err
	}
	if err == nil {
		if existing.UserID != userID {
			return result, ErrSessionForbidden
		}
		if s.sessionIsOpen(existing) {
			return result, fmt.Errorf("offline session ID collides with an open session")
		}
		existingTime, parseErr := time.Parse(time.RFC3339Nano, existing.UpdatedAt)
		if parseErr != nil {
			return result, parseErr
		}
		if !updatedTime.After(existingTime) {
			result.Success = true
			if err := tx.Commit(); err != nil {
				return result, err
			}
			return result, nil
		}
	}
	progress := Progress{
		UserID: userID, BookID: offline.BookID, TrackID: offline.TrackID,
		PositionMS: offline.PositionMS, DurationMS: offline.DurationMS,
		Completed: IsProgressFinished(offline.PositionMS, offline.DurationMS),
		UpdatedAt: updatedAt,
	}
	_, applied, err := s.upsertProgressTx(ctx, tx, progress)
	if err != nil {
		return result, err
	}
	closedExpiry := time.Unix(0, 0).UTC().Format(time.RFC3339Nano)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO sessions(id, user_id, book_id, track_id, position_ms, client, expires_at, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET book_id = excluded.book_id, track_id = excluded.track_id,
			position_ms = excluded.position_ms, client = excluded.client, expires_at = excluded.expires_at,
			created_at = excluded.created_at, updated_at = excluded.updated_at
	`, result.ID, userID, offline.BookID, offline.TrackID, offline.PositionMS, offline.Client,
		closedExpiry, createdAt, updatedAt)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	result.Success = true
	result.ProgressSynced = applied
	return result, nil
}

func (s *Store) AllTracks(ctx context.Context, bookID string) ([]Track, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	bookID = strings.TrimSpace(bookID)
	if _, found, err := s.GetBook(ctx, bookID); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrBookNotFound
	}
	tracks := make([]Track, 0)
	var after string
	for {
		page, err := s.ListTracks(ctx, bookID, TrackListOptions{After: after, Limit: MaxPageSize})
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, page.Items...)
		if page.Next == "" {
			return tracks, nil
		}
		after = page.Next
	}
}

func (s *Store) TrackAt(ctx context.Context, bookID string, index int) (Track, error) {
	if err := s.ready(); err != nil {
		return Track{}, err
	}
	bookID = strings.TrimSpace(bookID)
	if index < 1 {
		return Track{}, ErrTrackNotFound
	}
	if _, found, err := s.GetBook(ctx, bookID); err != nil {
		return Track{}, err
	} else if !found {
		return Track{}, ErrBookNotFound
	}
	track, err := scanTrack(s.db.QueryRowContext(ctx, `
		SELECT `+trackColumns+` FROM tracks
		WHERE book_id = ? AND deleted_at = ''
		ORDER BY disc_number, track_number, filename COLLATE NOCASE, id
		LIMIT 1 OFFSET ?
	`, bookID, index-1))
	if err == sql.ErrNoRows {
		return Track{}, ErrTrackNotFound
	}
	return track, err
}

func (s *Store) OpenTrackAt(ctx context.Context, bookID string, index int) (Track, *os.File, error) {
	if err := s.ready(); err != nil {
		return Track{}, nil, err
	}
	bookID = strings.TrimSpace(bookID)
	if index < 1 {
		return Track{}, nil, ErrTrackNotFound
	}
	book, track, err := scanPlayableTrack(s.db.QueryRowContext(ctx, `
		SELECT b.id, b.root_path, b.path, t.*
		FROM books b
		JOIN (
			SELECT `+trackColumns+` FROM tracks
			WHERE book_id = ? AND deleted_at = ''
			ORDER BY disc_number, track_number, filename COLLATE NOCASE, id
			LIMIT 1 OFFSET ?
		) t ON t.book_id = b.id
		WHERE b.id = ? AND b.deleted_at = ''
	`, bookID, index-1, bookID))
	if err == sql.ErrNoRows {
		return Track{}, nil, s.playbackLookupError(ctx, bookID)
	}
	if err != nil {
		return Track{}, nil, err
	}
	file, err := OpenBookTrack(book, track)
	if err != nil {
		return Track{}, nil, err
	}
	return track, file, nil
}

func (s *Store) OpenTrackFile(ctx context.Context, bookID, trackID string) (Track, *os.File, error) {
	if err := s.ready(); err != nil {
		return Track{}, nil, err
	}
	bookID = strings.TrimSpace(bookID)
	trackID = strings.TrimSpace(trackID)
	book, track, err := scanPlayableTrack(s.db.QueryRowContext(ctx, `
		SELECT b.id, b.root_path, b.path, t.*
		FROM books b
		JOIN (
			SELECT `+trackColumns+` FROM tracks WHERE id = ? AND deleted_at = ''
		) t ON t.book_id = b.id
		WHERE b.id = ? AND b.deleted_at = ''
	`, trackID, bookID))
	if err == sql.ErrNoRows {
		return Track{}, nil, s.playbackLookupError(ctx, bookID)
	}
	if err != nil {
		return Track{}, nil, err
	}
	file, err := OpenBookTrack(book, track)
	if err != nil {
		return Track{}, nil, err
	}
	return track, file, nil
}

func (s *Store) playbackLookupError(ctx context.Context, bookID string) error {
	if _, found, err := s.GetBook(ctx, bookID); err != nil {
		return err
	} else if !found {
		return ErrBookNotFound
	}
	return ErrTrackNotFound
}

func OpenBookTrack(book Book, track Track) (*os.File, error) {
	if book.ID == "" || track.BookID != book.ID || !samePath(track.RootPath, book.RootPath) {
		return nil, ErrUnsafeMediaPath
	}
	if track.CloudAccountID > 0 && track.CloudFileID > 0 && track.CloudPickcode != "" {
		return nil, nil
	}
	return openContainedRegularFile(book, track.Path)
}

func (s *Store) OpenCover(ctx context.Context, bookID string) (Book, *os.File, error) {
	if err := s.ready(); err != nil {
		return Book{}, nil, err
	}
	book, found, err := s.GetBook(ctx, strings.TrimSpace(bookID))
	if err != nil {
		return Book{}, nil, err
	}
	if !found {
		return Book{}, nil, ErrBookNotFound
	}
	if strings.TrimSpace(book.CoverPath) == "" {
		return Book{}, nil, os.ErrNotExist
	}
	file, err := openContainedRegularFile(book, book.CoverPath)
	if err != nil {
		return Book{}, nil, err
	}
	return book, file, nil
}

func (s *Store) openSessionTx(ctx context.Context, tx *sql.Tx, sessionID, userID string) (Session, error) {
	session, err := scanSession(tx.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE id = ?", strings.TrimSpace(sessionID)))
	if err == sql.ErrNoRows {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if session.UserID != strings.TrimSpace(userID) {
		return Session{}, ErrSessionForbidden
	}
	if !s.sessionIsOpen(session) {
		return Session{}, ErrSessionNotFound
	}
	return session, nil
}

func (s *Store) sessionIsOpen(session Session) bool {
	expires, err := time.Parse(time.RFC3339Nano, session.ExpiresAt)
	if err != nil {
		return false
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	return expires.After(now)
}

func (s *Store) applySessionUpdate(ctx context.Context, tx *sql.Tx, session Session, update SessionSync) (Session, SessionSync, bool, error) {
	explicitTimestamp := strings.TrimSpace(update.UpdatedAt) != ""
	updatedAt, updatedTime, err := s.normalizedTimestamp(update.UpdatedAt)
	if err != nil {
		return Session{}, SessionSync{}, false, err
	}
	previousTime, err := time.Parse(time.RFC3339Nano, session.UpdatedAt)
	if err != nil {
		return Session{}, SessionSync{}, false, err
	}
	if explicitTimestamp && !updatedTime.After(previousTime) {
		return session, update, true, nil
	}
	if !updatedTime.After(previousTime) {
		updatedTime = previousTime.Add(time.Nanosecond)
		updatedAt = updatedTime.UTC().Format(time.RFC3339Nano)
	}
	update.TrackID = strings.TrimSpace(update.TrackID)
	if update.TrackID == "" {
		update.TrackID, err = trackIDAtPosition(ctx, tx, session.BookID, update.PositionMS)
	} else {
		err = activeTrack(ctx, tx, session.BookID, update.TrackID)
	}
	if err != nil {
		return Session{}, SessionSync{}, false, err
	}
	session.TrackID = update.TrackID
	session.PositionMS = update.PositionMS
	session.UpdatedAt = updatedAt
	session.ExpiresAt = updatedTime.Add(DefaultSessionTTL).Format(time.RFC3339Nano)
	update.UpdatedAt = updatedAt
	return session, update, false, nil
}

func (s *Store) progressFromSession(ctx context.Context, tx *sql.Tx, session Session, update SessionSync) Progress {
	duration := update.DurationMS
	if duration == 0 {
		if book, found, err := lookupBookByID(ctx, tx, session.BookID); err == nil && found {
			duration = book.DurationMS
		}
	}
	return Progress{
		UserID: session.UserID, BookID: session.BookID, TrackID: session.TrackID,
		PositionMS: session.PositionMS, DurationMS: duration,
		Completed: IsProgressFinished(session.PositionMS, duration),
		UpdatedAt: session.UpdatedAt,
	}
}

func scanSession(row rowScanner) (Session, error) {
	var session Session
	err := row.Scan(&session.ID, &session.UserID, &session.BookID, &session.TrackID,
		&session.PositionMS, &session.Client, &session.ExpiresAt, &session.CreatedAt, &session.UpdatedAt)
	return session, err
}

func openContainedRegularFile(book Book, filename string) (*os.File, error) {
	root := filepath.Clean(strings.TrimSpace(book.RootPath))
	base := filepath.Clean(strings.TrimSpace(book.Path))
	target := filepath.Clean(strings.TrimSpace(filename))
	if root == "." || base == "." || target == "." || !filepath.IsAbs(root) || !filepath.IsAbs(base) || !filepath.IsAbs(target) {
		return nil, ErrUnsafeMediaPath
	}
	if !pathWithin(root, base) || !pathWithin(root, target) || !pathWithin(base, target) {
		return nil, ErrUnsafeMediaPath
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	resolvedBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil, err
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, err
	}
	if !pathWithin(resolvedRoot, resolvedBase) || !pathWithin(resolvedRoot, resolvedTarget) || !pathWithin(resolvedBase, resolvedTarget) {
		return nil, ErrUnsafeMediaPath
	}
	file, err := os.Open(resolvedTarget)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, ErrUnsafeMediaPath
	}
	return file, nil
}

func samePath(left, right string) bool {
	left, right = filepath.Clean(left), filepath.Clean(right)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}
