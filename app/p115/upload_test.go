package p115

import "testing"

func TestECDHUploadTokenMatchesP115Cipher(t *testing.T) {
	cases := map[int64]string{
		0:          "HQMOgKF43O7OzaN33hKNAHMAAAAAAAAAjtndz1WuYe1G6hIaHPyBAAEAAAAMfvVI",
		1234567890: "HQMOgKF43O7OzaN33hKNAHMAAADSApZJjtndz1WuYe1G6hIaHPyBAAEAAAAfh3Sy",
	}
	for timestamp, want := range cases {
		if got := ecdhUploadToken(timestamp); got != want {
			t.Fatalf("timestamp=%d token mismatch:\ngot  %s\nwant %s", timestamp, got, want)
		}
	}
}

func TestUploadLZ4BlockDecompressLiteralOnly(t *testing.T) {
	got, err := uploadLZ4BlockDecompress([]byte{0x50, 'h', 'e', 'l', 'l', 'o'}, 32)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestDecryptUploadResponseSupportsPlainJSON(t *testing.T) {
	encrypted, err := uploadAESEncrypt([]byte(`{"status":2,"pick_code":"abc123"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decryptUploadResponse(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"status":2,"pick_code":"abc123"}` {
		t.Fatalf("got %q", got)
	}
}

func TestDecryptUploadResponseSupportsLZ4Blocks(t *testing.T) {
	block := []byte{0x50, 'h', 'e', 'l', 'l', 'o'}
	payload := []byte{byte(len(block)), 0}
	payload = append(payload, block...)
	payload = append(payload, 0, 0)
	encrypted, err := uploadAESEncrypt(payload)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decryptUploadResponse(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestUploadLZ4DecompressAllowsZeroTail(t *testing.T) {
	block := []byte{0x50, 'h', 'e', 'l', 'l', 'o'}
	payload := []byte{byte(len(block)), 0}
	payload = append(payload, block...)
	payload = append(payload, 0)

	got, err := uploadLZ4Decompress(payload)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestUploadPadRoundTrip(t *testing.T) {
	source := []byte("abc")
	if got := string(uploadUnpad(uploadPad(source))); got != "abc" {
		t.Fatalf("got %q", got)
	}
	aligned := []byte("1234567890abcdef")
	if got := string(uploadUnpad(uploadPad(aligned))); got != string(aligned) {
		t.Fatalf("aligned payload changed: %q", got)
	}
}
