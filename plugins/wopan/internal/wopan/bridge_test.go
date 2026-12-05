package wopan

import (
	"errors"
	"testing"
)

func TestParseQuickTransferReceiptAcceptsProviderFlagEncodings(t *testing.T) {
	tests := []struct {
		name string
		flag string
		fid  string
		hit  bool
	}{
		{name: "boolean hit", flag: `true`, fid: "fid-bool", hit: true},
		{name: "numeric hit", flag: `1`, fid: "fid-number", hit: true},
		{name: "string hit", flag: `"1"`, fid: "fid-string", hit: true},
		{name: "boolean miss", flag: `false`},
		{name: "numeric miss", flag: `0`},
		{name: "string miss", flag: `"0"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"meta":{"code":"0000"},"result":{"hasFile":` + tt.flag
			if tt.fid != "" {
				body += `,"fid":"` + tt.fid + `"`
			}
			body += `}}`

			fid, hit, err := parseQuickTransferReceipt([]byte(body))
			if err != nil {
				t.Fatalf("parseQuickTransferReceipt() error = %v", err)
			}
			if fid != tt.fid || hit != tt.hit {
				t.Fatalf("parseQuickTransferReceipt() = (%q, %t), want (%q, %t)", fid, hit, tt.fid, tt.hit)
			}
		})
	}
}

func TestParseQuickTransferReceiptRejectsAmbiguousOrIncompleteReceipts(t *testing.T) {
	for _, body := range []string{
		`{"meta":{"code":"0000"},"result":{"hasFile":true}}`,
		`{"meta":{"code":"0000"},"result":{"hasFile":2,"fid":"fid"}}`,
		`{"meta":{"code":"0000"},"result":{"hasFile":"unknown","fid":"fid"}}`,
		`{"meta":{"code":"0000"},"result":{}}`,
		`not-json`,
	} {
		t.Run(body, func(t *testing.T) {
			_, _, err := parseQuickTransferReceipt([]byte(body))
			if err == nil {
				t.Fatal("expected invalid receipt error")
			}
		})
	}
}

func TestParseQuickTransferReceiptPreservesProviderErrorCode(t *testing.T) {
	_, _, err := parseQuickTransferReceipt([]byte(`{"meta":{"code":"2001"},"result":{"hasFile":false}}`))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "2001" {
		t.Fatalf("expected APIError code 2001, got %v", err)
	}
}
