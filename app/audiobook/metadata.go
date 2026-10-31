package audiobook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"flowpan/app/mediaformat"
)

const fingerprintChunkSize = int64(64 << 10)

var imageExtensions = map[string]struct{}{
	".avif": {},
	".bmp":  {},
	".gif":  {},
	".jpeg": {},
	".jpg":  {},
	".png":  {},
	".webp": {},
}

type fileMetadata struct {
	MediaMIME        string
	SourceSize       int64
	Title            string
	Subtitle         string
	Album            string
	Artist           string
	AlbumArtist      string
	Narrator         string
	Genre            string
	Genres           []string
	Series           string
	SeriesIndex      float64
	Publisher        string
	PublishedYear    int
	Language         string
	ISBN             string
	ASIN             string
	Description      string
	Tags             []string
	Explicit         bool
	ExplicitSet      bool
	Abridged         bool
	AbridgedSet      bool
	TagsSet          bool
	Year             int
	DiscNumber       int
	TrackNumber      int
	DurationMS       int64
	Codec            string
	BitRate          int64
	HasEmbeddedCover bool
}

type metadataProbe func(context.Context, string, string) (fileMetadata, error)

type ffprobeOutput struct {
	Streams []struct {
		CodecType   string            `json:"codec_type"`
		CodecName   string            `json:"codec_name"`
		Duration    string            `json:"duration"`
		Tags        map[string]string `json:"tags"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
	Format struct {
		Size       string            `json:"size"`
		FormatName string            `json:"format_name"`
		Duration   string            `json:"duration"`
		BitRate    string            `json:"bit_rate"`
		Tags       map[string]string `json:"tags"`
	} `json:"format"`
}

func isAudioFile(path string) bool {
	return IsSTRM(path) || mediaformat.IsAudio(path)
}

func isImageFile(path string) bool {
	_, ok := imageExtensions[strings.ToLower(filepath.Ext(path))]
	return ok
}

func fallbackMetadata(path string) fileMetadata {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return fileMetadata{
		Title:       strings.TrimSpace(name),
		DiscNumber:  discNumberFromDirectory(filepath.Base(filepath.Dir(path))),
		TrackNumber: leadingNumber(name),
	}
}

func mergeMetadata(fallback, probed fileMetadata) fileMetadata {
	if probed.Title == "" {
		probed.Title = fallback.Title
	}
	if probed.DiscNumber == 0 {
		probed.DiscNumber = fallback.DiscNumber
	}
	if probed.TrackNumber == 0 {
		probed.TrackNumber = fallback.TrackNumber
	}
	return probed
}

func probeMetadata(ctx context.Context, ffprobePath, path string) (fileMetadata, error) {
	remote := IsSTRM(path)
	input := path
	if remote {
		var err error
		input, err = strmSource(path)
		if err != nil {
			return fileMetadata{}, err
		}
	}
	return probeAudioInput(ctx, ffprobePath, input, remote)
}

func probeAudioInput(ctx context.Context, ffprobePath, path string, remote bool) (fileMetadata, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	input := path
	args := []string{}
	if remote {
		args = append(args, "-user_agent", STRMUserAgent, "-http_proxy", "", "-rw_timeout", "15000000", "-protocol_whitelist", "http,https,tcp,tls,crypto", "-probesize", "2097152", "-analyzeduration", "5000000")
	}
	args = append(args,
		"-v", "error",
		"-show_entries", "format=format_name,duration,bit_rate,size:format_tags:stream=codec_type,codec_name,duration:stream_tags:stream_disposition=attached_pic",
		"-of", "json",
		input,
	)
	output, err := exec.CommandContext(probeCtx, ffprobePath, args...).CombinedOutput()
	if err != nil {
		if remote {
			return fileMetadata{}, fmt.Errorf("ffprobe %s: audio source probe failed", filepath.Base(path))
		}
		return fileMetadata{}, fmt.Errorf("ffprobe %s: %w: %s", filepath.Base(path), err, strings.TrimSpace(string(output)))
	}
	return parseProbeOutput(output)
}

func parseProbeOutput(raw []byte) (fileMetadata, error) {
	var output ffprobeOutput
	if err := json.Unmarshal(raw, &output); err != nil {
		return fileMetadata{}, err
	}
	tags := make(map[string]string)
	for _, stream := range output.Streams {
		if strings.EqualFold(stream.CodecType, "audio") {
			copyTags(tags, stream.Tags)
			break
		}
	}
	copyTags(tags, output.Format.Tags)
	tagValues, tagsSet := firstTagWithPresence(tags, "tags", "keywords", "keyword")
	explicitValue, explicitSet := firstTagWithPresence(tags, "explicit", "adult", "adult_content", "content_rating")
	abridgedValue, abridgedSet := firstTagWithPresence(tags, "abridged")
	unabridgedValue, unabridgedSet := firstTagWithPresence(tags, "unabridged")
	metadata := fileMetadata{
		Title:         firstTag(tags, "title"),
		Subtitle:      firstTag(tags, "subtitle"),
		Album:         firstTag(tags, "album"),
		Artist:        firstTag(tags, "artist", "author"),
		AlbumArtist:   firstTag(tags, "album_artist", "album artist", "albumartist"),
		Narrator:      firstTag(tags, "narrator", "performer"),
		Genre:         firstTag(tags, "genre"),
		Genres:        splitGenres(firstTag(tags, "genre")),
		Series:        firstTag(tags, "series", "series_name"),
		SeriesIndex:   tagFloat(firstTag(tags, "series-part", "series_part", "seriesindex", "series_index")),
		Publisher:     firstTag(tags, "publisher", "organization"),
		Language:      firstTag(tags, "language"),
		ISBN:          firstTag(tags, "isbn"),
		ASIN:          firstTag(tags, "asin"),
		Description:   firstTag(tags, "description", "comment"),
		Tags:          splitGenres(tagValues),
		Explicit:      tagBool(explicitValue),
		ExplicitSet:   explicitSet,
		Abridged:      tagBool(abridgedValue),
		AbridgedSet:   abridgedSet,
		TagsSet:       tagsSet,
		Year:          tagYear(firstTag(tags, "date", "year")),
		PublishedYear: tagYear(firstTag(tags, "originaldate", "original_date", "date", "year")),
		DiscNumber:    tagNumber(firstTag(tags, "disc", "discnumber", "disc_number")),
		TrackNumber:   tagNumber(firstTag(tags, "track", "tracknumber", "track_number")),
		DurationMS:    durationMilliseconds(output.Format.Duration),
		BitRate:       parseInt64(output.Format.BitRate),
	}
	if unabridgedSet && tagBool(unabridgedValue) {
		metadata.Abridged = false
		metadata.AbridgedSet = true
	}
	for _, stream := range output.Streams {
		if stream.Disposition.AttachedPic == 1 {
			metadata.HasEmbeddedCover = true
		}
		if metadata.Codec == "" && strings.EqualFold(stream.CodecType, "audio") {
			metadata.Codec = strings.TrimSpace(stream.CodecName)
			if metadata.DurationMS == 0 {
				metadata.DurationMS = durationMilliseconds(stream.Duration)
			}
		}
	}
	metadata.SourceSize = parseInt64(output.Format.Size)
	metadata.MediaMIME = audioFormatMIME(output.Format.FormatName)
	return metadata, nil
}

func copyTags(target, source map[string]string) {
	for key, value := range source {
		target[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
	}
}

func firstTag(tags map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(tags[key]); value != "" {
			return value
		}
	}
	return ""
}

func firstTagWithPresence(tags map[string]string, keys ...string) (string, bool) {
	for _, key := range keys {
		value, ok := tags[key]
		if !ok {
			continue
		}
		return strings.TrimSpace(value), true
	}
	return "", false
}

func tagBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "y", "on", "explicit", "adult", "abridged":
		return true
	default:
		return false
	}
}

func tagNumber(value string) int {
	value = strings.TrimSpace(strings.SplitN(value, "/", 2)[0])
	number, _ := strconv.Atoi(value)
	if number < 0 {
		return 0
	}
	return number
}

func tagFloat(value string) float64 {
	value = strings.TrimSpace(strings.SplitN(value, "/", 2)[0])
	number, _ := strconv.ParseFloat(value, 64)
	if number < 0 {
		return 0
	}
	return number
}

func splitGenres(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == '/' || r == ',' })
	genres := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		key := strings.ToLower(part)
		if part == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		genres = append(genres, part)
	}
	return genres
}

func tagYear(value string) int {
	value = strings.TrimSpace(value)
	if len(value) >= 4 {
		value = value[:4]
	}
	year, _ := strconv.Atoi(value)
	if year < 0 {
		return 0
	}
	return year
}

func durationMilliseconds(value string) int64 {
	seconds, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if seconds <= 0 {
		return 0
	}
	return int64(math.Round(seconds * 1000))
}

func parseInt64(value string) int64 {
	number, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if number < 0 {
		return 0
	}
	return number
}

func leadingNumber(value string) int {
	value = strings.TrimSpace(value)
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	number, _ := strconv.Atoi(value[:end])
	return number
}

func discNumberFromDirectory(name string) int {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{"disc", "disk", "cd"} {
		if strings.HasPrefix(name, prefix) {
			rest := strings.TrimLeft(strings.TrimPrefix(name, prefix), " ._-#")
			return leadingNumber(rest)
		}
	}
	return 0
}

func bookDirectory(root, audioPath string) string {
	directory := filepath.Dir(audioPath)
	if discNumberFromDirectory(filepath.Base(directory)) == 0 {
		return directory
	}
	parent := filepath.Dir(directory)
	if pathWithin(root, parent) {
		return parent
	}
	return directory
}

func pathWithin(root, target string) bool {
	relative, err := filepath.Rel(root, target)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func chooseCover(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	sort.Slice(paths, func(i, j int) bool {
		left := strings.ToLower(filepath.ToSlash(paths[i]))
		right := strings.ToLower(filepath.ToSlash(paths[j]))
		if left == right {
			return paths[i] < paths[j]
		}
		return left < right
	})
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if strings.EqualFold(name, "cover") {
			return path
		}
	}
	return paths[0]
}

func fingerprintFile(path string, size int64) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	_, _ = hash.Write([]byte("flowpan-audiobook-v1\x00head\x00"))
	headLength := min(size, fingerprintChunkSize)
	if _, err := io.CopyN(hash, io.NewSectionReader(file, 0, headLength), headLength); err != nil {
		return "", err
	}
	if size > headLength {
		tailOffset := max(headLength, size-fingerprintChunkSize)
		tailLength := size - tailOffset
		_, _ = hash.Write([]byte("\x00tail\x00"))
		if _, err := io.CopyN(hash, io.NewSectionReader(file, tailOffset, tailLength), tailLength); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func audioFormatMIME(format string) string {
	switch strings.Split(format, ",")[0] {
	case "mp3", "mp2":
		return "audio/mpeg"
	case "aac":
		return "audio/aac"
	case "mov", "mp4", "m4a":
		return "audio/mp4"
	case "flac":
		return "audio/flac"
	case "ogg":
		return "audio/ogg"
	case "wav":
		return "audio/wav"
	case "matroska", "webm":
		return "audio/webm"
	}
	return ""
}
