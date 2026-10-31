package audiobook

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// STRMUserAgent isolates Audiobookshelf's signed URLs from other players.
const STRMUserAgent = "Flowpan-Audiobookshelf/1.0"

const maxSTRMBytes = 16 << 10

func IsSTRM(path string) bool { return strings.EqualFold(filepath.Ext(path), ".strm") }

// ReadSTRM only reads the local pointer, never the remote audio. A pointer must
// contain exactly one HTTP(S) URL. No local paths, playlists or player headers.
func ReadSTRM(reader io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxSTRMBytes+1))
	if err != nil || len(data) > maxSTRMBytes {
		return "", fmt.Errorf("invalid STRM pointer: read failed or exceeds 16 KiB")
	}
	value := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	u, err := url.Parse(value)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("invalid STRM pointer: expected one HTTP(S) URL")
	}
	return u.String(), nil
}

func strmSource(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return ReadSTRM(file)
}
