package audiobook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

const bookMetadataFilename = "metadata.json"

type bookMetadataFile struct {
	BookMetadataPatch
	Chapters []chapterMetadata `json:"chapters,omitempty"`
}

type chapterMetadata struct {
	TrackID     string  `json:"track_id,omitempty"`
	RelPath     string  `json:"rel_path"`
	Title       *string `json:"title,omitempty"`
	TrackNumber *int    `json:"track_number,omitempty"`
}

func (metadata *bookMetadataFile) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if series, ok := fields["series"]; ok {
		text := audiobookMetadataSeriesText(series)
		text, index := normalizeAudiobookSeries(text, 0)
		normalized, err := json.Marshal(text)
		if err != nil {
			return err
		}
		fields["series"] = normalized
		if _, exists := fields["series_index"]; !exists && index > 0 {
			fields["series_index"], err = json.Marshal(index)
			if err != nil {
				return err
			}
		}
	}
	normalized, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	type plainBookMetadataFile bookMetadataFile
	var decoded plainBookMetadataFile
	if err := json.Unmarshal(normalized, &decoded); err != nil {
		return err
	}
	*metadata = bookMetadataFile(decoded)
	return nil
}

func audiobookMetadataSeriesText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) == nil {
		parts := make([]string, 0, len(values))
		seen := make(map[string]struct{}, len(values))
		for _, value := range values {
			part := audiobookMetadataSeriesText(value)
			if part == "" {
				continue
			}
			if _, ok := seen[part]; ok {
				continue
			}
			seen[part] = struct{}{}
			parts = append(parts, part)
		}
		return strings.Join(parts, " / ")
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) == nil {
		for _, key := range []string{"name", "title", "value"} {
			if value, ok := object[key]; ok {
				if text := audiobookMetadataSeriesText(value); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func (s *Store) UpdateBookMetadata(ctx context.Context, id string, patch BookMetadataPatch) (Book, bool, error) {
	if err := s.ready(); err != nil {
		return Book{}, false, err
	}
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	book, found, err := s.GetBook(ctx, id)
	if err != nil || !found {
		return book, found, err
	}
	metadata, _, err := readBookMetadataFile(book.Path)
	if err != nil {
		return Book{}, true, err
	}
	if err := applyBookMetadataPatch(&book, metadata.BookMetadataPatch); err != nil {
		return Book{}, true, err
	}
	if err := applyBookMetadataPatch(&book, patch); err != nil {
		return Book{}, true, err
	}
	chapters, err := normalizeChapterMetadata(book.Path, metadata.Chapters)
	if err != nil {
		return Book{}, true, err
	}
	metadata, err = metadataFileFromBook(book, chapters)
	if err != nil {
		return Book{}, true, err
	}
	if err := writeBookMetadataFileAtomic(book.Path, metadata); err != nil {
		return Book{}, true, err
	}
	if err := s.updateBookMetadataIndex(ctx, &book); err != nil {
		return book, true, err
	}
	return book, true, nil
}

func (s *Store) UpdateBookChapters(ctx context.Context, bookID string, items []ChapterUpdate) error {
	if err := s.ready(); err != nil {
		return err
	}
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	book, found, err := s.GetBook(ctx, bookID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("audiobook book %q not found", strings.TrimSpace(bookID))
	}
	metadata, _, err := readBookMetadataFile(book.Path)
	if err != nil {
		return err
	}
	if err := applyBookMetadataPatch(&book, metadata.BookMetadataPatch); err != nil {
		return err
	}
	tracks := make([]Track, 0, len(items))
	titles := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		trackID := strings.TrimSpace(item.TrackID)
		if trackID == "" {
			return fmt.Errorf("chapter track ID is required")
		}
		if _, duplicate := seen[trackID]; duplicate {
			return fmt.Errorf("chapter track %q is duplicated", trackID)
		}
		seen[trackID] = struct{}{}
		title, err := cleanMetadataString("chapter title", item.Title)
		if err != nil {
			return err
		}
		if title == "" {
			return fmt.Errorf("chapter title for track %q is required", trackID)
		}
		if item.TrackNumber != nil && *item.TrackNumber < 0 {
			return fmt.Errorf("chapter track number for %q must not be negative", trackID)
		}
		track, found, err := s.GetTrack(ctx, trackID)
		if err != nil {
			return err
		}
		if !found || track.BookID != book.ID {
			return fmt.Errorf("track %q does not belong to audiobook book %q", trackID, book.ID)
		}
		tracks = append(tracks, track)
		titles = append(titles, title)
	}
	if err := applyChapterMetadataToTracks(book.Path, tracks, metadata.Chapters); err != nil {
		return err
	}
	for index, item := range items {
		tracks[index].Title = titles[index]
		if item.TrackNumber != nil {
			tracks[index].TrackNumber = *item.TrackNumber
		}
	}

	chapters, err := mergeChapterMetadata(book.Path, metadata.Chapters, tracks)
	if err != nil {
		return err
	}
	metadata, err = metadataFileFromBook(book, chapters)
	if err != nil {
		return err
	}
	if err := writeBookMetadataFileAtomic(book.Path, metadata); err != nil {
		return err
	}
	return s.updateChapterIndex(ctx, book.ID, tracks)
}

func readBookMetadataFile(bookPath string) (bookMetadataFile, bool, error) {
	path := filepath.Join(bookPath, bookMetadataFilename)
	imported := false
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		imported = true
		raw, err = os.ReadFile(filepath.Join(bookPath, "cloud-metadata.json"))
		if os.IsNotExist(err) {
			return bookMetadataFile{}, false, nil
		}
	}
	if err != nil {
		return bookMetadataFile{}, false, fmt.Errorf("read audiobook metadata %q: %w", path, err)
	}
	if !utf8.Valid(raw) {
		return bookMetadataFile{}, true, fmt.Errorf("audiobook metadata %q is not valid UTF-8", path)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	var metadata bookMetadataFile
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return bookMetadataFile{}, true, fmt.Errorf("parse audiobook metadata %q: %w", path, err)
	}
	return metadata, !imported, nil
}

func writeBookMetadataFileAtomic(bookPath string, metadata bookMetadataFile) error {
	destination := filepath.Join(bookPath, bookMetadataFilename)
	raw, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return fmt.Errorf("encode audiobook metadata %q: %w", destination, err)
	}
	raw = append(raw, '\n')
	temporary, err := os.CreateTemp(bookPath, ".metadata-*.tmp")
	if err != nil {
		return fmt.Errorf("write audiobook metadata %q: book directory %q is not writable: %w", destination, bookPath, err)
	}
	temporaryPath := temporary.Name()
	removeTemporary := true
	defer func() {
		_ = temporary.Close()
		if removeTemporary {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(0o644); err != nil {
		return fmt.Errorf("prepare audiobook metadata temporary file %q: %w", temporaryPath, err)
	}
	if _, err := temporary.Write(raw); err != nil {
		return fmt.Errorf("write audiobook metadata temporary file %q: %w", temporaryPath, err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("sync audiobook metadata temporary file %q: %w", temporaryPath, err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close audiobook metadata temporary file %q: %w", temporaryPath, err)
	}
	if err := os.Rename(temporaryPath, destination); err != nil {
		return fmt.Errorf("replace audiobook metadata %q: %w", destination, err)
	}
	removeTemporary = false
	return nil
}

func applyBookMetadataPatch(book *Book, patch BookMetadataPatch) error {
	previousSeries := strings.TrimSpace(book.Series)
	if patch.Title != nil {
		book.Title = *patch.Title
	}
	if patch.Subtitle != nil {
		book.Subtitle = *patch.Subtitle
	}
	if patch.Author != nil {
		book.Author = *patch.Author
	}
	if patch.Narrator != nil {
		book.Narrator = *patch.Narrator
	}
	if patch.Series != nil {
		book.Series = *patch.Series
		if patch.SeriesIndex == nil && strings.TrimSpace(book.Series) != previousSeries {
			book.SeriesIndex = 0
		}
	}
	if patch.SeriesIndex != nil {
		book.SeriesIndex = *patch.SeriesIndex
	}
	book.Series, book.SeriesIndex = normalizeAudiobookSeries(book.Series, book.SeriesIndex)
	if book.Series == "" {
		book.SeriesIndex = 0
	}
	if patch.Publisher != nil {
		book.Publisher = *patch.Publisher
	}
	if patch.PublishedYear != nil {
		book.PublishedYear = *patch.PublishedYear
	}
	if patch.Language != nil {
		book.Language = *patch.Language
	}
	if patch.ISBN != nil {
		book.ISBN = *patch.ISBN
	}
	if patch.ASIN != nil {
		book.ASIN = *patch.ASIN
	}
	if patch.Genres != nil {
		book.Genres = append([]string(nil), (*patch.Genres)...)
	}
	if patch.Tags != nil {
		book.Tags = append([]string(nil), (*patch.Tags)...)
	}
	if patch.Explicit != nil {
		book.Explicit = *patch.Explicit
	}
	if patch.Abridged != nil {
		book.Abridged = *patch.Abridged
	}
	if patch.Description != nil {
		book.Description = *patch.Description
	}
	if patch.CoverPath != nil {
		book.CoverPath = *patch.CoverPath
	}
	if patch.Year != nil {
		book.Year = *patch.Year
	}
	return normalizeBookMetadata(book)
}

func normalizeBookMetadata(book *Book) error {
	fields := []struct {
		name  string
		value *string
	}{
		{"title", &book.Title},
		{"subtitle", &book.Subtitle},
		{"author", &book.Author},
		{"narrator", &book.Narrator},
		{"series", &book.Series},
		{"publisher", &book.Publisher},
		{"language", &book.Language},
		{"isbn", &book.ISBN},
		{"asin", &book.ASIN},
		{"description", &book.Description},
	}
	for _, field := range fields {
		value, err := cleanMetadataString(field.name, *field.value)
		if err != nil {
			return err
		}
		*field.value = value
	}
	if book.Title == "" {
		return fmt.Errorf("audiobook title is required")
	}
	if err := validateMetadataYear("year", book.Year); err != nil {
		return err
	}
	if err := validateMetadataYear("published_year", book.PublishedYear); err != nil {
		return err
	}
	if math.IsNaN(book.SeriesIndex) || math.IsInf(book.SeriesIndex, 0) || book.SeriesIndex < 0 {
		return fmt.Errorf("series_index must be a finite non-negative number")
	}
	var err error
	if book.Genres, err = cleanMetadataList("genres", book.Genres); err != nil {
		return err
	}
	if book.Tags, err = cleanMetadataList("tags", book.Tags); err != nil {
		return err
	}
	book.CoverPath, err = resolveBookCoverPath(book.Path, book.CoverPath)
	return err
}

func cleanMetadataString(field, value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("%s is not valid UTF-8", field)
	}
	return strings.TrimSpace(value), nil
}

func cleanMetadataList(field string, values []string) ([]string, error) {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value, err := cleanMetadataString(field, value)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(value)
		if value == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, value)
	}
	return result, nil
}

func validateMetadataYear(field string, year int) error {
	if year < 0 || year > 9999 {
		return fmt.Errorf("%s must be between 0 and 9999", field)
	}
	return nil
}

func resolveBookCoverPath(bookPath, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	bookPath, err := absolutePath(bookPath)
	if err != nil {
		return "", err
	}
	target := filepath.FromSlash(value)
	if !filepath.IsAbs(target) {
		target = filepath.Join(bookPath, target)
	}
	target, err = absolutePath(target)
	if err != nil {
		return "", err
	}
	if samePath(bookPath, target) || !pathWithin(bookPath, target) {
		return "", fmt.Errorf("cover_path %q must stay inside audiobook directory %q", value, bookPath)
	}
	resolvedBook, bookErr := filepath.EvalSymlinks(bookPath)
	resolvedTarget, targetErr := filepath.EvalSymlinks(target)
	if bookErr == nil && targetErr == nil && !pathWithin(resolvedBook, resolvedTarget) {
		return "", fmt.Errorf("cover_path %q resolves outside audiobook directory %q", value, bookPath)
	}
	return target, nil
}

func metadataFileFromBook(book Book, chapters []chapterMetadata) (bookMetadataFile, error) {
	if err := normalizeBookMetadata(&book); err != nil {
		return bookMetadataFile{}, err
	}
	coverPath := ""
	if book.CoverPath != "" {
		relative, err := filepath.Rel(book.Path, book.CoverPath)
		if err != nil || relative == "." || !pathWithin(book.Path, book.CoverPath) {
			return bookMetadataFile{}, fmt.Errorf("cover_path %q must stay inside audiobook directory %q", book.CoverPath, book.Path)
		}
		coverPath = filepath.ToSlash(relative)
	}
	genres := append([]string{}, book.Genres...)
	tags := append([]string{}, book.Tags...)
	return bookMetadataFile{
		BookMetadataPatch: BookMetadataPatch{
			Title: &book.Title, Subtitle: &book.Subtitle, Author: &book.Author, Narrator: &book.Narrator,
			Series: &book.Series, SeriesIndex: &book.SeriesIndex, Publisher: &book.Publisher,
			PublishedYear: &book.PublishedYear, Language: &book.Language, ISBN: &book.ISBN, ASIN: &book.ASIN,
			Genres: &genres, Tags: &tags, Explicit: &book.Explicit, Abridged: &book.Abridged,
			Description: &book.Description, CoverPath: &coverPath, Year: &book.Year,
		},
		Chapters: chapters,
	}, nil
}

func normalizeChapterMetadata(bookPath string, chapters []chapterMetadata) ([]chapterMetadata, error) {
	result := make([]chapterMetadata, 0, len(chapters))
	seenPaths := make(map[string]struct{}, len(chapters))
	seenIDs := make(map[string]struct{}, len(chapters))
	for _, chapter := range chapters {
		trackID, err := cleanMetadataString("chapter track_id", chapter.TrackID)
		if err != nil {
			return nil, err
		}
		// Audiobookshelf stores playback-only chapter timelines here. They do
		// not point to a local audio file and are not part of Flowpan's index.
		if trackID == "" && strings.TrimSpace(chapter.RelPath) == "" {
			continue
		}
		if trackID != "" {
			if _, duplicate := seenIDs[trackID]; duplicate {
				return nil, fmt.Errorf("chapter track_id %q is duplicated", trackID)
			}
			seenIDs[trackID] = struct{}{}
		}
		chapter.TrackID = trackID
		relative, err := normalizeChapterRelPath(bookPath, chapter.RelPath)
		if err != nil {
			return nil, err
		}
		key := chapterPathKey(relative)
		if _, duplicate := seenPaths[key]; duplicate {
			return nil, fmt.Errorf("chapter rel_path %q is duplicated", relative)
		}
		seenPaths[key] = struct{}{}
		chapter.RelPath = relative
		if chapter.Title != nil {
			title, err := cleanMetadataString("chapter title", *chapter.Title)
			if err != nil {
				return nil, err
			}
			if title == "" {
				return nil, fmt.Errorf("chapter title for %q is required", relative)
			}
			chapter.Title = &title
		}
		if chapter.TrackNumber != nil && *chapter.TrackNumber < 0 {
			return nil, fmt.Errorf("chapter track_number for %q must not be negative", relative)
		}
		result = append(result, chapter)
	}
	return result, nil
}

func normalizeChapterRelPath(bookPath, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("chapter rel_path is required")
	}
	relative := filepath.Clean(filepath.FromSlash(value))
	if filepath.IsAbs(relative) {
		return "", fmt.Errorf("chapter rel_path %q must be relative", value)
	}
	target := filepath.Join(bookPath, relative)
	if samePath(bookPath, target) || !pathWithin(bookPath, target) {
		return "", fmt.Errorf("chapter rel_path %q must stay inside audiobook directory %q", value, bookPath)
	}
	relative, err := filepath.Rel(bookPath, target)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relative), nil
}

func chapterPathKey(value string) string {
	value = filepath.ToSlash(filepath.Clean(filepath.FromSlash(value)))
	if runtime.GOOS == "windows" {
		return strings.ToLower(value)
	}
	return value
}

func applyChapterMetadataToTracks(bookPath string, tracks []Track, chapters []chapterMetadata) error {
	chapters, err := normalizeChapterMetadata(bookPath, chapters)
	if err != nil {
		return err
	}
	byID, byPath := chapterMetadataIndexes(chapters)
	for index := range tracks {
		chapterIndex, found := byID[tracks[index].ID]
		if !found {
			relative, err := filepath.Rel(bookPath, tracks[index].Path)
			if err != nil {
				return err
			}
			chapterIndex, found = byPath[chapterPathKey(relative)]
		}
		if !found {
			continue
		}
		chapter := chapters[chapterIndex]
		if chapter.Title != nil {
			tracks[index].Title = *chapter.Title
		}
		if chapter.TrackNumber != nil {
			tracks[index].TrackNumber = *chapter.TrackNumber
		}
	}
	return nil
}

func applyChapterMetadataToScanned(bookPath string, tracks []*resolvedTrack, chapters []chapterMetadata) ([]chapterMetadata, bool, error) {
	chapters, err := normalizeChapterMetadata(bookPath, chapters)
	if err != nil {
		return nil, false, err
	}
	byID, byPath := chapterMetadataIndexes(chapters)
	matches := make([]int, len(tracks))
	for index := range matches {
		matches[index] = -1
	}
	used := make(map[int]struct{}, len(tracks))
	// Claim stable IDs first so a stale path cannot steal another track's metadata.
	for index, track := range tracks {
		if chapterIndex, found := byID[track.id]; found {
			matches[index] = chapterIndex
			used[chapterIndex] = struct{}{}
		}
	}
	for index, track := range tracks {
		if matches[index] >= 0 {
			continue
		}
		relative, err := filepath.Rel(bookPath, track.file.path)
		if err != nil {
			return nil, false, err
		}
		chapterIndex, found := byPath[chapterPathKey(relative)]
		if found {
			_, claimed := used[chapterIndex]
			found = !claimed
		}
		if !found && track.existing != nil {
			oldRelative, relErr := filepath.Rel(bookPath, track.existing.Path)
			if relErr == nil {
				chapterIndex, found = byPath[chapterPathKey(oldRelative)]
				if found {
					_, claimed := used[chapterIndex]
					found = !claimed
				}
			}
		}
		if found {
			matches[index] = chapterIndex
			used[chapterIndex] = struct{}{}
		}
	}

	changed := false
	for index, track := range tracks {
		chapterIndex := matches[index]
		if chapterIndex < 0 {
			continue
		}
		chapter := chapters[chapterIndex]
		if chapter.Title != nil {
			track.file.metadata.Title = *chapter.Title
		}
		if chapter.TrackNumber != nil {
			track.file.metadata.TrackNumber = *chapter.TrackNumber
		}
		relative, err := filepath.Rel(bookPath, track.file.path)
		if err != nil {
			return nil, false, err
		}
		relative, err = normalizeChapterRelPath(bookPath, relative)
		if err != nil {
			return nil, false, err
		}
		chapterChanged := false
		if chapter.TrackID != track.id {
			chapter.TrackID = track.id
			chapterChanged = true
		}
		newPathKey := chapterPathKey(relative)
		if chapterPathKey(chapter.RelPath) != newPathKey {
			owner, occupied := byPath[newPathKey]
			// The ID remains sufficient when moving the path would create a duplicate.
			if !occupied || owner == chapterIndex {
				chapter.RelPath = relative
				chapterChanged = true
			}
		}
		if chapterChanged {
			chapters[chapterIndex] = chapter
			changed = true
		}
	}
	return chapters, changed, nil
}

func chapterMetadataIndexes(chapters []chapterMetadata) (map[string]int, map[string]int) {
	byID := make(map[string]int, len(chapters))
	byPath := make(map[string]int, len(chapters))
	for index, chapter := range chapters {
		if chapter.TrackID != "" {
			byID[chapter.TrackID] = index
		}
		byPath[chapterPathKey(chapter.RelPath)] = index
	}
	return byID, byPath
}

func mergeChapterMetadata(bookPath string, chapters []chapterMetadata, tracks []Track) ([]chapterMetadata, error) {
	chapters, err := normalizeChapterMetadata(bookPath, chapters)
	if err != nil {
		return nil, err
	}
	byID, byPath := chapterMetadataIndexes(chapters)
	for _, track := range tracks {
		relative, err := filepath.Rel(bookPath, track.Path)
		if err != nil {
			return nil, err
		}
		relative, err = normalizeChapterRelPath(bookPath, relative)
		if err != nil {
			return nil, err
		}
		title, number := track.Title, track.TrackNumber
		chapter := chapterMetadata{TrackID: track.ID, RelPath: relative, Title: &title, TrackNumber: &number}
		index, found := byID[track.ID]
		if !found {
			index, found = byPath[chapterPathKey(relative)]
		}
		if found {
			old := chapters[index]
			delete(byID, old.TrackID)
			delete(byPath, chapterPathKey(old.RelPath))
			chapters[index] = chapter
		} else {
			index = len(chapters)
			chapters = append(chapters, chapter)
		}
		byID[track.ID] = index
		byPath[chapterPathKey(relative)] = index
	}
	return normalizeChapterMetadata(bookPath, chapters)
}

func (s *Store) updateBookMetadataIndex(ctx context.Context, book *Book) error {
	genres, err := json.Marshal(book.Genres)
	if err != nil {
		return err
	}
	tags, err := json.Marshal(book.Tags)
	if err != nil {
		return err
	}
	book.UpdatedAt = s.timestamp()
	result, err := s.db.ExecContext(ctx, `
		UPDATE books SET title = ?, subtitle = ?, author = ?, narrator = ?, series = ?, series_index = ?,
			publisher = ?, published_year = ?, language = ?, isbn = ?, asin = ?, genres = ?, tags = ?,
			explicit = ?, abridged = ?, description = ?, cover_path = ?, year = ?, updated_at = ?
		WHERE id = ? AND deleted_at = ''
	`, book.Title, book.Subtitle, book.Author, book.Narrator, book.Series, book.SeriesIndex,
		book.Publisher, book.PublishedYear, book.Language, book.ISBN, book.ASIN, string(genres), string(tags),
		book.Explicit, book.Abridged, book.Description, book.CoverPath, book.Year, book.UpdatedAt, book.ID)
	if err != nil {
		return fmt.Errorf("update audiobook metadata index: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return fmt.Errorf("audiobook book %q disappeared while updating metadata index", book.ID)
	}
	return nil
}

func (s *Store) updateChapterIndex(ctx context.Context, bookID string, tracks []Track) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	for _, track := range tracks {
		result, err := tx.ExecContext(ctx, `
			UPDATE tracks SET title = ?, track_number = ?, updated_at = ?
			WHERE id = ? AND book_id = ? AND deleted_at = ''
		`, track.Title, track.TrackNumber, now, track.ID, bookID)
		if err != nil {
			return fmt.Errorf("update audiobook chapter index: %w", err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if updated != 1 {
			return fmt.Errorf("audiobook track %q disappeared while updating chapter index", track.ID)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE books SET updated_at = ? WHERE id = ? AND deleted_at = ''", now, bookID); err != nil {
		return err
	}
	return tx.Commit()
}
