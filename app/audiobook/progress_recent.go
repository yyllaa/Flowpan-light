package audiobook

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type RecentProgressItem struct {
	Progress Progress
	Book     Book
}

type RecentProgressListOptions struct {
	Query  string
	Limit  int
	Offset int
}

type RecentProgressPage struct {
	Items []RecentProgressItem
	Total int
}

type TrackOffset struct {
	OffsetMS   int64
	DurationMS int64
	Index      int
}

// TrackOffset returns one track's ordered start offset without loading the book.
func (s *Store) TrackOffset(ctx context.Context, bookID, trackID string) (TrackOffset, bool, error) {
	if err := s.ready(); err != nil {
		return TrackOffset{}, false, err
	}
	bookID, trackID = strings.TrimSpace(bookID), strings.TrimSpace(trackID)
	if bookID == "" || trackID == "" {
		return TrackOffset{}, false, nil
	}
	var disc, number int
	var filename string
	var result TrackOffset
	err := s.db.QueryRowContext(ctx, `
		SELECT disc_number, track_number, filename, duration_ms
		FROM tracks WHERE book_id = ? AND id = ? AND deleted_at = ''
	`, bookID, trackID).Scan(&disc, &number, &filename, &result.DurationMS)
	if err == sql.ErrNoRows {
		return TrackOffset{}, false, nil
	}
	if err != nil {
		return TrackOffset{}, false, err
	}
	err = s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(duration_ms), 0), COUNT(*) FROM tracks
		WHERE book_id = ? AND deleted_at = ''
		  AND (disc_number, track_number, filename COLLATE NOCASE, id) < (?, ?, ? COLLATE NOCASE, ?)
	`, bookID, disc, number, filename, trackID).Scan(&result.OffsetMS, &result.Index)
	return result, err == nil, err
}

const recentProgressWithBooksSelect = `
	SELECT p.user_id, p.book_id, p.track_id, p.position_ms, p.duration_ms, p.completed,
	       p.hide_from_continue_listening, p.updated_at,
	       b.id, b.root_path, b.path, b.rel_path, b.title, b.subtitle, b.author, b.narrator, b.series,
	       b.series_index, b.publisher, b.published_year, b.language, b.isbn, b.asin, b.genres,
	       b.tags, b.explicit, b.abridged, b.description, b.cover_path, b.year, b.track_count, b.duration_ms, b.deleted_at,
	       b.created_at, b.updated_at`

const recentProgressWithBooksFrom = `
	FROM progress p
	JOIN books b ON b.id = p.book_id AND b.deleted_at = ''
	WHERE p.user_id = ? AND p.completed = 0 AND p.hide_from_continue_listening = 0 AND p.position_ms > 0`

const recentProgressWithBooksOrder = `
	ORDER BY p.updated_at DESC, p.book_id`

const recentProgressWithBooksQuery = recentProgressWithBooksSelect + recentProgressWithBooksFrom + recentProgressWithBooksOrder + `
	LIMIT ? OFFSET ?
`

// ListRecentProgress is the bounded source for continue-listening views.
func (s *Store) ListRecentProgress(ctx context.Context, userID string, limit int) ([]Progress, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("user ID is required")
	}
	limit = pageLimit(limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.user_id, p.book_id, p.track_id, p.position_ms, p.duration_ms, p.completed,
		       p.hide_from_continue_listening, p.updated_at
		FROM progress p
		JOIN books b ON b.id = p.book_id AND b.deleted_at = ''
		WHERE p.user_id = ? AND p.completed = 0 AND p.hide_from_continue_listening = 0 AND p.position_ms > 0
		ORDER BY p.updated_at DESC, p.book_id
		LIMIT ?
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]Progress, 0, limit)
	for rows.Next() {
		item, err := scanProgress(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListRecentProgressWithBooks returns continue-listening state and its books in one query.
func (s *Store) ListRecentProgressWithBooks(ctx context.Context, userID string, limit int) ([]RecentProgressItem, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("user ID is required")
	}
	limit = pageLimit(limit)
	return s.listRecentProgressWithBooks(ctx, userID, "", limit, 0)
}

// ListRecentProgressWithBooksPage filters and paginates continue-listening books.
func (s *Store) ListRecentProgressWithBooksPage(ctx context.Context, userID string, options RecentProgressListOptions) (RecentProgressPage, error) {
	if err := s.ready(); err != nil {
		return RecentProgressPage{}, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return RecentProgressPage{}, fmt.Errorf("user ID is required")
	}
	options.Limit = pageLimit(options.Limit)
	if options.Offset < 0 {
		options.Offset = 0
	}
	filter, filterArgs := recentProgressBookFilter(options.Query)
	countArgs := append([]any{userID}, filterArgs...)
	page := RecentProgressPage{Items: make([]RecentProgressItem, 0)}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*)"+recentProgressWithBooksFrom+filter, countArgs...).Scan(&page.Total); err != nil {
		return RecentProgressPage{}, err
	}
	if options.Offset >= page.Total {
		return page, nil
	}
	items, err := s.listRecentProgressWithBooks(ctx, userID, options.Query, options.Limit, options.Offset)
	if err != nil {
		return RecentProgressPage{}, err
	}
	page.Items = items
	return page, nil
}

func (s *Store) listRecentProgressWithBooks(ctx context.Context, userID, query string, limit, offset int) ([]RecentProgressItem, error) {
	filter, filterArgs := recentProgressBookFilter(query)
	args := append([]any{userID}, filterArgs...)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, recentProgressWithBooksSelect+recentProgressWithBooksFrom+filter+recentProgressWithBooksOrder+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]RecentProgressItem, 0, limit)
	for rows.Next() {
		item, err := scanRecentProgressItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func recentProgressBookFilter(query string) (string, []any) {
	value := strings.TrimSpace(query)
	if value == "" {
		return "", nil
	}
	value = "%" + strings.ToLower(value) + "%"
	return ` AND (
		lower(b.title) LIKE ? OR lower(b.subtitle) LIKE ? OR lower(b.author) LIKE ? OR
		lower(b.narrator) LIKE ? OR lower(b.series) LIKE ? OR lower(b.isbn) LIKE ? OR lower(b.asin) LIKE ?
	)`, []any{value, value, value, value, value, value, value}
}

// TrackOffsets returns ordered start offsets for a set of books in one query.
func (s *Store) TrackOffsets(ctx context.Context, bookIDs []string) (map[string]map[string]TrackOffset, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(bookIDs))
	seen := make(map[string]struct{}, len(bookIDs))
	for _, id := range bookIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	offsets := make(map[string]map[string]TrackOffset, len(ids))
	if len(ids) == 0 {
		return offsets, nil
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT book_id, id, duration_ms
		FROM tracks
		WHERE deleted_at = '' AND book_id IN (`+placeholders+`)
		ORDER BY book_id, disc_number, track_number, filename COLLATE NOCASE, id
	`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	currentBook := ""
	var offset int64
	index := 0
	for rows.Next() {
		var bookID, trackID string
		var duration int64
		if err := rows.Scan(&bookID, &trackID, &duration); err != nil {
			return nil, err
		}
		if bookID != currentBook {
			currentBook = bookID
			offset = 0
			index = 0
		}
		if offsets[bookID] == nil {
			offsets[bookID] = make(map[string]TrackOffset)
		}
		offsets[bookID][trackID] = TrackOffset{OffsetMS: offset, DurationMS: duration, Index: index}
		offset += duration
		index++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return offsets, nil
}

func scanRecentProgressItem(row rowScanner) (RecentProgressItem, error) {
	var item RecentProgressItem
	var genres, tags string
	err := row.Scan(
		&item.Progress.UserID, &item.Progress.BookID, &item.Progress.TrackID, &item.Progress.PositionMS,
		&item.Progress.DurationMS, &item.Progress.Completed, &item.Progress.HideFromContinueListening,
		&item.Progress.UpdatedAt,
		&item.Book.ID, &item.Book.RootPath, &item.Book.Path, &item.Book.RelPath, &item.Book.Title,
		&item.Book.Subtitle, &item.Book.Author, &item.Book.Narrator, &item.Book.Series,
		&item.Book.SeriesIndex, &item.Book.Publisher, &item.Book.PublishedYear, &item.Book.Language,
		&item.Book.ISBN, &item.Book.ASIN, &genres, &tags, &item.Book.Explicit, &item.Book.Abridged,
		&item.Book.Description, &item.Book.CoverPath,
		&item.Book.Year, &item.Book.TrackCount, &item.Book.DurationMS, &item.Book.DeletedAt,
		&item.Book.CreatedAt, &item.Book.UpdatedAt,
	)
	if err != nil {
		return RecentProgressItem{}, err
	}
	item.Book.Genres = decodeStringList(genres)
	item.Book.Tags = decodeStringList(tags)
	return item, nil
}
