package pluginstorage

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"flowpan/app/storage"
)

// This is a compatibility reader for the persisted v1 wire format. Keep its
// parent encoding and part size here, out of the generic transfer worker.
const quickRootV1 = "wopan:root"

func quickParentMatches(ref, id string) bool {
	if ref == quickRootV1 {
		return id == "0"
	}
	if !strings.HasPrefix(ref, "wo1:") || len(ref) > 16384 || id == "" || id == "0" {
		return false
	}
	var dir struct {
		ID  string `json:"i"`
		Dir bool   `json:"d"`
	}
	data, err := base64.RawURLEncoding.DecodeString(ref[4:])
	return err == nil && json.Unmarshal(data, &dir) == nil && dir.Dir && dir.ID == id
}

// QuickCheckpointBoundTo verifies the runtime identity and local path before
// discarding an old upload session. The relay separately rehashes the payload.
func QuickCheckpointBoundTo(cp *storage.Checkpoint, src storage.Source, path string) bool {
	if cp == nil || cp.SourceID != src.ID || cp.Revision != src.Revision ||
		src.RootID != quickRootV1 || src.Provider+":root" != src.RootID {
		return false
	}
	abs, err := filepath.Abs(path)
	var binding uploadCheckpoint
	return err == nil && json.Unmarshal(cp.Data, &binding) == nil && binding.Path == abs
}

// IsQuickCheckpoint recognizes only a metadata-only pre-quick snapshot.
func IsQuickCheckpoint(cp *storage.Checkpoint, name string, size int64, hashes []storage.Hash) bool {
	return isUnconfirmedCheckpoint(cp, name, size, hashes, false)
}

// IsUnconfirmedPartCheckpoint recognizes an outstanding multipart request,
// including a last part which may already have committed remotely. It only
// permits offering a user-confirmed destination check, never replaying a part.
func IsUnconfirmedPartCheckpoint(cp *storage.Checkpoint, name string, size int64, hashes []storage.Hash) bool {
	return isUnconfirmedCheckpoint(cp, name, size, hashes, true)
}

func isUnconfirmedCheckpoint(cp *storage.Checkpoint, name string, size int64, hashes []storage.Hash, part bool) bool {
	if cp == nil || cp.VerifyOnly || size <= 0 || name == "" {
		return false
	}
	var binding uploadCheckpoint
	outer := json.NewDecoder(bytes.NewReader(cp.Data))
	outer.DisallowUnknownFields()
	if !json.Valid(cp.Data) || outer.Decode(&binding) != nil || binding.Version != 1 || binding.Options != "" ||
		binding.Name != name || binding.Size != size || binding.Path == "" {
		return false
	}
	type snapshot struct {
		Phase, ID, Batch, Parent, Name, SHA256 string
		Size, Total                            int64
		Part                                   *int64
		ChunkSize                              int64 `json:"chunk_size,omitempty"`
	}
	// A receipt (even an empty fid), unknown field, or part metadata on a
	// quick checkpoint is not a recognized pre-receipt state.
	decoder := json.NewDecoder(bytes.NewReader(binding.Provider))
	decoder.DisallowUnknownFields()
	var state snapshot
	if part {
		var v struct {
			snapshot
			Info, Access string
		}
		if decoder.Decode(&v) != nil || v.Phase != "part" || v.Part == nil || *v.Part < 1 || *v.Part > v.Total ||
			len(strings.TrimSpace(v.Access)) < 16 || !validPartMetadata(v.ID, v.Batch, v.Info) {
			return false
		}
		state = v.snapshot
	} else if decoder.Decode(&state) != nil || state.Phase != "quick" || state.Part == nil || *state.Part != 0 {
		return false
	}
	partSize := state.ChunkSize
	if partSize == 0 {
		currentTotal := (size-1)/(8<<20) + 1
		legacyTotal := (size-1)/(16<<20) + 1
		switch {
		case state.Total == currentTotal:
			partSize = 8 << 20
		case state.Total == legacyTotal:
			partSize = 16 << 20
		default:
			return false
		}
	}
	if (partSize != 8<<20 && partSize != 16<<20) || state.ID == "" || state.Batch == "" || !quickParentMatches(cp.ParentID, state.Parent) ||
		state.Name != name || state.Size != size || state.Total != (size-1)/partSize+1 || len(state.SHA256) != 64 {
		return false
	}
	if _, err := hex.DecodeString(state.SHA256); err != nil {
		return false
	}
	matched := false
	for _, h := range hashes {
		if strings.EqualFold(h.Algorithm, "sha256") {
			if !strings.EqualFold(h.Value, state.SHA256) {
				return false
			}
			matched = true
		}
	}
	return matched
}

// Validate the v1 on-disk shape without using the old session or its token.
func validPartMetadata(id, batch, info string) bool {
	millis, nonce, ok := strings.Cut(id, "_")
	if !ok || len(millis) != 13 || strings.Trim(millis, "0123456789") != "" || len(nonce) != 32 {
		return false
	}
	if _, err := hex.DecodeString(nonce); err != nil {
		return false
	}
	if _, err := time.Parse("20060102150405", batch); err != nil {
		return false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(info)
	return err == nil && len(raw) > 0 && len(raw)%16 == 0
}
