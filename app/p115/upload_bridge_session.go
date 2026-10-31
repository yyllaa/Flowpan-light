package p115

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

const uploadBridgeSessionTTL = 24 * time.Hour

const (
	uploadBridgeDefaultPartSize int64 = 10 * 1024 * 1024
	uploadBridgeMinPartSize     int64 = 100 * 1024
	uploadBridgeMaxPartSize     int64 = 128 * 1024 * 1024
)

func newUploadBridgeSessionID() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func bridgeSessionExpired(expiresAt, now time.Time) bool {
	return expiresAt.IsZero() || !now.Before(expiresAt)
}

func optionalBridgeStringMatches(incoming, stored string, foldCase bool) bool {
	incoming = strings.TrimSpace(incoming)
	stored = strings.TrimSpace(stored)
	if incoming == "" {
		return true
	}
	if foldCase {
		return strings.EqualFold(incoming, stored)
	}
	return incoming == stored
}

func optionalBridgeInt64Matches(incoming, stored int64) bool {
	return incoming == 0 || incoming == stored
}

func requireBridgeSessionID(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("upload bridge session_id is required; restart upload init")
	}
	return nil
}

func validateBridgePartNumber(total, partSize int64, partNumber int) error {
	if partNumber <= 0 {
		return errors.New("part_number is required")
	}
	if total <= 0 {
		return errors.New("upload file size is required")
	}
	if partSize <= 0 {
		partSize = 10 * 1024 * 1024
	}
	totalParts := (total + partSize - 1) / partSize
	if int64(partNumber) > totalParts {
		return errors.New("part_number exceeds upload file part count")
	}
	return nil
}

func normalizeUploadBridgePartSize(value int64) int64 {
	if value <= 0 {
		return uploadBridgeDefaultPartSize
	}
	if value < uploadBridgeMinPartSize {
		return uploadBridgeMinPartSize
	}
	if value > uploadBridgeMaxPartSize {
		return uploadBridgeMaxPartSize
	}
	return value
}

func validateBridgePartSequence(numbers []int, total, partSize int64) error {
	if total <= 0 {
		return errors.New("upload file size is required")
	}
	if partSize <= 0 {
		partSize = 10 * 1024 * 1024
	}
	expected := (total + partSize - 1) / partSize
	if int64(len(numbers)) != expected {
		return errors.New("upload parts are incomplete")
	}
	for index, number := range numbers {
		if number != index+1 {
			return errors.New("upload parts must be contiguous starting at part 1")
		}
	}
	return nil
}
