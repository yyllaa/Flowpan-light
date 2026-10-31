package server

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/audiobook"
)

const (
	audiobookLibraryID                   = "flowpan-audiobooks"
	audiobookPersonalizedDefaultPageSize = 10
	audiobookSearchDefaultPageSize       = 12
	audiobookFilterDataCacheTTL          = 30 * time.Minute
	audiobookFilterDataCacheVersion      = 1
	audiobookFilterDataCacheMaxEntities  = 20_000
)

type audiobookProgressLookup func(context.Context, string) (any, error)
type audiobookProgressBatchLookup func(context.Context, *audiobook.Store) (map[string]any, bool, error)

type audiobookProgressViews struct {
	Flowpan any
	ABS     any
}

type absFilterDataVersion struct {
	LatestScanRun        string
	LatestScanStatus     string
	LatestScanFinishedAt string
	LatestBookID         string
	LatestBookUpdatedAt  string
}

type absFilterDataCache struct {
	Version     int
	DataVersion absFilterDataVersion
	AuthorCount int
	SeriesCount int
	LoadedAt    time.Time
	Data        map[string]any
}

type audiobookLibraryAPI struct {
	open          func() (*audiobook.Store, error)
	progress      audiobookProgressLookup
	progressBatch audiobookProgressBatchLookup
	authenticated func(*http.Request) bool
	rescan        audiobookRescanScheduler
	httpClient    *http.Client

	filterDataMu sync.Mutex
	filterData   *absFilterDataCache
}

func newAudiobookLibraryAPI(open func() (*audiobook.Store, error), progress audiobookProgressLookup) *audiobookLibraryAPI {
	return &audiobookLibraryAPI{
		open: open, progress: progress, httpClient: newAudiobookManagementHTTPClient(nil),
	}
}

// audiobookshelfLibraryHandler can be mounted below /audiobookshelf after auth.
func (s *server) audiobookshelfLibraryHandler() http.Handler {
	_, abs := s.audiobookLibraryHandlers(s.audiobookProgressLookup)
	return abs
}

func (s *server) audiobookLibraryHandlers(progress audiobookProgressLookup) (http.Handler, http.Handler) {
	api := newAudiobookLibraryAPI(s.audiobookService, progress)
	api.authenticated = func(r *http.Request) bool {
		_, ok := s.currentAuth(r)
		return ok
	}
	api.rescan = func(store *audiobook.Store, book audiobook.Book) bool {
		tracks, e := store.AllTracks(s.runtime.context(), book.ID)
		if e == nil && len(tracks) > 0 && tracks[0].CloudAccountID > 0 {
			if !s.beginStrmTask("audiobook_cloud_rescan") {
				return false
			}
			s.runtime.goRun(func(ctx context.Context) {
				defer s.endStrmTask("audiobook_cloud_rescan")
				f, err := s.flowpanService()
				if err == nil {
					_, err = f.SyncAudiobookCloud(ctx, store, false)
				}
				if err != nil {
					s.appendRuntimeLog("[audiobook] cloud catalog rescan failed: %v", err)
				}
			})
			return true
		}
		started := s.audiobookScan.Start(s.runtime.context(), book.RootPath, store)
		if started {
			s.appendRuntimeLog("[audiobook] book rescan scheduled as root scan book=%s root=%s", book.ID, book.RootPath)
		}
		return started
	}
	if progress != nil {
		api.progressBatch = s.loadAudiobookProgressBatch
	}
	return api.flowpanHandler(), s.audiobookshelfAuth.requireAccessToken(api.audiobookshelfHandler())
}

func (s *server) loadAudiobookProgressBatch(ctx context.Context, store *audiobook.Store) (map[string]any, bool, error) {
	progress, err := store.ListProgress(ctx, s.audiobookConfigUserID())
	if err != nil {
		return nil, false, err
	}
	items := make(map[string]any, len(progress))
	for _, item := range progress {
		items[item.BookID] = audiobookshelfProgressPayload(item)
	}
	return items, len(progress) < audiobook.MaxPageSize, nil
}

func (a *audiobookLibraryAPI) flowpanHandler() http.Handler {
	return http.HandlerFunc(a.handleFlowpan)
}

func (a *audiobookLibraryAPI) audiobookshelfHandler() http.Handler {
	return http.HandlerFunc(a.handleAudiobookshelf)
}

func (a *audiobookLibraryAPI) handleFlowpan(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	store, err := a.open()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	switch {
	case path == "/api/audiobooks/library":
		if !allowAudiobookMethods(w, r, http.MethodGet) {
			return
		}
		stats, err := store.LibraryStats(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeAPIOK(w, map[string]any{"id": audiobookLibraryID, "name": "Flowpan Audiobooks", "stats": stats})
	case path == "/api/audiobooks/books":
		if !allowAudiobookMethods(w, r, http.MethodGet) {
			return
		}
		options := flowpanBookOptions(r)
		page, err := store.ListBooks(r.Context(), options)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		items := make([]any, 0, len(page.Items))
		for _, book := range page.Items {
			items = append(items, flowpanAudiobookBookDTO(book))
		}
		payload := map[string]any{"items": items, "next": page.Next}
		if options.Series != "" {
			total, err := store.CountBooks(r.Context(), options)
			if err != nil {
				writeAPIBadRequestErr(w, err)
				return
			}
			payload["total"] = total
			payload["page"] = max(audiobookPageNumber(r), 1)
			payload["page_size"] = options.Limit
		}
		writeAPIOK(w, payload)
	case strings.HasPrefix(path, "/api/audiobooks/books/"):
		a.handleFlowpanBookRoute(w, r, store, strings.TrimPrefix(path, "/api/audiobooks/books/"))
	case path == "/api/audiobooks/authors":
		if !allowAudiobookMethods(w, r, http.MethodGet) {
			return
		}
		page, err := store.ListAuthors(r.Context(), audiobook.AuthorListOptions{Query: firstQuery(r, "q", "query"), After: r.URL.Query().Get("after"), Limit: requestLimit(r)})
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, page)
	case path == "/api/audiobooks/series":
		if !allowAudiobookMethods(w, r, http.MethodGet) {
			return
		}
		page, err := store.ListSeries(r.Context(), audiobook.SeriesListOptions{Query: firstQuery(r, "q", "query"), After: r.URL.Query().Get("after"), Limit: requestLimit(r)})
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, page)
	case path == "/api/audiobooks/scan/status":
		if !allowAudiobookMethods(w, r, http.MethodGet) {
			return
		}
		run, found, err := store.LatestCatalogScanRun(r.Context(), r.URL.Query().Get("root"))
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, map[string]any{"running": false, "scan": run, "found": found})
	case path == "/api/audiobooks/scan/logs":
		if r.Method == http.MethodDelete || r.Method == http.MethodPost {
			deleted, err := store.ClearScanRuns(r.Context(), r.URL.Query().Get("root"))
			if err != nil {
				writeAPIBadRequestErr(w, err)
				return
			}
			writeAPIOK(w, map[string]int{"deleted": deleted}, "有声书扫描日志已清理")
			return
		}
		if !allowAudiobookMethods(w, r, http.MethodGet) {
			return
		}
		limit := requestLimit(r)
		page, err := store.ListScanRunsPage(r.Context(), r.URL.Query().Get("root"), limit, audiobookScanLogOffset(r, limit))
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, page)
	default:
		writeError(w, http.StatusNotFound, nil)
	}
}

func (a *audiobookLibraryAPI) handleFlowpanBook(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	if !allowAudiobookMethods(w, r, http.MethodGet) {
		return
	}
	book, found, err := store.GetBook(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, nil)
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	tracks, err := store.ListTracks(r.Context(), id, audiobook.TrackListOptions{
		After: r.URL.Query().Get("after"), Limit: audiobook.MaxPageSize, Offset: offset,
	})
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	bookPayload := flowpanAudiobookBookDTO(book)
	trackPayloads := make([]any, 0, len(tracks.Items))
	for _, track := range tracks.Items {
		trackPayloads = append(trackPayloads, flowpanAudiobookTrackDTO(book.ID, track))
	}
	payload := map[string]any{"book": bookPayload, "tracks": trackPayloads, "next": tracks.Next, "offset": offset}
	if progress, ok := a.lookupProgress(r.Context(), id, false); ok {
		payload["progress"] = progress
		bookPayload["progress"] = progress
	}
	writeAPIOK(w, payload)
}

func (a *audiobookLibraryAPI) handleAudiobookshelf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, audiobookshelfError{Error: "Method not allowed"})
		return
	}
	store, err := a.open()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch {
	case path == "/api/libraries":
		writeJSON(w, http.StatusOK, map[string]any{"libraries": []any{absLibraryDTO()}})
	case path == "/api/libraries/"+audiobookLibraryID:
		a.writeABSLibrary(w, r, store, false)
	case path == "/api/libraries/"+audiobookLibraryID+"/filterdata":
		filterdata, err := a.absLibraryFilterData(r.Context(), store)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		writeJSON(w, http.StatusOK, filterdata)
	case path == "/api/libraries/"+audiobookLibraryID+"/stats":
		a.writeABSLibraryStats(w, r, store)
	case path == "/api/libraries/"+audiobookLibraryID+"/collections",
		path == "/api/libraries/"+audiobookLibraryID+"/playlists":
		writeJSON(w, http.StatusOK, absEmptyLibraryResults(r))
	case path == "/api/libraries/"+audiobookLibraryID+"/items":
		a.writeABSItems(w, r, store)
	case path == "/api/libraries/"+audiobookLibraryID+"/personalized":
		a.writeABSLibrary(w, r, store, true)
	case path == "/api/libraries/"+audiobookLibraryID+"/search":
		a.writeABSLibrarySearch(w, r, store)
	case strings.HasPrefix(path, "/api/libraries/"+audiobookLibraryID+"/series/"):
		a.writeABSSeriesDetail(w, r, store, strings.TrimPrefix(path, "/api/libraries/"+audiobookLibraryID+"/series/"))
	case strings.HasPrefix(path, "/api/items/"):
		a.writeABSItem(w, r, store, strings.TrimPrefix(path, "/api/items/"))
	case path == "/api/search":
		a.writeABSSearch(w, r, store)
	case path == "/api/authors", path == "/api/libraries/"+audiobookLibraryID+"/authors":
		a.writeABSAuthors(w, r, store)
	case strings.HasPrefix(path, "/api/authors/"):
		a.writeABSAuthor(w, r, store, strings.TrimPrefix(path, "/api/authors/"))
	case path == "/api/series":
		a.writeABSSeries(w, r, store, "series")
	case strings.HasPrefix(path, "/api/series/"):
		a.writeABSSeriesDetail(w, r, store, strings.TrimPrefix(path, "/api/series/"))
	case path == "/api/libraries/"+audiobookLibraryID+"/series":
		a.writeABSSeries(w, r, store, "results")
	case path == "/api/collections":
		writeJSON(w, http.StatusOK, map[string]any{"collections": []any{}})
	case path == "/api/playlists":
		writeJSON(w, http.StatusOK, map[string]any{"playlists": []any{}})
	case path == "/api/tags", path == "/api/genres":
		filterdata, err := a.absLibraryFilterData(r.Context(), store)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		key := strings.TrimPrefix(path, "/api/")
		values, ok := filterdata[key]
		if !ok {
			values = []any{}
		}
		writeJSON(w, http.StatusOK, map[string]any{key: values})
	default:
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
	}
}

func (a *audiobookLibraryAPI) writeABSLibraryStats(w http.ResponseWriter, r *http.Request, store *audiobook.Store) {
	stats, err := store.LibraryStats(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totalItems": stats.BookCount, "totalAuthors": stats.AuthorCount,
		"totalGenres": stats.GenreCount, "totalDuration": millisecondsToSeconds(stats.DurationMS),
		"longestItems": []any{}, "numAudioTrack": stats.TrackCount, "totalSize": int64(0),
		"largestItems": []any{}, "authorsWithCount": []any{}, "genresWithCount": []any{},
	})
}

func absEmptyLibraryResults(r *http.Request) map[string]any {
	return map[string]any{
		"results": []any{}, "total": 0,
		"limit": audiobookSearchPageSize(r), "page": audiobookPageNumber(r),
	}
}

func (a *audiobookLibraryAPI) writeABSLibrary(w http.ResponseWriter, r *http.Request, store *audiobook.Store, personalized bool) {
	if personalized {
		stats, err := store.LibraryStats(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		page, err := store.ListBooks(r.Context(), audiobook.BookListOptions{Limit: audiobookPersonalizedPageSize(r)})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		items := make([]any, 0, len(page.Items))
		inProgress := make([]any, 0, len(page.Items))
		var progressByBook map[string]any
		progressComplete := false
		if a.progressBatch != nil {
			if progress, complete, err := a.progressBatch(r.Context(), store); err == nil {
				progressByBook, progressComplete = progress, complete
			}
		}
		for _, book := range page.Items {
			progress, found := progressByBook[book.ID]
			item := a.absBookDTOWithProgress(r.Context(), book, nil, progress, progressComplete || found)
			items = append(items, item)
			if progress, ok := item["userMediaProgress"].(map[string]any); ok && progress["isFinished"] != true {
				inProgress = append(inProgress, item)
			}
		}
		shelves := make([]any, 0, 2)
		if len(inProgress) > 0 {
			shelves = append(shelves, map[string]any{"id": "continue-listening", "label": "Continue Listening", "labelStringKey": "LabelContinueListening", "type": "book", "entities": inProgress, "total": len(inProgress)})
		}
		if len(items) > 0 {
			shelves = append(shelves, map[string]any{"id": "recently-added", "label": "Recently Added", "labelStringKey": "LabelRecentlyAdded", "type": "book", "entities": items, "total": stats.BookCount})
		}
		writeJSON(w, http.StatusOK, shelves)
		return
	}
	if queryIncludes(r, "filterdata") {
		filterdata, err := a.absLibraryFilterData(r.Context(), store)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"library": absLibraryDTO(), "filterdata": filterdata,
			"issues": filterdata["numIssues"], "numUserPlaylists": 0,
		})
		return
	}
	writeJSON(w, http.StatusOK, absLibraryDTO())
}

func (a *audiobookLibraryAPI) writeABSItems(w http.ResponseWriter, r *http.Request, store *audiobook.Store) {
	limit := requestLimit(r)
	pageNumber, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if pageNumber < 0 {
		pageNumber = 0
	}
	options := flowpanBookOptions(r)
	options.Limit = limit
	options.Offset = pageNumber * limit
	options.SortBy = r.URL.Query().Get("sort")
	options.SortDesc = r.URL.Query().Get("desc") == "1"
	applyABSBookFilter(r, &options)
	page, err := store.ListBooks(r.Context(), options)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid query"})
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, book := range page.Items {
		items = append(items, a.absBookDTO(r.Context(), book, nil))
	}
	total, err := store.CountBooks(r.Context(), options)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": items, "total": total, "limit": limit, "page": pageNumber,
		"offset": options.Offset, "sortBy": options.SortBy, "sortDesc": options.SortDesc,
		"filterBy": r.URL.Query().Get("filter"), "mediaType": "book", "minified": r.URL.Query().Get("minified") == "1",
		"collapseseries": r.URL.Query().Get("collapseseries") == "1", "include": r.URL.Query().Get("include"), "next": page.Next,
	})
}

func (a *audiobookLibraryAPI) writeABSItem(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	book, found, err := store.GetBook(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
		return
	}
	var tracks []audiobook.Track
	if r.URL.Query().Get("expanded") == "1" || strings.EqualFold(r.URL.Query().Get("expanded"), "true") {
		tracks, err = store.AllTracks(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
	}
	writeJSON(w, http.StatusOK, a.absBookDTO(r.Context(), book, tracks))
}

func (a *audiobookLibraryAPI) writeABSSearch(w http.ResponseWriter, r *http.Request, store *audiobook.Store) {
	page, err := store.SearchBooks(r.Context(), audiobook.BookListOptions{Query: firstQuery(r, "q", "query"), Limit: requestLimit(r)})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid query"})
		return
	}
	books := make([]any, 0, len(page.Items))
	for _, book := range page.Items {
		books = append(books, a.absBookDTO(r.Context(), book, nil))
	}
	writeJSON(w, http.StatusOK, map[string]any{"book": books, "podcast": []any{}, "authors": []any{}, "series": []any{}})
}

func (a *audiobookLibraryAPI) writeABSAuthors(w http.ResponseWriter, r *http.Request, store *audiobook.Store) {
	page, err := store.ListAuthors(r.Context(), audiobook.AuthorListOptions{Query: firstQuery(r, "q", "query"), After: r.URL.Query().Get("after"), Limit: requestLimit(r)})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid query"})
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, author := range page.Items {
		items = append(items, map[string]any{"id": absEntityID("author", author.Name), "name": author.Name, "numBooks": author.BookCount, "genres": []any{}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"authors": items, "next": page.Next})
}

func (a *audiobookLibraryAPI) writeABSLibrarySearch(w http.ResponseWriter, r *http.Request, store *audiobook.Store) {
	query := strings.TrimSpace(firstQuery(r, "q", "query"))
	if query == "" {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid query"})
		return
	}
	limit := audiobookSearchPageSize(r)
	pageNumber := audiobookPageNumber(r)
	page, err := store.SearchBooks(r.Context(), audiobook.BookListOptions{
		Query:  query,
		Limit:  limit,
		Offset: pageNumber * limit,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid query"})
		return
	}

	books := make([]any, 0, len(page.Items))
	for _, book := range page.Items {
		matchKey, matchText := absBookSearchMatch(book, query)
		books = append(books, map[string]any{
			"libraryItem": a.absBookDTO(r.Context(), book, nil),
			"matchKey":    matchKey,
			"matchText":   matchText,
		})
	}
	authors, err := absSearchAuthors(r.Context(), store, query, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	series, err := absSearchSeries(r.Context(), store, query, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"book":    books,
		"podcast": []any{},
		"tags":    []any{},
		"authors": authors,
		"series":  series,
	})
}

func (a *audiobookLibraryAPI) writeABSAuthor(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	author, found, err := lookupABSAuthor(r.Context(), store, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
		return
	}

	payload := absAuthorDTO(author, false)
	if queryIncludes(r, "items") {
		books, err := listABSBooks(r.Context(), store, audiobook.BookListOptions{Author: author.Name})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		items := make([]any, 0, len(books))
		for _, book := range books {
			items = append(items, a.absBookDTO(r.Context(), book, nil))
		}
		payload["libraryItems"] = items
		if queryIncludes(r, "series") {
			payload["series"] = a.absAuthorSeriesDTO(r.Context(), books)
		}
	}
	writeJSON(w, http.StatusOK, payload)
}

func (a *audiobookLibraryAPI) writeABSSeriesDetail(w http.ResponseWriter, r *http.Request, store *audiobook.Store, id string) {
	series, found, err := lookupABSSeries(r.Context(), store, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
		return
	}
	writeJSON(w, http.StatusOK, absSeriesDTO(series))
}

func (a *audiobookLibraryAPI) writeABSSeries(w http.ResponseWriter, r *http.Request, store *audiobook.Store, resultKey string) {
	query, limit, pageNumber := firstQuery(r, "q", "query"), requestLimit(r), audiobookPageNumber(r)
	after := r.URL.Query().Get("after")
	var page audiobook.SeriesPage
	var err error
	for current := 0; current <= pageNumber; current++ {
		page, err = store.ListSeries(r.Context(), audiobook.SeriesListOptions{Query: query, After: after, Limit: limit})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid query"})
			return
		}
		if current < pageNumber {
			if page.Next == "" {
				page.Items = nil
				break
			}
			after = page.Next
		}
	}
	items := make([]any, 0, len(page.Items))
	for _, series := range page.Items {
		books, err := listABSSeriesBooks(r.Context(), store, series.Name)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
			return
		}
		payload := absSeriesDTO(series)
		bookItems := make([]any, 0, len(books))
		for _, book := range books {
			bookItems = append(bookItems, a.absBookDTO(r.Context(), book, nil))
		}
		payload["books"] = bookItems
		items = append(items, payload)
	}
	total := len(items)
	if strings.TrimSpace(query) == "" {
		if stats, statsErr := store.LibraryStats(r.Context()); statsErr == nil {
			total = stats.SeriesCount
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		resultKey: items, "total": total, "limit": limit, "page": pageNumber,
		"sortDesc": r.URL.Query().Get("desc") == "1", "minified": r.URL.Query().Get("minified") == "1",
		"include": r.URL.Query().Get("include"), "next": page.Next,
	})
}

func listABSSeriesBooks(ctx context.Context, store *audiobook.Store, series string) ([]audiobook.Book, error) {
	books := make([]audiobook.Book, 0)
	for offset := 0; ; offset += audiobook.MaxPageSize {
		page, err := store.ListBooks(ctx, audiobook.BookListOptions{
			Series: series, SortBy: "sequence", Limit: audiobook.MaxPageSize, Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		books = append(books, page.Items...)
		if len(page.Items) < audiobook.MaxPageSize {
			return books, nil
		}
	}
}

func lookupABSAuthor(ctx context.Context, store *audiobook.Store, id string) (audiobook.Author, bool, error) {
	name := absEntityLookupName("author", id)
	if name == "" {
		return audiobook.Author{}, false, nil
	}
	var after string
	for {
		page, err := store.ListAuthors(ctx, audiobook.AuthorListOptions{Query: name, After: after, Limit: audiobook.MaxPageSize})
		if err != nil {
			return audiobook.Author{}, false, err
		}
		for _, author := range page.Items {
			if absEntityMatches("author", id, name, author.Name) {
				return author, true, nil
			}
		}
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	return audiobook.Author{}, false, nil
}

func lookupABSSeries(ctx context.Context, store *audiobook.Store, id string) (audiobook.Series, bool, error) {
	name := absEntityLookupName("series", id)
	if name == "" {
		return audiobook.Series{}, false, nil
	}
	var after string
	for {
		page, err := store.ListSeries(ctx, audiobook.SeriesListOptions{Query: name, After: after, Limit: audiobook.MaxPageSize})
		if err != nil {
			return audiobook.Series{}, false, err
		}
		for _, series := range page.Items {
			if absEntityMatches("series", id, name, series.Name) {
				return series, true, nil
			}
		}
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	return audiobook.Series{}, false, nil
}

func listABSBooks(ctx context.Context, store *audiobook.Store, options audiobook.BookListOptions) ([]audiobook.Book, error) {
	options.Limit = audiobook.MaxPageSize
	options.Offset = 0
	options.After = ""
	options.SortBy = ""
	options.SortDesc = false
	books := make([]audiobook.Book, 0)
	for {
		page, err := store.ListBooks(ctx, options)
		if err != nil {
			return nil, err
		}
		books = append(books, page.Items...)
		if page.Next == "" {
			return books, nil
		}
		options.After = page.Next
	}
}

func absEntityLookupName(kind, id string) string {
	id = strings.TrimSpace(id)
	if decoded, err := url.PathUnescape(id); err == nil {
		id = decoded
	}
	lowerID := strings.ToLower(id)
	for _, prefix := range []string{kind + ":", kind + "_"} {
		if strings.HasPrefix(lowerID, prefix) {
			return strings.TrimSpace(id[len(prefix):])
		}
	}
	return strings.TrimSpace(id)
}

func absEntityMatches(kind, id, lookupName, candidate string) bool {
	if strings.EqualFold(strings.TrimSpace(id), absEntityID(kind, candidate)) {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(lookupName), strings.TrimSpace(candidate)) {
		return true
	}
	return strings.EqualFold(strings.ReplaceAll(strings.TrimSpace(lookupName), "-", " "), strings.TrimSpace(candidate))
}

func absSearchAuthors(ctx context.Context, store *audiobook.Store, query string, limit int) ([]any, error) {
	page, err := store.ListAuthors(ctx, audiobook.AuthorListOptions{Query: query, Limit: limit})
	if err != nil {
		return nil, err
	}
	items := make([]any, 0, len(page.Items))
	for _, author := range page.Items {
		items = append(items, absAuthorDTO(author, true))
	}
	return items, nil
}

func absSearchSeries(ctx context.Context, store *audiobook.Store, query string, limit int) ([]any, error) {
	page, err := store.ListSeries(ctx, audiobook.SeriesListOptions{Query: query, Limit: limit})
	if err != nil {
		return nil, err
	}
	items := make([]any, 0, len(page.Items))
	for _, series := range page.Items {
		items = append(items, absSeriesSearchDTO(series))
	}
	return items, nil
}

func absBookSearchMatch(book audiobook.Book, query string) (any, any) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, nil
	}
	for _, candidate := range []struct {
		key   string
		value string
	}{
		{key: "title", value: book.Title},
		{key: "subtitle", value: book.Subtitle},
		{key: "authors", value: book.Author},
		{key: "series", value: book.Series},
		{key: "isbn", value: book.ISBN},
		{key: "asin", value: book.ASIN},
	} {
		if strings.Contains(strings.ToLower(candidate.value), query) {
			return candidate.key, candidate.value
		}
	}
	return nil, nil
}

func absAuthorDTO(author audiobook.Author, expanded bool) map[string]any {
	payload := map[string]any{
		"id":          absEntityID("author", author.Name),
		"asin":        nil,
		"name":        author.Name,
		"description": nil,
		"imagePath":   nil,
		"addedAt":     int64(0),
		"updatedAt":   int64(0),
	}
	if expanded {
		payload["numBooks"] = author.BookCount
	}
	return payload
}

func absSeriesDTO(series audiobook.Series) map[string]any {
	return map[string]any{
		"id":               absEntityID("series", series.Name),
		"name":             series.Name,
		"nameIgnorePrefix": series.Name,
		"description":      nil,
		"addedAt":          int64(0),
		"updatedAt":        int64(0),
		"libraryId":        audiobookLibraryID,
		"numBooks":         series.BookCount,
	}
}

func absSeriesSearchDTO(series audiobook.Series) map[string]any {
	return map[string]any{
		"id":                   absEntityID("series", series.Name),
		"name":                 series.Name,
		"nameIgnorePrefix":     series.Name,
		"nameIgnorePrefixSort": series.Name,
		"type":                 "series",
		"books":                []any{},
		"addedAt":              int64(0),
		"totalDuration":        float64(0),
	}
}

func (a *audiobookLibraryAPI) absAuthorSeriesDTO(ctx context.Context, books []audiobook.Book) []any {
	seriesItems := make([]any, 0)
	seriesByName := make(map[string]map[string]any)
	for _, book := range books {
		name := strings.TrimSpace(book.Series)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		series, ok := seriesByName[key]
		if !ok {
			series = map[string]any{
				"id": absEntityID("series", name), "name": name, "items": []any{},
			}
			seriesByName[key] = series
			seriesItems = append(seriesItems, series)
		}
		items := series["items"].([]any)
		series["items"] = append(items, a.absBookDTO(ctx, book, nil))
	}
	return seriesItems
}

func audiobookSearchPageSize(r *http.Request) int {
	value := strings.TrimSpace(r.URL.Query().Get("limit"))
	if value == "" {
		return audiobookSearchDefaultPageSize
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 {
		return audiobookSearchDefaultPageSize
	}
	if limit > audiobook.MaxPageSize {
		return audiobook.MaxPageSize
	}
	return limit
}

func audiobookPageNumber(r *http.Request) int {
	page, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	if err != nil || page < 0 {
		return 0
	}
	return page
}

func (a *audiobookLibraryAPI) absBookDTO(ctx context.Context, book audiobook.Book, tracks []audiobook.Track) map[string]any {
	return a.absBookDTOWithProgress(ctx, book, tracks, nil, false)
}

func (a *audiobookLibraryAPI) absBookDTOWithProgress(ctx context.Context, book audiobook.Book, tracks []audiobook.Track, progressValue any, progressKnown bool) map[string]any {
	authors := []any{}
	if book.Author != "" {
		authors = append(authors, map[string]any{"id": absEntityID("author", book.Author), "name": book.Author})
	}
	narrators := []any{}
	if book.Narrator != "" {
		narrators = append(narrators, book.Narrator)
	}
	series := []any{}
	if book.Series != "" {
		series = append(series, map[string]any{"id": absEntityID("series", book.Series), "name": book.Series, "sequence": book.SeriesIndex})
	}
	trackDTOs := make([]any, 0, len(tracks))
	audioFiles := make([]any, 0, len(tracks))
	libraryFiles := make([]any, 0, len(tracks))
	var offsetMS, size int64
	for i, track := range tracks {
		index := i + 1
		duration := millisecondsToSeconds(track.DurationMS)
		metadata := audiobookshelfTrackMetadata(track)
		mimeType := audiobookTrackMIME(track)
		trackDTOs = append(trackDTOs, map[string]any{
			"id": track.ID, "title": track.Title, "index": index,
			"startOffset": millisecondsToSeconds(offsetMS), "duration": duration,
			"contentUrl": audiobookshelfBasePath + "/api/items/" + url.PathEscape(book.ID) + "/file/" + url.PathEscape(track.ID),
			"mimeType":   mimeType, "metadata": metadata,
		})
		audioFiles = append(audioFiles, map[string]any{
			"ino": track.ID, "index": index, "duration": duration,
			"mimeType": mimeType, "metadata": metadata, "chapters": []any{},
		})
		libraryFiles = append(libraryFiles, map[string]any{
			"ino": track.ID, "metadata": metadata, "fileType": "audio",
			"addedAt": timestampMilliseconds(track.CreatedAt), "updatedAt": timestampMilliseconds(track.UpdatedAt),
		})
		offsetMS += track.DurationMS
		size += audiobookTrackSize(track)
	}
	coverPath := any(nil)
	if strings.TrimSpace(book.CoverPath) != "" {
		coverPath = filepath.Base(book.CoverPath)
	}
	durationMS := book.DurationMS
	if durationMS <= 0 {
		durationMS = offsetMS
	}
	media := map[string]any{
		"metadata": map[string]any{
			"title": book.Title, "subtitle": book.Subtitle, "authors": authors, "narrators": narrators,
			"series": series, "seriesName": absBookSeriesName(book), "genres": stringSliceAny(book.Genres), "publishedYear": book.PublishedYear,
			"publisher": book.Publisher, "language": book.Language, "isbn": book.ISBN, "asin": book.ASIN,
			"description": book.Description, "authorName": book.Author, "authorNameLF": absAuthorNameLF(book.Author),
		},
		"numTracks": book.TrackCount, "numAudioFiles": book.TrackCount,
		"duration": millisecondsToSeconds(durationMS), "size": size, "coverPath": coverPath,
		"tags": []any{}, "chapters": []any{}, "ebookFile": nil,
	}
	createdAt := timestampMilliseconds(book.CreatedAt)
	updatedAt := timestampMilliseconds(book.UpdatedAt)
	payload := map[string]any{
		"id": book.ID, "ino": book.ID, "libraryId": audiobookLibraryID, "folderId": audiobookLibraryID,
		"path": book.Path, "relPath": book.RelPath, "isFile": false, "mediaType": "book",
		"media": media, "size": size,
		"mtimeMs": updatedAt, "ctimeMs": createdAt, "birthtimeMs": createdAt,
		"addedAt": createdAt, "updatedAt": updatedAt, "lastScan": updatedAt,
		"scanVersion": "flowpan-1", "isMissing": false, "isInvalid": false,
	}
	if tracks != nil {
		media["tracks"] = trackDTOs
		media["audioFiles"] = audioFiles
		payload["libraryFiles"] = libraryFiles
	}
	if progressKnown {
		if progressValue != nil {
			payload["userMediaProgress"] = progressValue
		}
	} else if progress, ok := a.lookupProgress(ctx, book.ID, true); ok {
		payload["userMediaProgress"] = progress
	}
	return payload
}

func absBookSeriesName(book audiobook.Book) string {
	name := strings.TrimSpace(book.Series)
	if name == "" || book.SeriesIndex <= 0 {
		return name
	}
	return name + " #" + strconv.FormatFloat(book.SeriesIndex, 'f', -1, 64)
}

func (a *audiobookLibraryAPI) lookupProgress(ctx context.Context, bookID string, abs bool) (any, bool) {
	if a.progress == nil {
		return nil, false
	}
	value, err := a.progress(ctx, bookID)
	if views, ok := value.(audiobookProgressViews); ok {
		if abs {
			value = views.ABS
		} else {
			value = views.Flowpan
		}
	}
	return value, err == nil && value != nil
}

func flowpanBookOptions(r *http.Request) audiobook.BookListOptions {
	options := audiobook.BookListOptions{
		Root: r.URL.Query().Get("root"), Query: firstQuery(r, "q", "query"), Author: r.URL.Query().Get("author"),
		Series: r.URL.Query().Get("series"), After: r.URL.Query().Get("after"), Limit: requestLimit(r),
	}
	if options.Series != "" {
		options.SortBy = "sequence"
		options.Offset = (max(audiobookPageNumber(r), 1) - 1) * options.Limit
	}
	return options
}

func requestLimit(r *http.Request) int {
	value, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || value < 1 {
		return audiobook.DefaultPageSize
	}
	if value > audiobook.MaxPageSize {
		return audiobook.MaxPageSize
	}
	return value
}

func audiobookScanLogOffset(r *http.Request, limit int) int {
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err == nil && offset > 0 {
			return offset
		}
		return 0
	}
	page, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	if err != nil || page <= 1 {
		return 0
	}
	return (page - 1) * limit
}

func audiobookPersonalizedPageSize(r *http.Request) int {
	value := strings.TrimSpace(r.URL.Query().Get("limit"))
	if value == "" {
		return audiobookPersonalizedDefaultPageSize
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit <= 0 {
		return audiobookPersonalizedDefaultPageSize
	}
	if limit > audiobook.MaxPageSize {
		return audiobook.MaxPageSize
	}
	return limit
}

func firstQuery(r *http.Request, keys ...string) string {
	for _, key := range keys {
		if value := r.URL.Query().Get(key); value != "" {
			return value
		}
	}
	return ""
}

func queryIncludes(r *http.Request, value string) bool {
	for _, include := range strings.Split(r.URL.Query().Get("include"), ",") {
		if strings.EqualFold(strings.TrimSpace(include), value) {
			return true
		}
	}
	return false
}

func applyABSBookFilter(r *http.Request, options *audiobook.BookListOptions) {
	group, encoded, ok := strings.Cut(r.URL.Query().Get("filter"), ".")
	if !ok || encoded == "" {
		return
	}
	var value []byte
	if unescaped, err := url.QueryUnescape(encoded); err == nil {
		encoded = unescaped
	}
	encoded = strings.ReplaceAll(strings.TrimSpace(encoded), " ", "+")
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := encoding.DecodeString(encoded)
		if err == nil {
			value = decoded
			break
		}
	}
	decoded := strings.TrimSpace(string(value))
	if decoded == "" {
		// A malformed supported filter must not silently expose the full library.
		switch group {
		case "series":
			options.Series = "\x00"
		case "authors":
			options.Author = "\x00"
		}
		return
	}
	switch group {
	case "series":
		options.Series = absEntityLookupName("series", decoded)
	case "authors":
		options.Author = absEntityLookupName("author", decoded)
	}
}

type absFilterEntity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *audiobookLibraryAPI) absLibraryFilterData(ctx context.Context, store *audiobook.Store) (map[string]any, error) {
	a.filterDataMu.Lock()
	defer a.filterDataMu.Unlock()
	now := time.Now()
	version, err := loadABSFilterDataVersion(ctx, store)
	if err != nil {
		if a.filterData.usable(now) {
			return a.filterData.Data, nil
		}
		return nil, err
	}
	if a.filterData.matches(now, version) {
		return a.filterData.Data, nil
	}
	a.filterData = nil
	stats, err := store.LibraryStats(ctx)
	if err != nil {
		return nil, err
	}
	filterData, err := loadABSLibraryFilterDataWithStats(ctx, store, stats)
	if err != nil {
		return nil, err
	}
	loadedAt := time.Now()
	filterData["loadedAt"] = loadedAt.UnixMilli()
	if absFilterDataCacheFits(stats.AuthorCount, stats.SeriesCount) {
		a.filterData = &absFilterDataCache{
			Version: audiobookFilterDataCacheVersion, DataVersion: version,
			AuthorCount: stats.AuthorCount, SeriesCount: stats.SeriesCount,
			LoadedAt: loadedAt, Data: filterData,
		}
	}
	return filterData, nil
}
func loadABSLibraryFilterDataWithStats(ctx context.Context, store *audiobook.Store, stats audiobook.LibraryStats) (map[string]any, error) {
	authorItems := make([]absFilterEntity, 0, stats.AuthorCount)
	var after string
	for {
		page, err := store.ListAuthors(ctx, audiobook.AuthorListOptions{After: after, Limit: audiobook.MaxPageSize})
		if err != nil {
			return nil, err
		}
		for _, author := range page.Items {
			authorItems = append(authorItems, absFilterEntity{ID: absEntityID("author", author.Name), Name: author.Name})
		}
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	seriesItems := make([]absFilterEntity, 0, stats.SeriesCount)
	after = ""
	for {
		page, err := store.ListSeries(ctx, audiobook.SeriesListOptions{After: after, Limit: audiobook.MaxPageSize})
		if err != nil {
			return nil, err
		}
		for _, series := range page.Items {
			seriesItems = append(seriesItems, absFilterEntity{ID: absEntityID("series", series.Name), Name: series.Name})
		}
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	return map[string]any{
		"authors": authorItems, "genres": []any{}, "tags": []any{}, "series": seriesItems,
		"narrators": []any{}, "languages": []any{}, "publishers": []any{}, "publishedDecades": []any{},
		"bookCount": stats.BookCount, "authorCount": len(authorItems), "seriesCount": len(seriesItems),
		"podcastCount": 0, "numIssues": 0,
	}, nil
}

func loadABSFilterDataVersion(ctx context.Context, store *audiobook.Store) (absFilterDataVersion, error) {
	version := absFilterDataVersion{}
	run, found, err := store.LatestCatalogScanRun(ctx, "")
	if err != nil {
		return absFilterDataVersion{}, err
	}
	if found {
		version.LatestScanRun = run.ID
		version.LatestScanStatus = run.Status
		version.LatestScanFinishedAt = run.FinishedAt
	}
	page, err := store.ListBooks(ctx, audiobook.BookListOptions{SortBy: "mtimeMs", SortDesc: true, Limit: 1})
	if err != nil {
		return absFilterDataVersion{}, err
	}
	if len(page.Items) > 0 {
		version.LatestBookID = page.Items[0].ID
		version.LatestBookUpdatedAt = page.Items[0].UpdatedAt
	}
	return version, nil
}

func (c *absFilterDataCache) usable(now time.Time) bool {
	if c == nil || c.Version != audiobookFilterDataCacheVersion || c.Data == nil || !absFilterDataCacheFits(c.AuthorCount, c.SeriesCount) {
		return false
	}
	age := now.Sub(c.LoadedAt)
	return age >= 0 && age < audiobookFilterDataCacheTTL
}

func (c *absFilterDataCache) matches(now time.Time, version absFilterDataVersion) bool {
	return c.usable(now) && c.DataVersion == version
}

func absFilterDataCacheFits(authorCount, seriesCount int) bool {
	return authorCount >= 0 && seriesCount >= 0 &&
		authorCount <= audiobookFilterDataCacheMaxEntities &&
		seriesCount <= audiobookFilterDataCacheMaxEntities-authorCount
}

func absLibraryDTO() map[string]any {
	return map[string]any{
		"id": audiobookLibraryID, "name": "Flowpan Audiobooks", "folders": []any{}, "displayOrder": 1,
		"icon": "audiobookshelf", "mediaType": "book", "provider": "audible", "settings": map[string]any{},
	}
}

func absEntityID(kind, name string) string {
	return kind + ":" + strings.ToLower(strings.TrimSpace(name))
}

func absAuthorNameLF(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || strings.Contains(name, ",") {
		return name
	}
	parts := strings.Fields(name)
	if len(parts) < 2 {
		return name
	}
	return parts[len(parts)-1] + ", " + strings.Join(parts[:len(parts)-1], " ")
}

func stringSliceAny(values []string) []any {
	items := make([]any, 0, len(values))
	for _, value := range values {
		items = append(items, value)
	}
	return items
}

func flowpanAudiobookBookDTO(book audiobook.Book) map[string]any {
	coverURL := ""
	if strings.TrimSpace(book.CoverPath) != "" {
		coverURL = "/api/audiobooks/books/" + url.PathEscape(book.ID) + "/cover"
	}
	genres := book.Genres
	if genres == nil {
		genres = []string{}
	}
	tags := book.Tags
	if tags == nil {
		tags = []string{}
	}
	return map[string]any{
		"id": book.ID, "title": book.Title, "subtitle": book.Subtitle,
		"author": book.Author, "narrator": book.Narrator, "series": book.Series,
		"series_index": book.SeriesIndex, "publisher": book.Publisher,
		"published_year": book.PublishedYear, "year": book.Year, "language": book.Language,
		"isbn": book.ISBN, "asin": book.ASIN, "genres": genres, "tags": tags,
		"explicit": book.Explicit, "abridged": book.Abridged,
		"description": book.Description, "track_count": book.TrackCount,
		"duration_ms": book.DurationMS, "duration_seconds": millisecondsToSeconds(book.DurationMS),
		"cover_url": coverURL, "created_at": book.CreatedAt, "updated_at": book.UpdatedAt,
	}
}

func flowpanAudiobookTrackDTO(bookID string, track audiobook.Track) map[string]any {
	return map[string]any{
		"id": track.ID, "book_id": bookID, "title": track.Title,
		"filename": track.Filename, "artist": track.Artist, "narrator": track.Narrator,
		"disc_number": track.DiscNumber, "track_number": track.TrackNumber,
		"duration_ms": track.DurationMS, "duration_seconds": millisecondsToSeconds(track.DurationMS),
		"codec": track.Codec, "bit_rate": track.BitRate, "size": audiobookTrackSize(track),
		"stream_url": "/api/audiobooks/books/" + url.PathEscape(bookID) + "/file/" + url.PathEscape(track.ID),
	}
}
