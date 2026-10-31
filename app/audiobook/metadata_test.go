package audiobook

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSupportedAudioAndCoverPriority(t *testing.T) {
	for _, extension := range []string{".m4b", ".m4a", ".mp3", ".aac", ".flac", ".wav", ".opus", ".ogg", ".aiff", ".wma", ".mka"} {
		if !isAudioFile("book"+extension) || !isAudioFile("BOOK"+strings.ToUpper(extension)) {
			t.Fatalf("extension %s is not supported", extension)
		}
	}
	if isAudioFile("book.txt") {
		t.Fatal("text should not be included in the audiobook formats")
	}
	paths := []string{
		filepath.Join("book", "00-first.jpg"),
		filepath.Join("book", "Cover.webp"),
		filepath.Join("book", "z.png"),
	}
	if got := chooseCover(paths); got != filepath.Join("book", "Cover.webp") {
		t.Fatalf("cover=%q", got)
	}
	if got := chooseCover(paths[:1]); got != paths[0] {
		t.Fatalf("first image=%q", got)
	}
}

func TestParseProbeOutput(t *testing.T) {
	raw := []byte(`{
		"streams": [
			{"codec_type":"audio","codec_name":"aac","duration":"12.345","tags":{"PERFORMER":"Narrator"},"disposition":{"attached_pic":0}},
			{"codec_type":"video","codec_name":"mjpeg","disposition":{"attached_pic":1}}
		],
		"format": {
			"format_name":"mov,mp4,m4a,3gp,3g2,mj2",
			"duration":"12.345",
			"bit_rate":"128000",
			"tags":{"TITLE":"Chapter", "SUBTITLE":"Part One", "ALBUM":"Book", "ARTIST":"Author", "album_artist":"Writer", "TRACK":"2/10", "DISC":"1/2", "DATE":"2025-03-01", "GENRE":"Fiction; Adventure", "SERIES":"Saga", "SERIES-PART":"2.5", "PUBLISHER":"Flowpan Press", "LANGUAGE":"zh", "ISBN":"9780000000001", "ASIN":"B000TEST"}
		}
	}`)
	metadata, err := parseProbeOutput(raw)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Title != "Chapter" || metadata.Album != "Book" || metadata.Artist != "Author" || metadata.AlbumArtist != "Writer" {
		t.Fatalf("unexpected tags: %+v", metadata)
	}
	if metadata.Narrator != "Narrator" || metadata.TrackNumber != 2 || metadata.DiscNumber != 1 || metadata.Year != 2025 {
		t.Fatalf("unexpected numbers: %+v", metadata)
	}
	if metadata.Subtitle != "Part One" || metadata.Series != "Saga" || metadata.SeriesIndex != 2.5 || metadata.Publisher != "Flowpan Press" || metadata.PublishedYear != 2025 || metadata.Language != "zh" || metadata.ISBN != "9780000000001" || metadata.ASIN != "B000TEST" || len(metadata.Genres) != 2 {
		t.Fatalf("unexpected extended tags: %+v", metadata)
	}
	if metadata.DurationMS != 12345 || metadata.Codec != "aac" || metadata.BitRate != 128000 || !metadata.HasEmbeddedCover {
		t.Fatalf("unexpected probe values: %+v", metadata)
	}
}
