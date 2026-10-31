package mediaformat

import (
	"path/filepath"
	"strings"
)

// IsAudio is shared by library scanning and retention of requested media blocks.
// STRM and metadata sidecars are handled by their consumers, not as audio bytes.
func IsAudio(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".aac", ".flac", ".m4a", ".m4b", ".mp3", ".ogg", ".oga", ".opus",
		".wav", ".aiff", ".aif", ".wma", ".mka", ".caf", ".webm",
		".ape", ".alac", ".dsf", ".dff":
		return true
	}
	return false
}
