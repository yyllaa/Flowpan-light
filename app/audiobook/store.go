package audiobook

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
)

const bookColumns = `id, root_path, path, rel_path, title, subtitle, author, narrator, series,
	series_index, publisher, published_year, language, isbn, asin, genres, tags, explicit, abridged,
	description, cover_path, year, track_count, duration_ms, deleted_at, created_at, updated_at`

const trackColumns = `id, book_id, root_path, path, rel_path, filename, title, album, artist,
	album_artist, narrator, genre, description, year, disc_number, track_number, duration_ms,
	codec, bit_rate, size, mod_time_ns, fingerprint, embedded_cover, deleted_at, created_at, updated_at, media_mime, source_size, cloud_account_id, cloud_file_id, cloud_pickcode`

type Store struct {
	db      *sql.DB
	scanMu  sync.Mutex
	walkDir func(string, fs.WalkDirFunc) error
	probe   metadataProbe
	now     func() time.Time
}

func Open(configDir string) (*Store, error) {
	configDir = strings.TrimSpace(configDir)
	if configDir == "" {
		return nil, fmt.Errorf("audiobook config directory is empty")
	}
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, err
	}
	db, err := core.OpenSQLiteDB(filepath.Join(configDir, DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		return nil, err
	}
	store := &Store{db: db, walkDir: filepath.WalkDir, probe: probeMetadata, now: time.Now}
	if err := store.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) initSchema() error {
	return runAudiobookMigrations(s.db)
}

func (s *Store) ListBooks(ctx context.Context, options BookListOptions) (BookPage, error) {
	limit := pageLimit(options.Limit)
	filter, args, err := bookFilter(options)
	if err != nil {
		return BookPage{}, err
	}
	query := "SELECT " + bookColumns + " FROM books" + filter
	keyset := strings.TrimSpace(options.SortBy) == "" && !options.SortDesc
	if keyset {
		if options.After != "" {
			var cursor bookCursor
			if err := decodeCursor(options.After, &cursor); err != nil {
				return BookPage{}, err
			}
			query += " AND sort_key > ?"
			args = append(args, bookSortKey(cursor.Title, cursor.ID))
		}
		query += " ORDER BY sort_key LIMIT ?"
		args = append(args, limit+1)
		if options.After == "" && options.Offset > 0 {
			query += " OFFSET ?"
			args = append(args, options.Offset)
		}
	} else {
		direction := " ASC"
		if options.SortDesc {
			direction = " DESC"
		}
		column := bookSortColumn(options.SortBy)
		query += " ORDER BY " + column + direction
		if column != "sort_key" {
			query += ", sort_key" + direction
		}
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, max(options.Offset, 0))
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return BookPage{}, err
	}
	defer func() { _ = rows.Close() }()
	page := BookPage{Items: make([]Book, 0, limit)}
	for rows.Next() {
		book, err := scanBook(rows)
		if err != nil {
			return BookPage{}, err
		}
		page.Items = append(page.Items, book)
	}
	if err := rows.Err(); err != nil {
		return BookPage{}, err
	}
	if keyset && len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[len(page.Items)-1]
		page.Next, err = encodeCursor(bookCursor{Title: last.Title, ID: last.ID})
		if err != nil {
			return BookPage{}, err
		}
	}
	return page, nil
}

func (s *Store) CountBooks(ctx context.Context, options BookListOptions) (int, error) {
	filter, args, err := bookFilter(options)
	if err != nil {
		return 0, err
	}
	var count int
	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books"+filter, args...).Scan(&count)
	return count, err
}

func bookFilter(options BookListOptions) (string, []any, error) {
	filter := " WHERE deleted_at = ''"
	args := make([]any, 0, 10)
	if strings.TrimSpace(options.Root) != "" {
		root, err := absolutePath(options.Root)
		if err != nil {
			return "", nil, err
		}
		filter += " AND root_path = ?"
		args = append(args, root)
	}
	if value := strings.TrimSpace(options.Query); value != "" {
		filter += " AND (lower(title) LIKE ? OR lower(subtitle) LIKE ? OR lower(author) LIKE ? OR lower(series) LIKE ? OR lower(isbn) LIKE ? OR lower(asin) LIKE ?)"
		value = "%" + strings.ToLower(value) + "%"
		args = append(args, value, value, value, value, value, value)
	}
	if value := strings.TrimSpace(options.Author); value != "" {
		filter += " AND author = ?"
		args = append(args, value)
	}
	if value := strings.TrimSpace(options.Series); value != "" {
		filter += " AND series = ?"
		args = append(args, value)
	}
	return filter, args, nil
}

func bookSortColumn(sortBy string) string {
	switch strings.TrimSpace(sortBy) {
	case "media.metadata.authorName", "media.metadata.authorNameLF":
		return "author COLLATE NOCASE"
	case "media.metadata.publishedYear":
		return "COALESCE(NULLIF(published_year, 0), year)"
	case "addedAt", "birthtimeMs":
		return "created_at"
	case "mtimeMs":
		return "updated_at"
	case "media.duration":
		return "duration_ms"
	case "media.numTracks":
		return "track_count"
	case "sequence":
		return "series_index"
	case "media.metadata.title":
		return "sort_key"
	default:
		return "sort_key"
	}
}

func (s *Store) GetBook(ctx context.Context, id string) (Book, bool, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+bookColumns+" FROM books WHERE id = ? AND deleted_at = ''", strings.TrimSpace(id))
	book, err := scanBook(row)
	if err == sql.ErrNoRows {
		return Book{}, false, nil
	}
	return book, err == nil, err
}

func (s *Store) ListTracks(ctx context.Context, bookID string, options TrackListOptions) (TrackPage, error) {
	limit := pageLimit(options.Limit)
	query := "SELECT " + trackColumns + " FROM tracks WHERE book_id = ? AND deleted_at = ''"
	args := []any{strings.TrimSpace(bookID)}
	if options.After != "" {
		var cursor trackCursor
		if err := decodeCursor(options.After, &cursor); err != nil {
			return TrackPage{}, err
		}
		query += " AND (disc_number, track_number, filename COLLATE NOCASE, id) > (?, ?, ? COLLATE NOCASE, ?)"
		args = append(args, cursor.Disc, cursor.Track, cursor.Filename, cursor.ID)
	}
	query += " ORDER BY disc_number, track_number, filename COLLATE NOCASE, id LIMIT ?"
	args = append(args, limit+1)
	if options.After == "" && options.Offset > 0 {
		query += " OFFSET ?"
		args = append(args, options.Offset)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return TrackPage{}, err
	}
	defer func() { _ = rows.Close() }()
	page := TrackPage{Items: make([]Track, 0, limit)}
	for rows.Next() {
		track, err := scanTrack(rows)
		if err != nil {
			return TrackPage{}, err
		}
		page.Items = append(page.Items, track)
	}
	if err := rows.Err(); err != nil {
		return TrackPage{}, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[len(page.Items)-1]
		page.Next, err = encodeCursor(trackCursor{Disc: last.DiscNumber, Track: last.TrackNumber, Filename: last.Filename, ID: last.ID})
		if err != nil {
			return TrackPage{}, err
		}
	}
	return page, nil
}

func (s *Store) GetTrack(ctx context.Context, id string) (Track, bool, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+trackColumns+" FROM tracks WHERE id = ? AND deleted_at = ''", strings.TrimSpace(id))
	track, err := scanTrack(row)
	if err == sql.ErrNoRows {
		return Track{}, false, nil
	}
	return track, err == nil, err
}

func (s *Store) LatestScanRun(ctx context.Context, root string) (ScanRun, bool, error) {
	root, err := absolutePath(root)
	if err != nil {
		return ScanRun{}, false, err
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, root_path, status, files_seen, books_seen, added_tracks, updated_tracks,
		       renamed_tracks, unchanged_tracks, missing_tracks, missing_books, error, started_at, finished_at
		FROM scan_runs WHERE root_path = ? ORDER BY started_at DESC, id DESC LIMIT 1
	`, root)
	run, err := scanRun(row)
	if err == sql.ErrNoRows {
		return ScanRun{}, false, nil
	}
	return run, err == nil, err
}

type rowScanner interface {
	Scan(...any) error
}

type queryRower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanBook(row rowScanner) (Book, error) {
	var book Book
	var genres, tags string
	err := row.Scan(&book.ID, &book.RootPath, &book.Path, &book.RelPath, &book.Title, &book.Subtitle,
		&book.Author, &book.Narrator, &book.Series, &book.SeriesIndex, &book.Publisher,
		&book.PublishedYear, &book.Language, &book.ISBN, &book.ASIN, &genres, &tags,
		&book.Explicit, &book.Abridged, &book.Description, &book.CoverPath, &book.Year,
		&book.TrackCount, &book.DurationMS, &book.DeletedAt,
		&book.CreatedAt, &book.UpdatedAt)
	if err != nil {
		return Book{}, err
	}
	book.Genres = decodeStringList(genres)
	book.Tags = decodeStringList(tags)
	return book, err
}

func decodeStringList(value string) []string {
	items := make([]string, 0)
	if strings.TrimSpace(value) == "" {
		return items
	}
	if err := json.Unmarshal([]byte(value), &items); err != nil {
		items = splitGenres(value)
	}
	if items == nil {
		items = make([]string, 0)
	}
	return items
}

func scanTrack(row rowScanner) (Track, error) {
	var track Track
	err := row.Scan(trackScanTargets(&track)...)
	return track, err
}

func scanPlayableTrack(row rowScanner) (Book, Track, error) {
	var book Book
	var track Track
	targets := []any{&book.ID, &book.RootPath, &book.Path}
	targets = append(targets, trackScanTargets(&track)...)
	err := row.Scan(targets...)
	return book, track, err
}

func trackScanTargets(track *Track) []any {
	return []any{&track.ID, &track.BookID, &track.RootPath, &track.Path, &track.RelPath,
		&track.Filename, &track.Title, &track.Album, &track.Artist, &track.AlbumArtist,
		&track.Narrator, &track.Genre, &track.Description, &track.Year, &track.DiscNumber,
		&track.TrackNumber, &track.DurationMS, &track.Codec, &track.BitRate, &track.Size,
		&track.ModTimeNS, &track.Fingerprint, &track.HasEmbeddedCover, &track.DeletedAt,
		&track.CreatedAt, &track.UpdatedAt, &track.MediaMIME, &track.SourceSize, &track.CloudAccountID, &track.CloudFileID, &track.CloudPickcode}
}

func scanRun(row rowScanner) (ScanRun, error) {
	var run ScanRun
	err := row.Scan(&run.ID, &run.RootPath, &run.Status, &run.FilesSeen, &run.BooksSeen,
		&run.AddedTracks, &run.UpdatedTracks, &run.RenamedTracks, &run.UnchangedTracks,
		&run.MissingTracks, &run.MissingBooks, &run.Error, &run.StartedAt, &run.FinishedAt)
	return run, err
}

func lookupTrackByPath(ctx context.Context, q queryRower, root, path string) (Track, bool, error) {
	track, err := scanTrack(q.QueryRowContext(ctx, "SELECT "+trackColumns+" FROM tracks WHERE root_path = ? AND path = ?", root, path))
	if err == sql.ErrNoRows {
		return Track{}, false, nil
	}
	return track, err == nil, err
}
func lookupBookByID(ctx context.Context, q queryRower, id string) (Book, bool, error) {
	book, err := scanBook(q.QueryRowContext(ctx, "SELECT "+bookColumns+" FROM books WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return Book{}, false, nil
	}
	return book, err == nil, err
}

func pageLimit(limit int) int {
	if limit <= 0 {
		return DefaultPageSize
	}
	if limit > MaxPageSize {
		return MaxPageSize
	}
	return limit
}

func newID(prefix string) (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(buffer), nil
}

func absolutePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(absolute), nil
}

func (s *Store) timestamp() string {
	return s.now().UTC().Format(time.RFC3339Nano)
}

func bookSortKey(title, id string) string {
	buffer := []byte(title)
	for index, value := range buffer {
		if value >= 'A' && value <= 'Z' {
			buffer[index] = value + ('a' - 'A')
		}
	}
	return string(buffer) + "\x00" + id
}

type bookCursor struct {
	Title string `json:"t"`
	ID    string `json:"i"`
}

type trackCursor struct {
	Disc     int    `json:"d"`
	Track    int    `json:"t"`
	Filename string `json:"f"`
	ID       string `json:"i"`
}

func encodeCursor(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func decodeCursor(value string, target any) error {
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return fmt.Errorf("invalid cursor: %w", err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("invalid cursor: %w", err)
	}
	return nil
}
