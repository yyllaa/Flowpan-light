package audiobook

import (
	"context"
	"strings"
)

type AuthorListOptions struct {
	Query string
	After string
	Limit int
}

type SeriesListOptions struct {
	Query string
	After string
	Limit int
}

type AuthorPage struct {
	Items []Author `json:"items"`
	Next  string   `json:"next,omitempty"`
}

type SeriesPage struct {
	Items []Series `json:"items"`
	Next  string   `json:"next,omitempty"`
}

type ScanRunPage struct {
	Items    []ScanRun `json:"items"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}

func (s *Store) SearchBooks(ctx context.Context, options BookListOptions) (BookPage, error) {
	return s.ListBooks(ctx, options)
}

func (s *Store) ListAuthors(ctx context.Context, options AuthorListOptions) (AuthorPage, error) {
	limit := pageLimit(options.Limit)
	query := "SELECT author, COUNT(*) FROM books WHERE deleted_at = '' AND author <> ''"
	args := make([]any, 0, 3)
	if value := strings.TrimSpace(options.Query); value != "" {
		query += " AND lower(author) LIKE ?"
		args = append(args, "%"+strings.ToLower(value)+"%")
	}
	if value := strings.TrimSpace(options.After); value != "" {
		query += " AND author > ?"
		args = append(args, value)
	}
	query += " GROUP BY author ORDER BY author COLLATE NOCASE, author LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return AuthorPage{}, err
	}
	defer func() { _ = rows.Close() }()
	page := AuthorPage{Items: make([]Author, 0, limit)}
	for rows.Next() {
		var author Author
		if err := rows.Scan(&author.Name, &author.BookCount); err != nil {
			return AuthorPage{}, err
		}
		page.Items = append(page.Items, author)
	}
	if err := rows.Err(); err != nil {
		return AuthorPage{}, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.Next = page.Items[len(page.Items)-1].Name
	}
	return page, nil
}

func (s *Store) ListSeries(ctx context.Context, options SeriesListOptions) (SeriesPage, error) {
	limit := pageLimit(options.Limit)
	query := `SELECT b.series, COUNT(*), COALESCE((
		SELECT preview.id FROM books preview
		WHERE preview.deleted_at = '' AND preview.series = b.series AND preview.cover_path <> ''
		ORDER BY preview.series_index, preview.sort_key
		LIMIT 1
	), '') FROM books b WHERE b.deleted_at = '' AND b.series <> ''`
	args := make([]any, 0, 3)
	if value := strings.TrimSpace(options.Query); value != "" {
		query += " AND lower(b.series) LIKE ?"
		args = append(args, "%"+strings.ToLower(value)+"%")
	}
	if value := strings.TrimSpace(options.After); value != "" {
		query += " AND b.series > ?"
		args = append(args, value)
	}
	query += " GROUP BY b.series ORDER BY b.series COLLATE NOCASE, b.series LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return SeriesPage{}, err
	}
	defer func() { _ = rows.Close() }()
	page := SeriesPage{Items: make([]Series, 0, limit)}
	for rows.Next() {
		var series Series
		if err := rows.Scan(&series.Name, &series.BookCount, &series.CoverBookID); err != nil {
			return SeriesPage{}, err
		}
		page.Items = append(page.Items, series)
	}
	if err := rows.Err(); err != nil {
		return SeriesPage{}, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.Next = page.Items[len(page.Items)-1].Name
	}
	return page, nil
}

func (s *Store) LibraryStats(ctx context.Context) (LibraryStats, error) {
	stats := LibraryStats{}
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(track_count), 0), COALESCE(SUM(duration_ms), 0),
		       COUNT(DISTINCT NULLIF(author, '')), COUNT(DISTINCT NULLIF(series, ''))
		FROM books WHERE deleted_at = ''
	`).Scan(&stats.BookCount, &stats.TrackCount, &stats.DurationMS, &stats.AuthorCount, &stats.SeriesCount)
	if err != nil {
		return LibraryStats{}, err
	}
	_ = s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT value) FROM books, json_each(books.genres)
		WHERE books.deleted_at = ''
	`).Scan(&stats.GenreCount)
	_ = s.db.QueryRowContext(ctx, `
		SELECT id, started_at FROM scan_runs ORDER BY started_at DESC, id DESC LIMIT 1
	`).Scan(&stats.LatestScanRun, &stats.LatestScanAt)
	return stats, nil
}

func (s *Store) ListScanRuns(ctx context.Context, root string, limit int) ([]ScanRun, error) {
	page, err := s.ListScanRunsPage(ctx, root, limit, 0)
	return page.Items, err
}

// ClearScanRuns removes finished scan history while leaving an active scan
// record available for progress and completion updates.
func (s *Store) ClearScanRuns(ctx context.Context, root string) (int, error) {
	query := "DELETE FROM scan_runs WHERE status <> ?"
	args := []any{scanStatusRunning}
	if strings.TrimSpace(root) != "" {
		resolved, err := absolutePath(root)
		if err != nil {
			return 0, err
		}
		query += " AND root_path = ?"
		args = append(args, resolved)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(deleted), nil
}

func (s *Store) ListScanRunsPage(ctx context.Context, root string, limit, offset int) (ScanRunPage, error) {
	limit = pageLimit(limit)
	if offset < 0 {
		offset = 0
	}
	page := ScanRunPage{Items: make([]ScanRun, 0, limit), Page: offset/limit + 1, PageSize: limit}
	query := `SELECT id, root_path, status, files_seen, books_seen, added_tracks, updated_tracks,
		renamed_tracks, unchanged_tracks, missing_tracks, missing_books, error, started_at, finished_at
		FROM scan_runs`
	filter := ""
	args := make([]any, 0, 1)
	if strings.TrimSpace(root) != "" {
		resolved, err := absolutePath(root)
		if err != nil {
			return ScanRunPage{}, err
		}
		filter = " WHERE root_path = ?"
		args = append(args, resolved)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM scan_runs"+filter, args...).Scan(&page.Total); err != nil {
		return ScanRunPage{}, err
	}
	query += filter + " ORDER BY started_at DESC, id DESC LIMIT ? OFFSET ?"
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return ScanRunPage{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return ScanRunPage{}, err
		}
		page.Items = append(page.Items, run)
	}
	return page, rows.Err()
}

func (s *Store) LatestCatalogScanRun(ctx context.Context, root string) (ScanRun, bool, error) {
	runs, err := s.ListScanRuns(ctx, root, 1)
	if err != nil {
		return ScanRun{}, false, err
	}
	if len(runs) == 0 {
		return ScanRun{}, false, nil
	}
	return runs[0], true, nil
}
