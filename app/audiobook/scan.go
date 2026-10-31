package audiobook

import (
	"context"
	"database/sql"
	"encoding/json"
	"flowpan/app/core"
	"flowpan/app/pluginapi"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	scanStatusRunning   = "running"
	scanStatusCompleted = "completed"
	scanStatusFailed    = "failed"
	scanWorkerLimit     = 4
)

type scannedFile struct {
	cloud       *CloudAudioEntry
	path        string
	relPath     string
	bookPath    string
	filename    string
	size        int64
	modTimeNS   int64
	fingerprint string
	metadata    fileMetadata
	existing    *Track
	cached      bool
}

type resolvedTrack struct {
	file      *scannedFile
	id        string
	bookID    string
	oldBookID string
	kind      string
	existing  *Track
}

type resolvedBook struct {
	path     string
	id       string
	existing *Book
}

type rowsQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type trackFingerprint struct {
	size        int64
	fingerprint string
}

func (s *Store) Scan(ctx context.Context, root string, options ScanOptions) (ScanRun, error) {
	if s == nil || s.db == nil {
		return ScanRun{}, fmt.Errorf("audiobook store is closed")
	}
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	root, err := absolutePath(root)
	if err != nil {
		return ScanRun{}, err
	}
	runID, err := newID("scan")
	if err != nil {
		return ScanRun{}, err
	}
	run := ScanRun{ID: runID, RootPath: root, Status: scanStatusRunning, StartedAt: s.timestamp()}
	if err := s.createScanRun(ctx, run); err != nil {
		return ScanRun{}, err
	}

	files, images, unmatchedTracks, err := s.walkSnapshot(ctx, root, options)
	if err != nil {
		s.failScanRun(&run, err)
		return run, err
	}
	run.FilesSeen = len(files)
	if err := s.applySnapshot(ctx, &run, files, images, unmatchedTracks); err != nil {
		s.failScanRun(&run, err)
		return run, err
	}
	return run, nil
}

func (s *Store) walkSnapshot(ctx context.Context, root string, options ScanOptions) ([]*scannedFile, map[string][]string, map[string]Track, error) {
	ffprobePath := strings.TrimSpace(options.FFprobePath)
	if !options.SkipProbe && ffprobePath == "" {
		ffprobePath, _ = exec.LookPath("ffprobe")
	}
	existingByPath, err := loadTracksByPath(ctx, s.db, root)
	if err != nil {
		return nil, nil, nil, err
	}
	cachedPointers := make(map[string]Track)
	for _, track := range existingByPath {
		if IsSTRM(track.Path) && track.Fingerprint != "" {
			cachedPointers[track.Fingerprint] = track
		}
	}
	files := make([]*scannedFile, 0)
	pending := make([]*scannedFile, 0)
	images := make(map[string][]string)
	metadataDirectories := make(map[string]struct{})
	err = s.walkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		path = filepath.Clean(path)
		if samePath(entry.Name(), bookMetadataFilename) {
			metadataDirectories[filepath.Dir(path)] = struct{}{}
			return nil
		}
		if isImageFile(path) {
			images[filepath.Dir(path)] = append(images[filepath.Dir(path)], path)
			return nil
		}
		if !isAudioFile(path) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		file := &scannedFile{
			path:      path,
			relPath:   filepath.Clean(relative),
			bookPath:  bookDirectory(root, path),
			filename:  filepath.Base(path),
			size:      info.Size(),
			modTimeNS: info.ModTime().UnixNano(),
			metadata:  fallbackMetadata(path),
		}
		// STRM content is tiny. Hash it locally on every scan so a changed URL
		// cannot be hidden by equal size/timestamps. Reuse metadata across touches
		// and renames when the actual pointer bytes have not changed.
		if IsSTRM(path) {
			if _, err := strmSource(path); err != nil {
				return err
			}
			file.fingerprint, err = fingerprintFile(path, file.size)
			if err != nil {
				return err
			}
			if previous, ok := cachedPointers[file.fingerprint]; ok {
				file.metadata = metadataFromTrack(previous)
				file.cached = true
			}
		}
		existing, found := existingByPath[path]
		if found {
			delete(existingByPath, path)
			file.existing = &existing
			if existing.Size == file.size && existing.ModTimeNS == file.modTimeNS && existing.Fingerprint != "" && (!IsSTRM(path) || existing.Fingerprint == file.fingerprint) {
				file.fingerprint = existing.Fingerprint
				file.metadata = metadataFromTrack(existing)
				file.cached = true
				files = append(files, file)
				return nil
			}
		}
		files = append(files, file)
		if !file.cached {
			pending = append(pending, file)
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	for _, file := range files {
		file.bookPath = bookDirectoryWithMetadata(root, file.path, metadataDirectories)
	}
	if err := s.prepareScanFiles(ctx, pending, ffprobePath, options, len(files)); err != nil {
		return nil, nil, nil, err
	}
	return files, images, existingByPath, nil
}

func bookDirectoryWithMetadata(root, audioPath string, metadataDirectories map[string]struct{}) string {
	for directory := filepath.Dir(audioPath); pathWithin(root, directory); directory = filepath.Dir(directory) {
		if _, found := metadataDirectories[directory]; found {
			return directory
		}
		if samePath(root, directory) {
			break
		}
	}
	return bookDirectory(root, audioPath)
}

func (s *Store) prepareScanFiles(ctx context.Context, files []*scannedFile, ffprobePath string, options ScanOptions, total int) error {
	processed := total - len(files)
	if options.Progress != nil {
		options.Progress(processed, total, "")
	}
	if len(files) == 0 {
		return nil
	}

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan *scannedFile)
	workers := min(scanWorkerLimit, len(files))
	for _, f := range files {
		if IsSTRM(f.path) {
			workers = min(workers, 2)
			break
		}
	}
	var workersWG sync.WaitGroup
	var stateMu sync.Mutex
	var firstErr error

	fail := func(err error) {
		stateMu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		stateMu.Unlock()
	}
	report := func(file *scannedFile) {
		stateMu.Lock()
		processed++
		if options.Progress != nil {
			options.Progress(processed, total, file.relPath)
		}
		stateMu.Unlock()
	}

	workersWG.Add(workers)
	for range workers {
		go func() {
			defer workersWG.Done()
			for file := range jobs {
				if workCtx.Err() != nil {
					return
				}
				fingerprint, err := fingerprintFile(file.path, file.size)
				if err != nil {
					fail(err)
					return
				}
				file.fingerprint = fingerprint
				if IsSTRM(file.path) {
					if _, err := strmSource(file.path); err != nil {
						fail(fmt.Errorf("STRM %s: %w", file.filename, err))
						return
					}
					if ffprobePath == "" && !options.SkipProbe {
						fail(fmt.Errorf("STRM scan requires ffprobe"))
						return
					}
				}
				if ffprobePath != "" && !options.SkipProbe {
					if probed, probeErr := s.probe(workCtx, ffprobePath, file.path); probeErr == nil {
						file.metadata = mergeMetadata(file.metadata, probed)
					} else if IsSTRM(file.path) {
						fail(probeErr)
						return
					}
				}
				report(file)
			}
		}()
	}

sendFiles:
	for _, file := range files {
		select {
		case jobs <- file:
		case <-workCtx.Done():
			break sendFiles
		}
	}
	close(jobs)
	workersWG.Wait()
	stateMu.Lock()
	err := firstErr
	stateMu.Unlock()
	if err != nil {
		return err
	}
	return ctx.Err()
}

func loadTracksByPath(ctx context.Context, q rowsQueryer, root string) (map[string]Track, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+trackColumns+" FROM tracks WHERE root_path = ?", root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tracks := make(map[string]Track)
	for rows.Next() {
		track, err := scanTrack(rows)
		if err != nil {
			return nil, err
		}
		tracks[filepath.Clean(track.Path)] = track
	}
	return tracks, rows.Err()
}

func (s *Store) applySnapshot(ctx context.Context, run *ScanRun, files []*scannedFile, images map[string][]string, unmatchedTracks map[string]Track, scopes ...pluginapi.Scope) error {
	tracks, err := resolveTrackIdentities(files, unmatchedTracks)
	if err != nil {
		return err
	}
	groups := make(map[string][]*resolvedTrack)
	for _, track := range tracks {
		groups[track.file.bookPath] = append(groups[track.file.bookPath], track)
	}
	metadataByPath := make(map[string]bookMetadataFile, len(groups))
	bookPaths := make([]string, 0, len(groups))
	for bookPath := range groups {
		bookPaths = append(bookPaths, bookPath)
	}
	sort.Strings(bookPaths)
	for _, bookPath := range bookPaths {
		metadata, found, err := readBookMetadataFile(bookPath)
		if err != nil {
			return err
		}
		if !found && len(metadata.Chapters) == 0 {
			applyFilenameChapterOrder(groups[bookPath])
		}
		chapters, changed, err := applyChapterMetadataToScanned(bookPath, groups[bookPath], metadata.Chapters)
		if err != nil {
			return fmt.Errorf("apply audiobook chapters %q: %w", filepath.Join(bookPath, bookMetadataFilename), err)
		}
		metadata.Chapters = chapters
		if found && changed {
			if err := writeBookMetadataFileAtomic(bookPath, metadata); err != nil {
				return err
			}
		}
		metadataByPath[bookPath] = metadata
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	booksByPath, booksByID, err := loadBooksByRoot(ctx, tx, run.RootPath)
	if err != nil {
		return err
	}
	books, err := resolveBooks(groups, booksByPath, booksByID)
	if err != nil {
		return err
	}
	run.BooksSeen = len(books)
	now := s.timestamp()
	for _, resolved := range books {
		metadata := metadataByPath[resolved.path]
		book := deriveBook(run.RootPath, resolved.path, groups[resolved.path], images)
		if resolved.existing != nil {
			fillBookMetadata(&book, *resolved.existing)
			fillCachedBookFlags(&book, *resolved.existing, groups[resolved.path])
		}
		if err := applyBookMetadataPatch(&book, metadata.BookMetadataPatch); err != nil {
			return fmt.Errorf("apply audiobook metadata %q: %w", filepath.Join(resolved.path, bookMetadataFilename), err)
		}
		book.ID = resolved.id
		if err := upsertBook(ctx, tx, book, resolved.existing, run.ID, now); err != nil {
			return err
		}
	}
	bookIDs := make(map[string]string, len(books))
	for _, book := range books {
		bookIDs[book.path] = book.id
	}
	for _, resolved := range tracks {
		resolved.bookID = bookIDs[resolved.file.bookPath]
		if resolved.kind == "unchanged" && resolved.oldBookID != resolved.bookID {
			resolved.kind = "updated"
		}
		if resolved.kind == "unchanged" && resolved.existing != nil {
			metadata := resolved.file.metadata
			if resolved.existing.Title != metadata.Title || resolved.existing.TrackNumber != metadata.TrackNumber {
				resolved.kind = "updated"
			}
		}
		if resolved.existing != nil && (resolved.file.filename != resolved.existing.Filename || resolved.file.relPath != resolved.existing.RelPath) {
			resolved.kind = "renamed"
		}
		if err := upsertTrack(ctx, tx, run.RootPath, resolved, run.ID, now); err != nil {
			return err
		}
		if c := resolved.file.cloud; c != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE tracks SET cloud_account_id=?, cloud_file_id=?, cloud_pickcode=? WHERE id=?`, c.AccountID, c.ID, c.Pickcode, resolved.id); err != nil {
				return err
			}
		}
		switch resolved.kind {
		case "added":
			run.AddedTracks++
		case "renamed":
			run.RenamedTracks++
		case "updated":
			run.UpdatedTracks++
		default:
			run.UnchangedTracks++
		}
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE tracks SET deleted_at = ?, updated_at = ?
		WHERE root_path = ? AND deleted_at = '' AND last_seen_run_id <> ?
	`, now, now, run.RootPath, run.ID)
	if err != nil {
		return err
	}
	missing, err := result.RowsAffected()
	if err != nil {
		return err
	}
	run.MissingTracks = int(missing)
	result, err = tx.ExecContext(ctx, `
		UPDATE books SET deleted_at = ?, updated_at = ?
		WHERE root_path = ? AND deleted_at = '' AND last_seen_run_id <> ?
	`, now, now, run.RootPath, run.ID)
	if err != nil {
		return err
	}
	missing, err = result.RowsAffected()
	if err != nil {
		return err
	}
	run.MissingBooks = int(missing)
	run.Status = scanStatusCompleted
	run.FinishedAt = now
	if err := updateScanRun(ctx, tx, *run); err != nil {
		return err
	}
	scope := pluginapi.Scope{Accounts: []string{"local"}, Directories: []string{run.RootPath}}
	if len(scopes) > 0 && len(scopes[0].Directories) > 0 {
		scope = scopes[0]
	}
	if err := core.AppendPluginOutbox(ctx, tx, "audiobook.changed", run.ID, scope, map[string]any{"run_id": run.ID, "root": run.RootPath, "tracks_added": run.AddedTracks, "tracks_updated": run.UpdatedTracks, "tracks_renamed": run.RenamedTracks, "tracks_removed": run.MissingTracks, "books_removed": run.MissingBooks}); err != nil {
		return err
	}
	return tx.Commit()
}

func resolveTrackIdentities(files []*scannedFile, unmatchedTracks map[string]Track) ([]*resolvedTrack, error) {
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	discovered := make(map[string]struct{}, len(files))
	claimed := make(map[string]struct{}, len(files))
	renameIndex := make(map[trackFingerprint][]Track)
	for _, track := range unmatchedTracks {
		if track.DeletedAt == "" && track.Fingerprint != "" {
			key := trackFingerprint{size: track.Size, fingerprint: track.Fingerprint}
			renameIndex[key] = append(renameIndex[key], track)
		}
	}
	resolved := make([]*resolvedTrack, 0, len(files))
	for _, file := range files {
		discovered[file.path] = struct{}{}
		if file.existing != nil {
			claimed[file.existing.ID] = struct{}{}
		}
	}
	for _, file := range files {
		if file.existing != nil {
			kind := "updated"
			if file.cached && file.existing.DeletedAt == "" {
				kind = "unchanged"
			}
			if file.path != file.existing.Path {
				kind = "renamed"
			}
			resolved = append(resolved, &resolvedTrack{
				file: file, id: file.existing.ID, oldBookID: file.existing.BookID,
				kind: kind, existing: file.existing,
			})
			continue
		}
		candidates := renameIndex[trackFingerprint{size: file.size, fingerprint: file.fingerprint}]
		if len(candidates) == 1 {
			candidate := candidates[0]
			_, pathStillExists := discovered[candidate.Path]
			_, alreadyClaimed := claimed[candidate.ID]
			if !pathStillExists && !alreadyClaimed {
				claimed[candidate.ID] = struct{}{}
				copy := candidate
				resolved = append(resolved, &resolvedTrack{
					file: file, id: candidate.ID, oldBookID: candidate.BookID,
					kind: "renamed", existing: &copy,
				})
				continue
			}
		}
		id, err := newID("track")
		if err != nil {
			return nil, err
		}
		claimed[id] = struct{}{}
		resolved = append(resolved, &resolvedTrack{file: file, id: id, kind: "added"})
	}
	return resolved, nil
}

func applyFilenameChapterOrder(tracks []*resolvedTrack) {
	if len(tracks) == 0 {
		return
	}
	for _, track := range tracks {
		if track.file.metadata.TrackNumber > 0 {
			return
		}
	}
	sort.SliceStable(tracks, func(i, j int) bool {
		left, right := tracks[i].file, tracks[j].file
		if left.metadata.DiscNumber != right.metadata.DiscNumber {
			return left.metadata.DiscNumber < right.metadata.DiscNumber
		}
		return naturalPathLess(left.relPath, right.relPath)
	})
	lastDisc, number := -1, 0
	for _, track := range tracks {
		disc := track.file.metadata.DiscNumber
		if disc != lastDisc {
			lastDisc, number = disc, 0
		}
		number++
		track.file.metadata.TrackNumber = number
	}
}

func naturalPathLess(left, right string) bool {
	left = strings.ToLower(filepath.ToSlash(left))
	right = strings.ToLower(filepath.ToSlash(right))
	for i, j := 0, 0; i < len(left) && j < len(right); {
		if isASCIIDigit(left[i]) && isASCIIDigit(right[j]) {
			leftStart, rightStart := i, j
			for i < len(left) && isASCIIDigit(left[i]) {
				i++
			}
			for j < len(right) && isASCIIDigit(right[j]) {
				j++
			}
			leftNumber, rightNumber := strings.TrimLeft(left[leftStart:i], "0"), strings.TrimLeft(right[rightStart:j], "0")
			if leftNumber == "" {
				leftNumber = "0"
			}
			if rightNumber == "" {
				rightNumber = "0"
			}
			if len(leftNumber) != len(rightNumber) {
				return len(leftNumber) < len(rightNumber)
			}
			if leftNumber != rightNumber {
				return leftNumber < rightNumber
			}
			if i-leftStart != j-rightStart {
				return i-leftStart < j-rightStart
			}
			continue
		}
		if left[i] != right[j] {
			return left[i] < right[j]
		}
		i++
		j++
	}
	return len(left) < len(right)
}

func isASCIIDigit(value byte) bool {
	return value >= '0' && value <= '9'
}

func loadBooksByRoot(ctx context.Context, q rowsQueryer, root string) (map[string]Book, map[string]Book, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+bookColumns+" FROM books WHERE root_path = ?", root)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	byPath := make(map[string]Book)
	byID := make(map[string]Book)
	for rows.Next() {
		book, err := scanBook(rows)
		if err != nil {
			return nil, nil, err
		}
		byPath[filepath.Clean(book.Path)] = book
		byID[book.ID] = book
	}
	return byPath, byID, rows.Err()
}

func resolveBooks(groups map[string][]*resolvedTrack, booksByPath, booksByID map[string]Book) ([]*resolvedBook, error) {
	paths := make([]string, 0, len(groups))
	discovered := make(map[string]struct{}, len(groups))
	for path := range groups {
		paths = append(paths, path)
		discovered[path] = struct{}{}
	}
	sort.Strings(paths)
	resolved := make(map[string]*resolvedBook, len(paths))
	used := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		book, found := booksByPath[path]
		if found {
			copy := book
			resolved[path] = &resolvedBook{path: path, id: book.ID, existing: &copy}
			used[book.ID] = struct{}{}
		}
	}
	for _, path := range paths {
		if resolved[path] != nil {
			continue
		}
		oldIDs := make(map[string]struct{})
		for _, track := range groups[path] {
			if track.kind == "renamed" && track.oldBookID != "" {
				oldIDs[track.oldBookID] = struct{}{}
			}
		}
		if len(oldIDs) == 1 {
			for oldID := range oldIDs {
				_, alreadyUsed := used[oldID]
				book, found := booksByID[oldID]
				_, oldPathStillExists := discovered[book.Path]
				if found && !alreadyUsed && !oldPathStillExists {
					copy := book
					resolved[path] = &resolvedBook{path: path, id: oldID, existing: &copy}
					used[oldID] = struct{}{}
				}
			}
		}
		if resolved[path] == nil {
			id, err := newID("book")
			if err != nil {
				return nil, err
			}
			resolved[path] = &resolvedBook{path: path, id: id}
			used[id] = struct{}{}
		}
	}
	books := make([]*resolvedBook, 0, len(paths))
	for _, path := range paths {
		books = append(books, resolved[path])
	}
	return books, nil
}

func deriveBook(root, path string, tracks []*resolvedTrack, images map[string][]string) Book {
	sort.SliceStable(tracks, func(i, j int) bool {
		left, right := tracks[i].file, tracks[j].file
		if left.metadata.DiscNumber != right.metadata.DiscNumber {
			return left.metadata.DiscNumber < right.metadata.DiscNumber
		}
		if left.metadata.TrackNumber != right.metadata.TrackNumber {
			return left.metadata.TrackNumber < right.metadata.TrackNumber
		}
		return strings.ToLower(left.filename) < strings.ToLower(right.filename)
	})
	book := Book{RootPath: root, Path: path, TrackCount: len(tracks)}
	if relative, err := filepath.Rel(root, path); err == nil && relative != "." {
		book.RelPath = filepath.Clean(relative)
	}
	coverCandidates := append([]string(nil), images[path]...)
	seenCover := make(map[string]struct{}, len(coverCandidates))
	for _, cover := range coverCandidates {
		seenCover[cover] = struct{}{}
	}
	for _, track := range tracks {
		metadata := track.file.metadata
		book.Title = firstNonEmpty(book.Title, metadata.Album)
		book.Subtitle = firstNonEmpty(book.Subtitle, metadata.Subtitle)
		book.Author = firstNonEmpty(book.Author, metadata.AlbumArtist, metadata.Artist)
		book.Narrator = firstNonEmpty(book.Narrator, metadata.Narrator)
		book.Series = firstNonEmpty(book.Series, metadata.Series)
		if book.SeriesIndex == 0 {
			book.SeriesIndex = metadata.SeriesIndex
		}
		book.Publisher = firstNonEmpty(book.Publisher, metadata.Publisher)
		if book.PublishedYear == 0 {
			book.PublishedYear = metadata.PublishedYear
		}
		book.Language = firstNonEmpty(book.Language, metadata.Language)
		book.ISBN = firstNonEmpty(book.ISBN, metadata.ISBN)
		book.ASIN = firstNonEmpty(book.ASIN, metadata.ASIN)
		book.Genres = mergeGenres(book.Genres, metadata.Genres)
		book.Tags = mergeGenres(book.Tags, metadata.Tags)
		book.Explicit = book.Explicit || metadata.Explicit
		book.Abridged = book.Abridged || metadata.Abridged
		book.Description = firstNonEmpty(book.Description, metadata.Description)
		if book.Year == 0 {
			book.Year = metadata.Year
		}
		book.DurationMS += metadata.DurationMS
		for _, cover := range images[filepath.Dir(track.file.path)] {
			if _, ok := seenCover[cover]; !ok {
				seenCover[cover] = struct{}{}
				coverCandidates = append(coverCandidates, cover)
			}
		}
	}
	if book.Title == "" && len(tracks) == 1 && path == root {
		book.Title = tracks[0].file.metadata.Title
	}
	if book.Title == "" && len(tracks) > 0 && tracks[0].file.cloud != nil {
		book.Title = tracks[0].file.cloud.BookName
	}
	book.Title = firstNonEmpty(book.Title, filepath.Base(path))
	book.CoverPath = chooseCover(coverCandidates)
	return book
}

func upsertBook(ctx context.Context, tx *sql.Tx, book Book, existing *Book, runID, now string) error {
	book.Series, book.SeriesIndex = normalizeAudiobookSeries(book.Series, book.SeriesIndex)
	genres, err := json.Marshal(book.Genres)
	if err != nil {
		return err
	}
	tags, err := json.Marshal(book.Tags)
	if err != nil {
		return err
	}
	if existing == nil {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO books (
				id, root_path, path, rel_path, title, subtitle, author, narrator, series, series_index,
				publisher, published_year, language, isbn, asin, genres, tags, explicit, abridged, description, cover_path,
				year, track_count, duration_ms, last_seen_run_id, deleted_at, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
		`, book.ID, book.RootPath, book.Path, book.RelPath, book.Title, book.Subtitle, book.Author,
			book.Narrator, book.Series, book.SeriesIndex, book.Publisher, book.PublishedYear, book.Language,
			book.ISBN, book.ASIN, string(genres), string(tags), book.Explicit, book.Abridged,
			book.Description, book.CoverPath, book.Year, book.TrackCount,
			book.DurationMS, runID, now, now)
		return err
	}
	changed := existing.RootPath != book.RootPath || existing.Path != book.Path || existing.RelPath != book.RelPath ||
		existing.Title != book.Title || existing.Subtitle != book.Subtitle || existing.Author != book.Author ||
		existing.Narrator != book.Narrator || existing.Series != book.Series || existing.SeriesIndex != book.SeriesIndex ||
		existing.Publisher != book.Publisher || existing.PublishedYear != book.PublishedYear || existing.Language != book.Language ||
		existing.ISBN != book.ISBN || existing.ASIN != book.ASIN || !sameGenres(existing.Genres, book.Genres) ||
		!sameGenres(existing.Tags, book.Tags) || existing.Explicit != book.Explicit || existing.Abridged != book.Abridged ||
		existing.Description != book.Description || existing.CoverPath != book.CoverPath || existing.Year != book.Year ||
		existing.TrackCount != book.TrackCount || existing.DurationMS != book.DurationMS || existing.DeletedAt != ""
	if !changed {
		_, err := tx.ExecContext(ctx, `UPDATE books SET last_seen_run_id = ? WHERE id = ?`, runID, book.ID)
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE books SET root_path = ?, path = ?, rel_path = ?, title = ?, subtitle = ?, author = ?, narrator = ?,
			series = ?, series_index = ?, publisher = ?, published_year = ?, language = ?, isbn = ?, asin = ?, genres = ?, tags = ?,
			explicit = ?, abridged = ?, description = ?, cover_path = ?, year = ?, track_count = ?, duration_ms = ?,
			last_seen_run_id = ?, deleted_at = '', updated_at = ? WHERE id = ?
	`, book.RootPath, book.Path, book.RelPath, book.Title, book.Subtitle, book.Author, book.Narrator,
		book.Series, book.SeriesIndex, book.Publisher, book.PublishedYear, book.Language, book.ISBN, book.ASIN,
		string(genres), string(tags), book.Explicit, book.Abridged, book.Description, book.CoverPath,
		book.Year, book.TrackCount, book.DurationMS, runID, now, book.ID)
	return err
}

func upsertTrack(ctx context.Context, tx *sql.Tx, root string, resolved *resolvedTrack, runID, now string) error {
	file := resolved.file
	metadata := file.metadata
	if resolved.existing == nil {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO tracks (
				id, book_id, root_path, path, rel_path, filename, title, album, artist, album_artist,
				narrator, genre, description, year, disc_number, track_number, duration_ms, codec,
				bit_rate, size, mod_time_ns, fingerprint, embedded_cover, last_seen_run_id,
				deleted_at, created_at, updated_at, media_mime, source_size
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?)
		`, resolved.id, resolved.bookID, root, file.path, file.relPath, file.filename, metadata.Title,
			metadata.Album, metadata.Artist, metadata.AlbumArtist, metadata.Narrator, metadata.Genre,
			metadata.Description, metadata.Year, metadata.DiscNumber, metadata.TrackNumber,
			metadata.DurationMS, metadata.Codec, metadata.BitRate, file.size, file.modTimeNS,
			file.fingerprint, metadata.HasEmbeddedCover, runID, now, now, metadata.MediaMIME, metadata.SourceSize)
		return err
	}
	if resolved.kind == "unchanged" {
		_, err := tx.ExecContext(ctx, `UPDATE tracks SET book_id = ?, last_seen_run_id = ? WHERE id = ?`, resolved.bookID, runID, resolved.id)
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE tracks SET book_id = ?, root_path = ?, path = ?, rel_path = ?, filename = ?, title = ?,
			album = ?, artist = ?, album_artist = ?, narrator = ?, genre = ?, description = ?, year = ?,
			disc_number = ?, track_number = ?, duration_ms = ?, codec = ?, bit_rate = ?, size = ?,
			mod_time_ns = ?, fingerprint = ?, embedded_cover = ?, last_seen_run_id = ?, deleted_at = '',
			updated_at = ?, media_mime = ?, source_size = ? WHERE id = ?
	`, resolved.bookID, root, file.path, file.relPath, file.filename, metadata.Title, metadata.Album,
		metadata.Artist, metadata.AlbumArtist, metadata.Narrator, metadata.Genre, metadata.Description,
		metadata.Year, metadata.DiscNumber, metadata.TrackNumber, metadata.DurationMS, metadata.Codec,
		metadata.BitRate, file.size, file.modTimeNS, file.fingerprint, metadata.HasEmbeddedCover,
		runID, now, metadata.MediaMIME, metadata.SourceSize, resolved.id)
	return err
}

func metadataFromTrack(track Track) fileMetadata {
	return fileMetadata{
		Title: track.Title, Album: track.Album, Artist: track.Artist, AlbumArtist: track.AlbumArtist,
		Narrator: track.Narrator, Genre: track.Genre, Description: track.Description, Year: track.Year,
		DiscNumber: track.DiscNumber, TrackNumber: track.TrackNumber, DurationMS: track.DurationMS,
		MediaMIME: track.MediaMIME, SourceSize: track.SourceSize, Codec: track.Codec, BitRate: track.BitRate, HasEmbeddedCover: track.HasEmbeddedCover,
	}
}

func mergeGenres(current, incoming []string) []string {
	genres := make([]string, 0, len(current)+len(incoming))
	genres = append(genres, current...)
	seen := make(map[string]struct{}, len(genres)+len(incoming))
	for _, genre := range genres {
		seen[strings.ToLower(genre)] = struct{}{}
	}
	for _, genre := range incoming {
		key := strings.ToLower(strings.TrimSpace(genre))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		genres = append(genres, strings.TrimSpace(genre))
	}
	return genres
}

func sameGenres(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func fillBookMetadata(book *Book, existing Book) {
	book.Subtitle = firstNonEmpty(book.Subtitle, existing.Subtitle)
	book.Series = firstNonEmpty(book.Series, existing.Series)
	if book.SeriesIndex == 0 {
		book.SeriesIndex = existing.SeriesIndex
	}
	book.Publisher = firstNonEmpty(book.Publisher, existing.Publisher)
	if book.PublishedYear == 0 {
		book.PublishedYear = existing.PublishedYear
	}
	book.Language = firstNonEmpty(book.Language, existing.Language)
	book.ISBN = firstNonEmpty(book.ISBN, existing.ISBN)
	book.ASIN = firstNonEmpty(book.ASIN, existing.ASIN)
	book.Genres = mergeGenres(book.Genres, existing.Genres)
}

func fillCachedBookFlags(book *Book, existing Book, tracks []*resolvedTrack) {
	tagsSet, explicitSet, abridgedSet := false, false, false
	for _, track := range tracks {
		metadata := track.file.metadata
		tagsSet = tagsSet || metadata.TagsSet || len(metadata.Tags) > 0
		explicitSet = explicitSet || metadata.ExplicitSet || metadata.Explicit
		abridgedSet = abridgedSet || metadata.AbridgedSet || metadata.Abridged
	}
	if !tagsSet {
		book.Tags = mergeGenres(book.Tags, existing.Tags)
	}
	if !explicitSet && !book.Explicit {
		book.Explicit = existing.Explicit
	}
	if !abridgedSet && !book.Abridged {
		book.Abridged = existing.Abridged
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func (s *Store) createScanRun(ctx context.Context, run ScanRun) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO scan_runs (id, root_path, status, started_at) VALUES (?, ?, ?, ?)
	`, run.ID, run.RootPath, run.Status, run.StartedAt)
	return err
}

func updateScanRun(ctx context.Context, tx *sql.Tx, run ScanRun) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE scan_runs SET status = ?, files_seen = ?, books_seen = ?, added_tracks = ?,
			updated_tracks = ?, renamed_tracks = ?, unchanged_tracks = ?, missing_tracks = ?,
			missing_books = ?, error = ?, finished_at = ? WHERE id = ?
	`, run.Status, run.FilesSeen, run.BooksSeen, run.AddedTracks, run.UpdatedTracks,
		run.RenamedTracks, run.UnchangedTracks, run.MissingTracks, run.MissingBooks,
		run.Error, run.FinishedAt, run.ID)
	return err
}

func (s *Store) failScanRun(run *ScanRun, cause error) {
	run.Status = scanStatusFailed
	run.Error = cause.Error()
	run.FinishedAt = s.timestamp()
	_, _ = s.db.Exec(`
		UPDATE scan_runs SET status = ?, files_seen = ?, books_seen = ?, error = ?, finished_at = ? WHERE id = ?
	`, run.Status, run.FilesSeen, run.BooksSeen, run.Error, run.FinishedAt, run.ID)
}
