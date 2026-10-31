package p115

import (
	"strings"
	"testing"
)

func TestUploadBridgeSessionRejectsTargetMutation(t *testing.T) {
	client := &Client{}
	session, err := client.rememberCookieBridgeSession(CookieUploadBridgeSession{
		Name:      "movie.mkv",
		Size:      10,
		SHA1:      strings.Repeat("A", 40),
		TargetCID: 123,
		Target:    "U_1_123",
	})
	if err != nil {
		t.Fatal(err)
	}
	session.TargetCID = 456
	if _, err := client.loadCookieBridgeSession(session); err == nil {
		t.Fatal("expected target mutation to be rejected")
	}
}

func TestUploadBridgePartValidation(t *testing.T) {
	if err := validateBridgePartNumber(20, 10, 3); err == nil {
		t.Fatal("expected out-of-range part to be rejected")
	}
	if err := validateBridgePartSequence([]int{1, 3}, 30, 10); err == nil {
		t.Fatal("expected non-contiguous parts to be rejected")
	}
	if err := validateBridgePartSequence([]int{1, 2}, 20, 10); err != nil {
		t.Fatal(err)
	}
	if got := normalizeUploadBridgePartSize(256 * 1024 * 1024); got != uploadBridgeMaxPartSize {
		t.Fatalf("part size=%d want=%d", got, uploadBridgeMaxPartSize)
	}
}

func TestCookieUploadPartsRejectDuplicates(t *testing.T) {
	_, err := validateCookieUploadParts([]CookieUploadPart{
		{PartNumber: 1, ETag: "a"},
		{PartNumber: 1, ETag: "b"},
	}, 20, 10)
	if err == nil {
		t.Fatal("expected duplicate part to be rejected")
	}
}

func TestOpenUploadPartsRequireCompleteSequence(t *testing.T) {
	_, err := validateOpenUploadParts([]OpenUploadPart{
		{PartNumber: 1, ETag: "a"},
	}, "upload-id", 20, 10)
	if err == nil {
		t.Fatal("expected incomplete parts to be rejected")
	}
}
