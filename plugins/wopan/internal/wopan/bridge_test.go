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

func TestParseQuickTransferReceiptAcceptsWCFileID(t *testing.T) {
	wire := `{"meta":{"code":"0000"},"result":{"hasFile":1,"wcFileId":"wc-file"}}`
	fid, hit, err := parseQuickTransferReceipt([]byte(wire))
	if err != nil || !hit || fid != "wc-file" {
		t.Fatalf("parseQuickTransferReceipt() = (%q, %t, %v)", fid, hit, err)
	}
}

func TestParseQuickTransferReceiptPreservesProviderErrorCode(t *testing.T) {
	for _, test := range []struct {
		name, wire, code, desc string
	}{
		{"quota with flag", `{"meta":{"code":"2001"},"result":{"hasFile":false}}`, "2001", "云盘容量不足"},
		{"quota without result", `{"meta":{"code":"2001"}}`, "2001", "云盘容量不足"},
		{"provider error with scalar result", `{"meta":{"code":"9999"},"result":false}`, "9999", "秒传请求未成功"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := parseQuickTransferReceipt([]byte(test.wire))
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Code != test.code || apiErr.Desc != test.desc {
				t.Fatalf("expected APIError code %s and description %q, got %v", test.code, test.desc, err)
			}
		})
	}
}
