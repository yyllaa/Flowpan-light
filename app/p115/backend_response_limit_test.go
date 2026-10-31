package p115

import (
	"strings"
	"testing"
)

func TestReadP115ResponseBodyLimit(t *testing.T) {
	if _, err := readP115ResponseBody(strings.NewReader("12345"), 4); err == nil {
		t.Fatal("oversized response was accepted")
	}
	got, err := readP115ResponseBody(strings.NewReader("1234"), 4)
	if err != nil || string(got) != "1234" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}
