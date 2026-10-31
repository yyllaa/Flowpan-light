package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

func TestAudiobookLibraryFlowpanAndABSHandlers(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryFixture(t, store)
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, func(context.Context, string) (any, error) {
		return map[string]any{"currentTime": 12}, nil
	})

	flowpan := api.flowpanHandler()
	recorder := httptest.NewRecorder()
	flowpan.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/audiobooks/books?limit=999", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"id":"`+book.ID+`"`) || !strings.Contains(recorder.Body.String(), `"items":`) {
		t.Fatalf("Flowpan books response %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	flowpan.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/audiobooks/books/"+book.ID, nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"progress":{"currentTime":12}`) || !strings.Contains(recorder.Body.String(), `"tracks":`) {
		t.Fatalf("Flowpan detail response %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	flowpan.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/audiobooks/scan/logs", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"items":[`) || !strings.Contains(recorder.Body.String(), `"total":`) || !strings.Contains(recorder.Body.String(), `"page":1`) || !strings.Contains(recorder.Body.String(), `"page_size":`) {
		t.Fatalf("Flowpan scan logs response %d: %s", recorder.Code, recorder.Body.String())
	}
	for _, path := range []string{"/api/audiobooks/authors?query=missing", "/api/audiobooks/series?query=missing"} {
		recorder = httptest.NewRecorder()
		flowpan.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"items":[]`) {
			t.Fatalf("Flowpan catalog response %d: %s", recorder.Code, recorder.Body.String())
		}
	}

	abs := api.audiobookshelfHandler()
	recorder = httptest.NewRecorder()
	abs.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/libraries", nil))
	var libraries struct {
		Libraries []map[string]any `json:"libraries"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &libraries); err != nil || recorder.Code != http.StatusOK || len(libraries.Libraries) != 1 || libraries.Libraries[0]["id"] != audiobookLibraryID {
		t.Fatalf("ABS libraries response %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	abs.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID, nil))
	var library map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &library); err != nil || recorder.Code != http.StatusOK || library["id"] != audiobookLibraryID || library["library"] != nil || library["stats"] != nil {
		t.Fatalf("ABS library response %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	abs.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"?include=filterdata", nil))
	var libraryWithFilters map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &libraryWithFilters); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("ABS library filterdata response %d: %s", recorder.Code, recorder.Body.String())
	}
	for _, key := range []string{"library", "filterdata", "issues", "numUserPlaylists"} {
		if _, ok := libraryWithFilters[key]; !ok {
			t.Fatalf("ABS library filterdata missing %q: %s", key, recorder.Body.String())
		}
	}
	recorder = httptest.NewRecorder()
	abs.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/items/"+book.ID+"?expanded=1", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"userMediaProgress":{"currentTime":12}`) || !strings.Contains(recorder.Body.String(), `"tracks":[`) {
		t.Fatalf("ABS item response %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	abs.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/search?query=Book", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"podcast":[]`) || !strings.Contains(recorder.Body.String(), `"authors":[]`) {
		t.Fatalf("ABS search response %d: %s", recorder.Code, recorder.Body.String())
	}
	for _, test := range []struct {
		path, array string
	}{
		{"/api/libraries/" + audiobookLibraryID + "/authors?query=missing&limit=999", `"authors":[]`},
		{"/api/libraries/" + audiobookLibraryID + "/series?query=missing&limit=999", `"results":[]`},
	} {
		recorder = httptest.NewRecorder()
		abs.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), test.array) {
			t.Fatalf("ABS scoped catalog response %d: %s", recorder.Code, recorder.Body.String())
		}
	}
	recorder = httptest.NewRecorder()
	abs.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/items?query=missing&sort=media.metadata.title&desc=1", nil))
	var missingPage struct {
		Total    int    `json:"total"`
		SortBy   string `json:"sortBy"`
		SortDesc bool   `json:"sortDesc"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &missingPage); err != nil || recorder.Code != http.StatusOK || missingPage.Total != 0 || missingPage.SortBy != "media.metadata.title" || !missingPage.SortDesc {
		t.Fatalf("ABS filtered items response %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestFlowpanAudiobookFirstPageStaysBoundedAt8000Books(t *testing.T) {
	dir := t.TempDir()
	store, err := audiobook.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := core.OpenSQLiteDB(filepath.Join(dir, audiobook.DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		WITH RECURSIVE numbers(value) AS (
			SELECT 1
			UNION ALL
			SELECT value + 1 FROM numbers WHERE value < 8000
		)
		INSERT INTO books (id, root_path, path, rel_path, title, description,
			last_seen_run_id, created_at, updated_at)
		SELECT printf('book_%05d', value), '/library', printf('/library/book-%05d', value),
		       printf('book-%05d', value), printf('Book %05d', value), printf('Description %05d', value),
		       'seed', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		FROM numbers
	`)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = audiobook.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	handler := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil).flowpanHandler()
	requestPage := func(path string) struct {
		Items []map[string]any `json:"items"`
		Next  string           `json:"next"`
		Total *int             `json:"total"`
	} {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		var envelope struct {
			Code int `json:"code"`
			Data struct {
				Items []map[string]any `json:"items"`
				Next  string           `json:"next"`
				Total *int             `json:"total"`
			} `json:"data"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || response.Code != http.StatusOK || envelope.Code != http.StatusOK {
			t.Fatalf("books response status=%d body=%s err=%v", response.Code, response.Body.String(), err)
		}
		return envelope.Data
	}

	first := requestPage("/api/audiobooks/books?limit=24")
	if len(first.Items) != 24 || first.Next == "" || first.Total != nil {
		t.Fatalf("first page must stay bounded without full count: items=%d next=%q total=%v", len(first.Items), first.Next, first.Total)
	}
	second := requestPage("/api/audiobooks/books?limit=24&after=" + url.QueryEscape(first.Next))
	if len(second.Items) != 24 || second.Items[0]["id"] == first.Items[0]["id"] {
		t.Fatalf("second page repeated or incomplete: first=%v second=%v", first.Items[0]["id"], second.Items[0]["id"])
	}
	for _, item := range first.Items {
		if _, found := item["tracks"]; found {
			t.Fatal("book list unexpectedly expanded chapter data")
		}
	}
}

func TestAudiobookScanLogsPaginationContract(t *testing.T) {
	store, root := openAudiobookScanLogContractStore(t)
	handler := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil).flowpanHandler()
	type scanLogPage struct {
		Items    []audiobook.ScanRun `json:"items"`
		Total    int                 `json:"total"`
		Page     int                 `json:"page"`
		PageSize int                 `json:"page_size"`
	}
	requestPage := func(values url.Values) scanLogPage {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/audiobooks/scan/logs?"+values.Encode(), nil))
		var envelope struct {
			Code int         `json:"code"`
			Data scanLogPage `json:"data"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || response.Code != http.StatusOK || envelope.Code != http.StatusOK {
			t.Fatalf("scan logs response status=%d body=%s err=%v", response.Code, response.Body.String(), err)
		}
		return envelope.Data
	}

	first := requestPage(url.Values{"root": {root}, "page": {"1"}, "limit": {"2"}})
	second := requestPage(url.Values{"root": {root}, "page": {"2"}, "limit": {"2"}})
	if first.Total != 5 || first.Page != 1 || first.PageSize != 2 || len(first.Items) != 2 {
		t.Fatalf("first page contract mismatch: %+v", first)
	}
	if second.Total != 5 || second.Page != 2 || second.PageSize != 2 || len(second.Items) != 2 {
		t.Fatalf("second page contract mismatch: %+v", second)
	}
	for _, firstRun := range first.Items {
		for _, secondRun := range second.Items {
			if firstRun.ID == secondRun.ID {
				t.Fatalf("second page repeated run %q", firstRun.ID)
			}
			if secondRun.RootPath != root {
				t.Fatalf("root filter returned %+v", secondRun)
			}
		}
	}
	offset := requestPage(url.Values{"root": {root}, "offset": {"2"}, "limit": {"2"}})
	if offset.Page != 2 || len(offset.Items) != len(second.Items) || offset.Items[0].ID != second.Items[0].ID || offset.Items[1].ID != second.Items[1].ID {
		t.Fatalf("offset page=%+v want page=%+v", offset, second)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/api/audiobooks/scan/logs?root="+url.QueryEscape(root), nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"deleted":5`) {
		t.Fatalf("clear scan logs response status=%d body=%s", response.Code, response.Body.String())
	}
	cleared := requestPage(url.Values{"root": {root}, "page": {"1"}, "limit": {"2"}})
	if cleared.Total != 0 || len(cleared.Items) != 0 {
		t.Fatalf("scan logs were not cleared: %+v", cleared)
	}
}

func TestAudiobookLibraryOfficialCatalogRoutes(t *testing.T) {
	store := openAudiobookCatalogContractStore(t)
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	handler := api.audiobookshelfHandler()

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/search?q=Atlas&limit=1", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("library search status=%d body=%s", response.Code, response.Body.String())
	}
	var search struct {
		Book []struct {
			LibraryItem map[string]any `json:"libraryItem"`
			MatchKey    string         `json:"matchKey"`
			MatchText   string         `json:"matchText"`
		} `json:"book"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &search); err != nil {
		t.Fatal(err)
	}
	if len(search.Book) != 1 || search.Book[0].LibraryItem["id"] != "book_atlas" || search.Book[0].MatchKey != "title" || search.Book[0].MatchText != "The Atlas" {
		t.Fatalf("unexpected library search payload: %s", response.Body.String())
	}

	authorID := url.PathEscape(absEntityID("author", "Ada Lovelace"))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/authors/"+authorID+"?include=items,series", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("author status=%d body=%s", response.Code, response.Body.String())
	}
	var author struct {
		ID           string           `json:"id"`
		Name         string           `json:"name"`
		LibraryItems []map[string]any `json:"libraryItems"`
		Series       []struct {
			ID    string           `json:"id"`
			Items []map[string]any `json:"items"`
		} `json:"series"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &author); err != nil {
		t.Fatal(err)
	}
	if author.ID != absEntityID("author", "Ada Lovelace") || author.Name != "Ada Lovelace" || len(author.LibraryItems) != 2 || len(author.Series) != 1 || len(author.Series[0].Items) != 2 {
		t.Fatalf("unexpected author payload: %s", response.Body.String())
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/series?limit=10", nil))
	var seriesList struct {
		Results []struct {
			Name  string `json:"name"`
			Books []struct {
				ID    string `json:"id"`
				Media struct {
					Metadata struct {
						SeriesName string `json:"seriesName"`
					} `json:"metadata"`
				} `json:"media"`
			} `json:"books"`
		} `json:"results"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &seriesList); err != nil || response.Code != http.StatusOK {
		t.Fatalf("series list status=%d body=%s err=%v", response.Code, response.Body.String(), err)
	}
	if seriesList.Total != 1 || len(seriesList.Results) != 1 || seriesList.Results[0].Name != "North" || len(seriesList.Results[0].Books) != 2 ||
		seriesList.Results[0].Books[0].ID != "book_atlas" || seriesList.Results[0].Books[0].Media.Metadata.SeriesName != "North #1" ||
		seriesList.Results[0].Books[1].ID != "book_binary" || seriesList.Results[0].Books[1].Media.Metadata.SeriesName != "North #2" {
		t.Fatalf("unexpected series list payload: %s", response.Body.String())
	}

	seriesID := url.PathEscape(absEntityID("series", "North"))
	for _, path := range []string{
		"/api/libraries/" + audiobookLibraryID + "/series/" + seriesID,
		"/api/series/" + seriesID,
	} {
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		var series map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &series); err != nil || response.Code != http.StatusOK || series["id"] != absEntityID("series", "North") || series["name"] != "North" {
			t.Fatalf("series path=%s status=%d body=%s err=%v", path, response.Code, response.Body.String(), err)
		}
	}
}

func TestAudiobookLibraryABSExpandedDTOContract(t *testing.T) {
	api := newAudiobookLibraryAPI(nil, nil)
	book := audiobook.Book{ID: "book_test", Title: "Book", Author: "Jane Doe", Series: "Saga", SeriesIndex: 2.5, TrackCount: 2, DurationMS: 3003}
	tracks := []audiobook.Track{
		{ID: "track_a", Title: "First", TrackNumber: 9, RelPath: filepath.Join("Book", "01.m4b"), Filename: "01.m4b", DurationMS: 1001},
		{ID: "track_b", Title: "Second", RelPath: filepath.Join("Book", "02.m4b"), Filename: "02.m4b", DurationMS: 2002},
	}
	minified := api.absBookDTO(context.Background(), book, nil)
	minifiedMedia, ok := minified["media"].(map[string]any)
	if !ok {
		t.Fatalf("minified media missing: %#v", minified)
	}
	for _, key := range []string{"tracks", "audioFiles"} {
		if _, ok := minifiedMedia[key]; ok {
			t.Fatalf("minified media includes %q: %#v", key, minifiedMedia)
		}
	}
	if _, ok := minified["libraryFiles"]; ok {
		t.Fatalf("minified item includes libraryFiles: %#v", minified)
	}
	metadata := minifiedMedia["metadata"].(map[string]any)
	if metadata["authorName"] != "Jane Doe" || metadata["authorNameLF"] != "Doe, Jane" {
		t.Fatalf("minified author metadata mismatch: %#v", metadata)
	}
	if metadata["seriesName"] != "Saga #2.5" {
		t.Fatalf("minified series metadata mismatch: %#v", metadata)
	}
	raw, err := json.Marshal(api.absBookDTO(context.Background(), book, tracks))
	if err != nil {
		t.Fatal(err)
	}
	var item struct {
		Media struct {
			Duration   float64 `json:"duration"`
			AudioFiles []struct {
				Index    int            `json:"index"`
				Ino      string         `json:"ino"`
				Metadata map[string]any `json:"metadata"`
				Chapters []any          `json:"chapters"`
			} `json:"audioFiles"`
			Tracks []struct {
				Index       int            `json:"index"`
				StartOffset float64        `json:"startOffset"`
				Duration    float64        `json:"duration"`
				ContentURL  string         `json:"contentUrl"`
				Metadata    map[string]any `json:"metadata"`
			} `json:"tracks"`
			Tags     []any `json:"tags"`
			Chapters []any `json:"chapters"`
			Metadata struct {
				Authors, Narrators, Series, Genres []any
			} `json:"metadata"`
		} `json:"media"`
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	if item.Media.Duration != 3.003 || len(item.Media.Tracks) != 2 || len(item.Media.AudioFiles) != 2 {
		t.Fatalf("expanded media mismatch: %s", raw)
	}
	for i, track := range item.Media.Tracks {
		wantURL := audiobookshelfBasePath + "/api/items/" + book.ID + "/file/" + tracks[i].ID
		if track.Index != i+1 || track.Duration != []float64{1.001, 2.002}[i] || track.ContentURL != wantURL {
			t.Fatalf("track %d mismatch: %+v", i, track)
		}
		if item.Media.AudioFiles[i].Index != track.Index || item.Media.AudioFiles[i].Ino != tracks[i].ID || item.Media.AudioFiles[i].Metadata["path"] != track.Metadata["path"] || item.Media.AudioFiles[i].Chapters == nil {
			t.Fatalf("audio file %d does not match track: %s", i, raw)
		}
	}
	if item.Media.Tracks[0].StartOffset != 0 || item.Media.Tracks[1].StartOffset != 1.001 {
		t.Fatalf("track offsets mismatch: %s", raw)
	}
	if item.Media.Tags == nil || item.Media.Chapters == nil || item.Media.Metadata.Authors == nil || item.Media.Metadata.Narrators == nil || item.Media.Metadata.Series == nil || item.Media.Metadata.Genres == nil {
		t.Fatalf("array field encoded as null: %s", raw)
	}
	if got := requestLimit(httptest.NewRequest(http.MethodGet, "/?limit=999", nil)); got != audiobook.MaxPageSize {
		t.Fatalf("request limit=%d want %d", got, audiobook.MaxPageSize)
	}
}

func TestAudiobookLibraryABSBookFilterOptions(t *testing.T) {
	for _, test := range []struct {
		group, value, wantAuthor, wantSeries string
		rawPlus                              bool
	}{
		{group: "authors", value: "Jane Doe", wantAuthor: "Jane Doe"},
		{group: "series", value: "The Series", wantSeries: "The Series"},
		{group: "series", value: absEntityID("series", "盗墓笔记"), wantSeries: "盗墓笔记", rawPlus: true},
		{group: "genres", value: "Fantasy"},
	} {
		encoded := base64.StdEncoding.EncodeToString([]byte(test.value))
		if !test.rawPlus {
			encoded = url.QueryEscape(encoded)
		}
		request := httptest.NewRequest(http.MethodGet, "/?filter="+test.group+"."+encoded, nil)
		options := audiobook.BookListOptions{}
		applyABSBookFilter(request, &options)
		if options.Author != test.wantAuthor || options.Series != test.wantSeries {
			t.Fatalf("filter %s options=%+v", test.group, options)
		}
	}

	request := httptest.NewRequest(http.MethodGet, "/?filter=series.invalid-base64", nil)
	options := audiobook.BookListOptions{}
	applyABSBookFilter(request, &options)
	if options.Series == "" {
		t.Fatalf("invalid series filter fell back to the full library")
	}
}

func TestAudiobookLibraryIOSSeriesFilterDoesNotMixSeries(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	books := scanAudiobookLibraryBooksFixture(t, store, 2)
	seriesNames := []string{"盗墓笔记", "鬼吹灯-周建龙"}
	for index, book := range books {
		seriesIndex := float64(index + 1)
		if _, found, err := store.UpdateBookMetadata(context.Background(), book.ID, audiobook.BookMetadataPatch{
			Series: &seriesNames[index], SeriesIndex: &seriesIndex,
		}); err != nil || !found {
			t.Fatalf("update series book=%s found=%v err=%v", book.ID, found, err)
		}
	}

	encoded := url.QueryEscape(url.QueryEscape(base64.StdEncoding.EncodeToString([]byte(absEntityID("series", seriesNames[0])))))
	request := httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/items?limit=100&sort=media.metadata.series.sequence&filter=series."+encoded, nil)
	recorder := httptest.NewRecorder()
	newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil).audiobookshelfHandler().ServeHTTP(recorder, request)
	var response struct {
		Total   int `json:"total"`
		Results []struct {
			Media struct {
				Metadata struct {
					SeriesName string `json:"seriesName"`
				} `json:"metadata"`
			} `json:"media"`
		} `json:"results"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("series filter status=%d body=%s err=%v", recorder.Code, recorder.Body.String(), err)
	}
	if response.Total != 1 || len(response.Results) != 1 || response.Results[0].Media.Metadata.SeriesName != seriesNames[0]+" #1" {
		t.Fatalf("series filter mixed books: %s", recorder.Body.String())
	}
}

func TestAudiobookLibraryABSPersonalizedBatchesProgressAndDefaultsToTen(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	books := scanAudiobookLibraryBooksFixture(t, store, audiobookPersonalizedDefaultPageSize+1)
	batchCalls := 0
	lookupCalls := 0
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, func(context.Context, string) (any, error) {
		lookupCalls++
		return nil, nil
	})
	api.progressBatch = func(context.Context, *audiobook.Store) (map[string]any, bool, error) {
		batchCalls++
		return map[string]any{
			books[0].ID: map[string]any{"currentTime": 12, "isFinished": false},
		}, true, nil
	}

	recorder := httptest.NewRecorder()
	api.audiobookshelfHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/personalized", nil))
	var shelves []struct {
		ID       string           `json:"id"`
		Entities []map[string]any `json:"entities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &shelves); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("ABS personalized response %d: %s", recorder.Code, recorder.Body.String())
	}
	var inProgress, recentlyAdded []map[string]any
	for _, shelf := range shelves {
		switch shelf.ID {
		case "continue-listening":
			inProgress = shelf.Entities
		case "recently-added":
			recentlyAdded = shelf.Entities
		}
	}
	if batchCalls != 1 || lookupCalls != 0 {
		t.Fatalf("progress calls batch=%d individual=%d", batchCalls, lookupCalls)
	}
	if len(inProgress) != 1 || len(recentlyAdded) != audiobookPersonalizedDefaultPageSize {
		t.Fatalf("personalized entity counts inProgress=%d recentlyAdded=%d", len(inProgress), len(recentlyAdded))
	}
	if inProgress[0]["id"] != books[0].ID || inProgress[0]["userMediaProgress"] == nil {
		t.Fatalf("batched progress missing from personalized shelf: %#v", inProgress[0])
	}
}

func TestAudiobookLibraryABSPersonalizedFallsBackForIncompleteProgressBatch(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryFixture(t, store)
	lookupCalls := 0
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, func(context.Context, string) (any, error) {
		lookupCalls++
		return map[string]any{"currentTime": 12, "isFinished": false}, nil
	})
	api.progressBatch = func(context.Context, *audiobook.Store) (map[string]any, bool, error) {
		return map[string]any{}, false, nil
	}

	recorder := httptest.NewRecorder()
	api.audiobookshelfHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/personalized?limit=1", nil))
	if recorder.Code != http.StatusOK || lookupCalls != 1 || !strings.Contains(recorder.Body.String(), `"id":"`+book.ID+`"`) || !strings.Contains(recorder.Body.String(), `"userMediaProgress":{"currentTime":12`) {
		t.Fatalf("ABS incomplete progress batch code=%d lookups=%d body=%s", recorder.Code, lookupCalls, recorder.Body.String())
	}
}

func TestAudiobookLibraryABSFilterDataRoute(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	version, err := loadABSFilterDataVersion(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	api.filterData = &absFilterDataCache{
		Version: audiobookFilterDataCacheVersion, DataVersion: version, LoadedAt: time.Now(),
		Data: map[string]any{
			"authors":   []any{},
			"bookCount": 7,
			"loadedAt":  int64(123),
		},
	}

	response := httptest.NewRecorder()
	api.audiobookshelfHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/filterdata", nil))
	var filterdata map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &filterdata); err != nil || response.Code != http.StatusOK || filterdata["bookCount"] != float64(7) || filterdata["loadedAt"] != float64(123) {
		t.Fatalf("ABS filterdata response %d: %s", response.Code, response.Body.String())
	}
	for _, wrapperKey := range []string{"library", "filterdata", "issues", "numUserPlaylists"} {
		if _, ok := filterdata[wrapperKey]; ok {
			t.Fatalf("ABS filterdata response contains wrapper key %q: %s", wrapperKey, response.Body.String())
		}
	}
}

func TestAudiobookLibraryABSFilterDataCachesAndPreservesEntityShape(t *testing.T) {
	raw, err := json.Marshal(absFilterEntity{ID: "author:jane-doe", Name: "Jane Doe"})
	if err != nil || string(raw) != `{"id":"author:jane-doe","name":"Jane Doe"}` {
		t.Fatalf("ABS filter entity shape raw=%s err=%v", raw, err)
	}

	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryFixture(t, store)
	firstAuthor, firstSeries := "Jane Doe", "North"
	if _, found, err := store.UpdateBookMetadata(context.Background(), book.ID, audiobook.BookMetadataPatch{Author: &firstAuthor, Series: &firstSeries}); err != nil || !found {
		t.Fatalf("initial metadata update found=%v err=%v", found, err)
	}
	api := newAudiobookLibraryAPI(nil, nil)
	first, err := api.absLibraryFilterData(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := first["authors"].([]absFilterEntity); !ok {
		t.Fatalf("authors use unexpected representation: %T", first["authors"])
	}
	loadedAt := first["loadedAt"]
	second, err := api.absLibraryFilterData(context.Background(), store)
	if err != nil || second["loadedAt"] != loadedAt {
		t.Fatalf("cached filterdata loadedAt=%v want=%v err=%v", second["loadedAt"], loadedAt, err)
	}

	secondAuthor, secondSeries := "Mary Major", "South"
	if _, found, err := store.UpdateBookMetadata(context.Background(), book.ID, audiobook.BookMetadataPatch{Author: &secondAuthor, Series: &secondSeries}); err != nil || !found {
		t.Fatalf("second metadata update found=%v err=%v", found, err)
	}
	updated, err := api.absLibraryFilterData(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	authors := updated["authors"].([]absFilterEntity)
	series := updated["series"].([]absFilterEntity)
	if len(authors) != 1 || authors[0].Name != secondAuthor || len(series) != 1 || series[0].Name != secondSeries {
		t.Fatalf("filterdata was not invalidated after edit: authors=%+v series=%+v", authors, series)
	}
	loadedAt = updated["loadedAt"]
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	fallback, err := api.absLibraryFilterData(context.Background(), store)
	if err != nil || fallback["loadedAt"] != loadedAt {
		t.Fatalf("cached fallback loadedAt=%v want=%v err=%v", fallback["loadedAt"], loadedAt, err)
	}
}

func TestAudiobookLibraryABSFilterDataInvalidatesAfterScan(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	scanAudiobookLibraryFixture(t, store)
	api := newAudiobookLibraryAPI(nil, nil)
	first, err := api.absLibraryFilterData(context.Background(), store)
	if err != nil || first["bookCount"] != 1 {
		t.Fatalf("first filterdata=%+v err=%v", first, err)
	}
	first["stale"] = true

	scanAudiobookLibraryFixture(t, store)
	second, err := api.absLibraryFilterData(context.Background(), store)
	if err != nil || second["bookCount"] != 2 {
		t.Fatalf("filterdata after scan=%+v err=%v", second, err)
	}
	if _, stale := second["stale"]; stale {
		t.Fatal("filterdata cache was not invalidated after scan")
	}
}

func TestAudiobookLibraryABSFilterDataCacheBoundaries(t *testing.T) {
	now := time.Now()
	version := absFilterDataVersion{}
	cache := &absFilterDataCache{
		Version: audiobookFilterDataCacheVersion, DataVersion: version,
		AuthorCount: audiobookFilterDataCacheMaxEntities,
		LoadedAt:    now, Data: map[string]any{"authors": []any{}},
	}
	if !cache.matches(now, version) {
		t.Fatal("valid filterdata cache did not match")
	}
	cache.Version--
	if cache.usable(now) {
		t.Fatal("filterdata cache with an old schema version was accepted")
	}
	cache.Version = audiobookFilterDataCacheVersion
	cache.SeriesCount = 1
	if cache.usable(now) || absFilterDataCacheFits(cache.AuthorCount, cache.SeriesCount) {
		t.Fatal("filterdata cache over the entity limit was accepted")
	}
}

func TestAudiobookLibraryABSExpandedUsesAllTracks(t *testing.T) {
	store := openAudiobookLibraryStore(t)
	book := scanAudiobookLibraryTracksFixture(t, store, audiobook.DefaultPageSize+1)
	api := newAudiobookLibraryAPI(func() (*audiobook.Store, error) { return store, nil }, nil)
	recorder := httptest.NewRecorder()
	api.audiobookshelfHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/items/"+book.ID+"?expanded=1", nil))
	var item struct {
		LibraryFiles []json.RawMessage `json:"libraryFiles"`
		Media        struct {
			Tracks     []json.RawMessage `json:"tracks"`
			AudioFiles []json.RawMessage `json:"audioFiles"`
		} `json:"media"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &item); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("ABS expanded response %d: %s", recorder.Code, recorder.Body.String())
	}
	want := audiobook.DefaultPageSize + 1
	if len(item.Media.Tracks) != want || len(item.Media.AudioFiles) != want || len(item.LibraryFiles) != want {
		t.Fatalf("expanded file counts tracks=%d audioFiles=%d libraryFiles=%d want=%d", len(item.Media.Tracks), len(item.Media.AudioFiles), len(item.LibraryFiles), want)
	}
}

func TestAudiobookshelfLibraryHandlerInjectsProgressLookup(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.audiobookshelfSocket.Close)
	store, err := s.audiobookService()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	book := scanAudiobookLibraryFixture(t, store)
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthUsername = "admin"
	cfg.AuthPasswordHash, err = hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(s.paths, cfg); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.UpsertProgress(context.Background(), audiobook.Progress{
		UserID: s.audiobookConfigUserID(), BookID: book.ID, PositionMS: 12000, DurationMS: 60000,
	}); err != nil {
		t.Fatal(err)
	}
	token := s.audiobookshelfAuth.issueToken(cfg, audiobookshelfAccessPurpose, time.Now().Add(time.Hour))
	request := httptest.NewRequest(http.MethodGet, "/api/libraries/"+audiobookLibraryID+"/personalized", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	s.audiobookshelfLibraryHandler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"userMediaProgress":{"currentTime":12`) {
		t.Fatalf("ABS personalized progress response %d: %s", recorder.Code, recorder.Body.String())
	}
}

func openAudiobookLibraryStore(t *testing.T) *audiobook.Store {
	t.Helper()
	store, err := audiobook.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func openAudiobookCatalogContractStore(t *testing.T) *audiobook.Store {
	t.Helper()
	dir := t.TempDir()
	store, err := audiobook.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := core.OpenSQLiteDB(filepath.Join(dir, audiobook.DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	for _, book := range []struct {
		id, title, author, series string
		index                     float64
	}{
		{id: "book_atlas", title: "The Atlas", author: "Ada Lovelace", series: "North", index: 1},
		{id: "book_binary", title: "Binary Stars", author: "Ada Lovelace", series: "North", index: 2},
	} {
		_, err := db.Exec(`
			INSERT INTO books (id, root_path, path, rel_path, title, author, series, series_index, genres,
				last_seen_run_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, '[]', 'contract', '2026-01-01T00:00:00Z', '2026-01-02T00:00:00Z')
		`, book.id, dir, filepath.Join(dir, book.id), book.id, book.title, book.author, book.series, book.index)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = audiobook.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func openAudiobookScanLogContractStore(t *testing.T) (*audiobook.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := audiobook.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := core.OpenSQLiteDB(filepath.Join(dir, audiobook.DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "root-a")
	otherRoot := filepath.Join(dir, "root-b")
	for index, runRoot := range []string{root, root, root, root, root, otherRoot, otherRoot} {
		_, err := db.Exec(`
			INSERT INTO scan_runs (id, root_path, status, started_at)
			VALUES (?, ?, 'completed', ?)
		`, fmt.Sprintf("run-%d", index+1), runRoot, fmt.Sprintf("2026-01-01T00:00:%02dZ", index+1))
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = audiobook.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, root
}

func scanAudiobookLibraryFixture(t *testing.T, store *audiobook.Store) audiobook.Book {
	return scanAudiobookLibraryTracksFixture(t, store, 1)
}

func scanAudiobookLibraryTracksFixture(t *testing.T, store *audiobook.Store, trackCount int) audiobook.Book {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "Book")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= trackCount; index++ {
		path := filepath.Join(dir, fmt.Sprintf("%03d.mp3", index))
		if err := os.WriteFile(path, []byte(fmt.Sprintf("audiobook fixture %d", index)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Scan(context.Background(), root, audiobook.ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListBooks(context.Background(), audiobook.BookListOptions{Limit: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("books=%+v err=%v", page, err)
	}
	return page.Items[0]
}

func scanAudiobookLibraryBooksFixture(t *testing.T, store *audiobook.Store, bookCount int) []audiobook.Book {
	t.Helper()
	root := t.TempDir()
	for index := range bookCount {
		dir := filepath.Join(root, fmt.Sprintf("Book %03d", index))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "001.mp3"), []byte(fmt.Sprintf("audiobook fixture %d", index)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Scan(context.Background(), root, audiobook.ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListBooks(context.Background(), audiobook.BookListOptions{Limit: bookCount})
	if err != nil || len(page.Items) != bookCount {
		t.Fatalf("books=%d want=%d err=%v", len(page.Items), bookCount, err)
	}
	return page.Items
}
