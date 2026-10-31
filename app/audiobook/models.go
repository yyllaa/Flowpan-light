package audiobook

const (
	DatabaseName    = "audiobook.db"
	DefaultPageSize = 50
	MaxPageSize     = 200
)

type Book struct {
	ID            string   `json:"id"`
	RootPath      string   `json:"root_path"`
	Path          string   `json:"path"`
	RelPath       string   `json:"rel_path"`
	Title         string   `json:"title"`
	Subtitle      string   `json:"subtitle,omitempty"`
	Author        string   `json:"author,omitempty"`
	Narrator      string   `json:"narrator,omitempty"`
	Series        string   `json:"series,omitempty"`
	SeriesIndex   float64  `json:"series_index,omitempty"`
	Publisher     string   `json:"publisher,omitempty"`
	PublishedYear int      `json:"published_year,omitempty"`
	Language      string   `json:"language,omitempty"`
	ISBN          string   `json:"isbn,omitempty"`
	ASIN          string   `json:"asin,omitempty"`
	Genres        []string `json:"genres"`
	Tags          []string `json:"tags"`
	Explicit      bool     `json:"explicit,omitempty"`
	Abridged      bool     `json:"abridged,omitempty"`
	Description   string   `json:"description,omitempty"`
	CoverPath     string   `json:"cover_path,omitempty"`
	Year          int      `json:"year,omitempty"`
	TrackCount    int      `json:"track_count"`
	DurationMS    int64    `json:"duration_ms"`
	DeletedAt     string   `json:"deleted_at,omitempty"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

type BookMetadataPatch struct {
	Title         *string   `json:"title,omitempty"`
	Subtitle      *string   `json:"subtitle,omitempty"`
	Author        *string   `json:"author,omitempty"`
	Narrator      *string   `json:"narrator,omitempty"`
	Series        *string   `json:"series,omitempty"`
	SeriesIndex   *float64  `json:"series_index,omitempty"`
	Publisher     *string   `json:"publisher,omitempty"`
	PublishedYear *int      `json:"published_year,omitempty"`
	Language      *string   `json:"language,omitempty"`
	ISBN          *string   `json:"isbn,omitempty"`
	ASIN          *string   `json:"asin,omitempty"`
	Genres        *[]string `json:"genres,omitempty"`
	Tags          *[]string `json:"tags,omitempty"`
	Explicit      *bool     `json:"explicit,omitempty"`
	Abridged      *bool     `json:"abridged,omitempty"`
	Description   *string   `json:"description,omitempty"`
	CoverPath     *string   `json:"cover_path,omitempty"`
	Year          *int      `json:"year,omitempty"`
}

type ChapterUpdate struct {
	TrackID     string `json:"track_id"`
	Title       string `json:"title"`
	TrackNumber *int   `json:"track_number,omitempty"`
}

type Track struct {
	CloudAccountID   int64  `json:"cloud_account_id,omitempty"`
	CloudFileID      int64  `json:"cloud_file_id,omitempty"`
	CloudPickcode    string `json:"-"`
	MediaMIME        string `json:"media_mime,omitempty"`
	SourceSize       int64  `json:"source_size,omitempty"`
	ID               string `json:"id"`
	BookID           string `json:"book_id"`
	RootPath         string `json:"root_path"`
	Path             string `json:"path"`
	RelPath          string `json:"rel_path"`
	Filename         string `json:"filename"`
	Title            string `json:"title"`
	Album            string `json:"album,omitempty"`
	Artist           string `json:"artist,omitempty"`
	AlbumArtist      string `json:"album_artist,omitempty"`
	Narrator         string `json:"narrator,omitempty"`
	Genre            string `json:"genre,omitempty"`
	Description      string `json:"description,omitempty"`
	Year             int    `json:"year,omitempty"`
	DiscNumber       int    `json:"disc_number,omitempty"`
	TrackNumber      int    `json:"track_number,omitempty"`
	DurationMS       int64  `json:"duration_ms"`
	Codec            string `json:"codec,omitempty"`
	BitRate          int64  `json:"bit_rate,omitempty"`
	Size             int64  `json:"size"`
	ModTimeNS        int64  `json:"mod_time_ns"`
	Fingerprint      string `json:"fingerprint"`
	HasEmbeddedCover bool   `json:"has_embedded_cover,omitempty"`
	DeletedAt        string `json:"deleted_at,omitempty"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
}

type ScanOptions struct {
	FFprobePath string
	SkipProbe   bool
	Progress    func(processed, total int, current string)
}

type ScanRun struct {
	ID              string `json:"id"`
	RootPath        string `json:"root_path"`
	Status          string `json:"status"`
	FilesSeen       int    `json:"files_seen"`
	BooksSeen       int    `json:"books_seen"`
	AddedTracks     int    `json:"added_tracks"`
	UpdatedTracks   int    `json:"updated_tracks"`
	RenamedTracks   int    `json:"renamed_tracks"`
	UnchangedTracks int    `json:"unchanged_tracks"`
	MissingTracks   int    `json:"missing_tracks"`
	MissingBooks    int    `json:"missing_books"`
	Error           string `json:"error,omitempty"`
	StartedAt       string `json:"started_at"`
	FinishedAt      string `json:"finished_at,omitempty"`
}

type BookListOptions struct {
	Root     string
	Query    string
	Author   string
	Series   string
	SortBy   string
	SortDesc bool
	After    string
	Limit    int
	Offset   int
}

type TrackListOptions struct {
	After  string
	Limit  int
	Offset int
}

type BookPage struct {
	Items []Book `json:"items"`
	Next  string `json:"next,omitempty"`
}

type Author struct {
	Name      string `json:"name"`
	BookCount int    `json:"book_count"`
}

type Series struct {
	Name        string `json:"name"`
	BookCount   int    `json:"book_count"`
	CoverBookID string `json:"cover_book_id,omitempty"`
}

type LibraryStats struct {
	BookCount     int    `json:"book_count"`
	TrackCount    int    `json:"track_count"`
	DurationMS    int64  `json:"duration_ms"`
	AuthorCount   int    `json:"author_count"`
	SeriesCount   int    `json:"series_count"`
	GenreCount    int    `json:"genre_count"`
	LatestScanAt  string `json:"latest_scan_at,omitempty"`
	LatestScanRun string `json:"latest_scan_run,omitempty"`
}

type TrackPage struct {
	Items []Track `json:"items"`
	Next  string  `json:"next,omitempty"`
}
