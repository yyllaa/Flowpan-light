package server

import (
	"fmt"
	"io"
	"testing"
)

func TestTelegramPollEOFIsTransient(t *testing.T) {
	if !isTelegramPollTransient(io.EOF) {
		t.Fatal("EOF should be treated as transient")
	}
	if !isTelegramPollTransient(fmt.Errorf("wrapped: %w", io.ErrUnexpectedEOF)) {
		t.Fatal("wrapped unexpected EOF should be treated as transient")
	}
	if isTelegramPollTransient(fmt.Errorf("bad token")) {
		t.Fatal("non-transport failure should not be treated as transient")
	}
}
