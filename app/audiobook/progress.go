package audiobook

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrBookNotFound  = errors.New("audiobook book not found")
	ErrTrackNotFound = errors.New("audiobook track not found")
)

type Progress struct {
	UserID                    string `json:"user_id"`
	BookID                    string `json:"book_id"`
	TrackID                   string `json:"track_id,omitempty"`
	PositionMS                int64  `json:"position_ms"`
	DurationMS                int64  `json:"duration_ms"`
	Completed                 bool   `json:"completed"`
	HideFromContinueListening bool   `json:"hide_from_continue_listening"`
	UpdatedAt                 string `json:"updated_at"`
}

type Bookmark struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	BookID     string `json:"book_id"`
	TrackID    string `json:"track_id,omitempty"`
	PositionMS int64  `json:"position_ms"`
	Note       string `json:"note,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type TrackBoundary struct {
	ID    string
	EndMS int64
}

func (s *Store) TrackBoundaries(ctx context.Context, bookID string) ([]TrackBoundary, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, duration_ms FROM tracks
		WHERE book_id = ? AND deleted_at = ''
		ORDER BY disc_number, track_number, filename COLLATE NOCASE, id
	`, strings.TrimSpace(bookID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	boundaries := make([]TrackBoundary, 0, 256)
	var endMS int64
	for rows.Next() {
		var id string
		var durationMS int64
		if err := rows.Scan(&id, &durationMS); err != nil {
			return nil, err
		}
		if durationMS > 0 {
			endMS += durationMS
		}
		boundaries = append(boundaries, TrackBoundary{ID: id, EndMS: endMS})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(boundaries) == 0 {
		return nil, ErrTrackNotFound
	}
	return boundaries, nil
}

func (s *Store) GetProgress(ctx context.Context, userID, bookID string) (Progress, bool, error) {
	if err := s.ready(); err != nil {
		return Progress{}, false, err
	}
	userID, bookID = strings.TrimSpace(userID), strings.TrimSpace(bookID)
	if userID == "" || bookID == "" {
		return Progress{}, false, fmt.Errorf("user and book IDs are required")
	}
	progress, err := scanProgress(s.db.QueryRowContext(ctx, `
		SELECT user_id, book_id, track_id, position_ms, duration_ms, completed, hide_from_continue_listening, updated_at
		FROM progress WHERE user_id = ? AND book_id = ?
	`, userID, bookID))
	if err == sql.ErrNoRows {
		return Progress{}, false, nil
	}
	return progress, err == nil, err
}

func (s *Store) ListProgress(ctx context.Context, userID string) ([]Progress, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("user ID is required")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, book_id, track_id, position_ms, duration_ms, completed, hide_from_continue_listening, updated_at
		FROM progress WHERE user_id = ? ORDER BY updated_at DESC, book_id
		LIMIT ?
	`, userID, MaxPageSize)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]Progress, 0, MaxPageSize)
	for rows.Next() {
		item, err := scanProgress(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// UpsertProgress applies an update only when it is newer than the stored value.
// The returned bool reports whether the incoming update won the conflict check.
func (s *Store) UpsertProgress(ctx context.Context, progress Progress) (Progress, bool, error) {
	if err := s.ready(); err != nil {
		return Progress{}, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Progress{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	stored, applied, err := s.upsertProgressTx(ctx, tx, progress)
	if err != nil {
		return Progress{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Progress{}, false, err
	}
	return stored, applied, nil
}

func (s *Store) DeleteProgress(ctx context.Context, userID, bookID string) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	userID, bookID = strings.TrimSpace(userID), strings.TrimSpace(bookID)
	if userID == "" || bookID == "" {
		return false, fmt.Errorf("user and book IDs are required")
	}
	result, err := s.db.ExecContext(ctx, "DELETE FROM progress WHERE user_id = ? AND book_id = ?", userID, bookID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

func (s *Store) CreateBookmark(ctx context.Context, userID, bookID string, positionMS int64, note string) (Bookmark, error) {
	if err := s.ready(); err != nil {
		return Bookmark{}, err
	}
	userID, bookID = strings.TrimSpace(userID), strings.TrimSpace(bookID)
	if userID == "" || bookID == "" || positionMS < 0 {
		return Bookmark{}, fmt.Errorf("valid user, book, and position are required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Bookmark{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := activeBook(ctx, tx, bookID); err != nil {
		return Bookmark{}, err
	}
	if existing, found, err := bookmarkAt(ctx, tx, userID, bookID, positionMS); err != nil {
		return Bookmark{}, err
	} else if found {
		existing.Note = strings.TrimSpace(note)
		existing.UpdatedAt = s.timestamp()
		if _, err := tx.ExecContext(ctx, "UPDATE bookmarks SET note = ?, updated_at = ? WHERE id = ?", existing.Note, existing.UpdatedAt, existing.ID); err != nil {
			return Bookmark{}, err
		}
		if err := tx.Commit(); err != nil {
			return Bookmark{}, err
		}
		return existing, nil
	}
	id, err := newID("bookmark")
	if err != nil {
		return Bookmark{}, err
	}
	now := s.timestamp()
	trackID, err := trackIDAtPosition(ctx, tx, bookID, positionMS)
	if err != nil {
		return Bookmark{}, err
	}
	bookmark := Bookmark{
		ID: id, UserID: userID, BookID: bookID, TrackID: trackID,
		PositionMS: positionMS, Note: strings.TrimSpace(note), CreatedAt: now, UpdatedAt: now,
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO bookmarks(id, user_id, book_id, track_id, position_ms, note, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
	`, bookmark.ID, bookmark.UserID, bookmark.BookID, bookmark.TrackID, bookmark.PositionMS, bookmark.Note, bookmark.CreatedAt, bookmark.UpdatedAt)
	if err != nil {
		return Bookmark{}, err
	}
	if err := tx.Commit(); err != nil {
		return Bookmark{}, err
	}
	return bookmark, nil
}

func (s *Store) GetBookmark(ctx context.Context, userID, bookID string, positionMS int64) (Bookmark, bool, error) {
	if err := s.ready(); err != nil {
		return Bookmark{}, false, err
	}
	return bookmarkAt(ctx, s.db, strings.TrimSpace(userID), strings.TrimSpace(bookID), positionMS)
}

func (s *Store) ListBookmarks(ctx context.Context, userID, bookID string) ([]Bookmark, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	userID, bookID = strings.TrimSpace(userID), strings.TrimSpace(bookID)
	if userID == "" || bookID == "" {
		return nil, fmt.Errorf("user and book IDs are required")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, book_id, track_id, position_ms, note, created_at, updated_at
		FROM bookmarks WHERE user_id = ? AND book_id = ? ORDER BY position_ms, id
		LIMIT ?
	`, userID, bookID, MaxPageSize)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]Bookmark, 0, MaxPageSize)
	for rows.Next() {
		item, err := scanBookmark(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListUserBookmarks(ctx context.Context, userID string, limit int) ([]Bookmark, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("user ID is required")
	}
	limit = pageLimit(limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, book_id, track_id, position_ms, note, created_at, updated_at
		FROM bookmarks WHERE user_id = ? ORDER BY updated_at DESC, id
		LIMIT ?
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]Bookmark, 0, limit)
	for rows.Next() {
		item, err := scanBookmark(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) UpdateBookmark(ctx context.Context, userID, bookID string, positionMS int64, note string) (Bookmark, bool, error) {
	if err := s.ready(); err != nil {
		return Bookmark{}, false, err
	}
	userID, bookID = strings.TrimSpace(userID), strings.TrimSpace(bookID)
	if userID == "" || bookID == "" || positionMS < 0 {
		return Bookmark{}, false, fmt.Errorf("valid user, book, and position are required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Bookmark{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	bookmark, found, err := bookmarkAt(ctx, tx, userID, bookID, positionMS)
	if err != nil || !found {
		return Bookmark{}, found, err
	}
	bookmark.Note = strings.TrimSpace(note)
	bookmark.UpdatedAt = s.timestamp()
	if _, err := tx.ExecContext(ctx, "UPDATE bookmarks SET note = ?, updated_at = ? WHERE id = ?", bookmark.Note, bookmark.UpdatedAt, bookmark.ID); err != nil {
		return Bookmark{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Bookmark{}, false, err
	}
	return bookmark, true, nil
}

func (s *Store) DeleteBookmark(ctx context.Context, userID, bookID string, positionMS int64) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	userID, bookID = strings.TrimSpace(userID), strings.TrimSpace(bookID)
	if userID == "" || bookID == "" || positionMS < 0 {
		return false, fmt.Errorf("valid user, book, and position are required")
	}
	result, err := s.db.ExecContext(ctx, "DELETE FROM bookmarks WHERE user_id = ? AND book_id = ? AND position_ms = ?", userID, bookID, positionMS)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

func (s *Store) upsertProgressTx(ctx context.Context, tx *sql.Tx, progress Progress) (Progress, bool, error) {
	automaticTimestamp := strings.TrimSpace(progress.UpdatedAt) == ""
	progress.UserID = strings.TrimSpace(progress.UserID)
	progress.BookID = strings.TrimSpace(progress.BookID)
	progress.TrackID = strings.TrimSpace(progress.TrackID)
	if progress.UserID == "" || progress.BookID == "" || progress.PositionMS < 0 || progress.DurationMS < 0 {
		return Progress{}, false, fmt.Errorf("invalid progress")
	}
	if progress.DurationMS > 0 && progress.PositionMS > progress.DurationMS {
		progress.PositionMS = progress.DurationMS
	}
	if err := activeBook(ctx, tx, progress.BookID); err != nil {
		return Progress{}, false, err
	}
	if progress.TrackID != "" {
		if err := activeTrack(ctx, tx, progress.BookID, progress.TrackID); err != nil {
			return Progress{}, false, err
		}
	} else {
		var err error
		progress.TrackID, err = trackIDAtPosition(ctx, tx, progress.BookID, progress.PositionMS)
		if err != nil {
			return Progress{}, false, err
		}
	}
	updatedAt, incomingTime, err := s.normalizedTimestamp(progress.UpdatedAt)
	if err != nil {
		return Progress{}, false, err
	}
	progress.UpdatedAt = updatedAt
	existing, err := scanProgress(tx.QueryRowContext(ctx, `
		SELECT user_id, book_id, track_id, position_ms, duration_ms, completed, hide_from_continue_listening, updated_at
		FROM progress WHERE user_id = ? AND book_id = ?
	`, progress.UserID, progress.BookID))
	switch {
	case err == nil:
		existingTime, parseErr := time.Parse(time.RFC3339Nano, existing.UpdatedAt)
		if parseErr != nil {
			return Progress{}, false, fmt.Errorf("invalid stored progress timestamp: %w", parseErr)
		}
		if !incomingTime.After(existingTime) {
			if !automaticTimestamp {
				return existing, false, nil
			}
			incomingTime = existingTime.Add(time.Nanosecond)
			progress.UpdatedAt = incomingTime.Format(time.RFC3339Nano)
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE progress SET track_id = ?, position_ms = ?, duration_ms = ?, completed = ?,
				hide_from_continue_listening = ?, updated_at = ?
			WHERE user_id = ? AND book_id = ?
		`, progress.TrackID, progress.PositionMS, progress.DurationMS, progress.Completed,
			progress.HideFromContinueListening, progress.UpdatedAt, progress.UserID, progress.BookID)
	case err == sql.ErrNoRows:
		_, err = tx.ExecContext(ctx, `
			INSERT INTO progress(user_id, book_id, track_id, position_ms, duration_ms, completed,
				hide_from_continue_listening, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		`, progress.UserID, progress.BookID, progress.TrackID, progress.PositionMS, progress.DurationMS,
			progress.Completed, progress.HideFromContinueListening, progress.UpdatedAt)
	default:
		return Progress{}, false, err
	}
	if err != nil {
		return Progress{}, false, err
	}
	return progress, true, nil
}

func (s *Store) ready() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("audiobook store is closed")
	}
	return nil
}

func (s *Store) normalizedTimestamp(value string) (string, time.Time, error) {
	if strings.TrimSpace(value) == "" {
		now := time.Now()
		if s.now != nil {
			now = s.now()
		}
		now = now.UTC()
		return now.Format(time.RFC3339Nano), now, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("invalid timestamp: %w", err)
	}
	parsed = parsed.UTC()
	return parsed.Format(time.RFC3339Nano), parsed, nil
}

func activeBook(ctx context.Context, q queryRower, bookID string) error {
	var exists int
	err := q.QueryRowContext(ctx,
		"SELECT 1 FROM books WHERE id = ? AND deleted_at = ''",
		strings.TrimSpace(bookID),
	).Scan(&exists)
	if err == sql.ErrNoRows {
		return ErrBookNotFound
	}
	return err
}

func activeTrack(ctx context.Context, q queryRower, bookID, trackID string) error {
	var exists int
	err := q.QueryRowContext(ctx, `
		SELECT 1 FROM tracks WHERE id = ? AND book_id = ? AND deleted_at = ''
	`, strings.TrimSpace(trackID), strings.TrimSpace(bookID)).Scan(&exists)
	if err == sql.ErrNoRows {
		return ErrTrackNotFound
	}
	return err
}

func trackIDAtPosition(ctx context.Context, q queryRower, bookID string, positionMS int64) (string, error) {
	var id sql.NullString
	err := q.QueryRowContext(ctx, `
		WITH ordered AS (
			SELECT id, duration_ms,
				ROW_NUMBER() OVER (
					ORDER BY disc_number, track_number, filename COLLATE NOCASE, id
				) AS ordinal,
				SUM(CASE WHEN duration_ms > 0 THEN duration_ms ELSE 0 END) OVER (
					ORDER BY disc_number, track_number, filename COLLATE NOCASE, id
					ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
				) AS end_ms
			FROM tracks
			WHERE book_id = ? AND deleted_at = ''
		)
		SELECT COALESCE(
			(SELECT id FROM ordered
			 WHERE duration_ms > 0 AND ? < end_ms
			 ORDER BY ordinal LIMIT 1),
			(SELECT id FROM ordered
			 ORDER BY CASE WHEN ? = 0 THEN ordinal ELSE -ordinal END LIMIT 1)
		)
	`, strings.TrimSpace(bookID), positionMS, positionMS).Scan(&id)
	if err != nil {
		return "", err
	}
	if !id.Valid {
		return "", ErrTrackNotFound
	}
	return id.String, nil
}

func scanProgress(row rowScanner) (Progress, error) {
	var progress Progress
	err := row.Scan(&progress.UserID, &progress.BookID, &progress.TrackID, &progress.PositionMS,
		&progress.DurationMS, &progress.Completed, &progress.HideFromContinueListening, &progress.UpdatedAt)
	return progress, err
}

func scanBookmark(row rowScanner) (Bookmark, error) {
	var bookmark Bookmark
	err := row.Scan(&bookmark.ID, &bookmark.UserID, &bookmark.BookID, &bookmark.TrackID,
		&bookmark.PositionMS, &bookmark.Note, &bookmark.CreatedAt, &bookmark.UpdatedAt)
	return bookmark, err
}

func bookmarkAt(ctx context.Context, q queryRower, userID, bookID string, positionMS int64) (Bookmark, bool, error) {
	bookmark, err := scanBookmark(q.QueryRowContext(ctx, `
		SELECT id, user_id, book_id, track_id, position_ms, note, created_at, updated_at
		FROM bookmarks WHERE user_id = ? AND book_id = ? AND position_ms = ? ORDER BY id LIMIT 1
	`, userID, bookID, positionMS))
	if err == sql.ErrNoRows {
		return Bookmark{}, false, nil
	}
	return bookmark, err == nil, err
}
