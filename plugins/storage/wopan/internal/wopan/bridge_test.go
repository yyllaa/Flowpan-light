package wopan

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestUploadInfoMatchesDesktopUpload2CContract(t *testing.T) {
	const token = "0123456789abcdef"
	c := New(Config{AccessToken: token})
	enc, err := c.UploadInfo("测试.mkv", "0", "20261225120000", 123)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := aesDecrypt(enc, token)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(plain, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"spaceType": SpacePersonal, "directoryId": "0", "batchNo": "20261225120000", "fileName": "测试.mkv", "fileSize": float64(123), "fileType": "2"}
	if len(got) != len(want) {
		t.Fatalf("upload metadata fields=%v, want exactly %v", got, want)
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("upload metadata %s=%v, want %v", key, got[key], value)
		}
	}
}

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

func TestQuickDeclinedRequiresUnambiguous1009(t *testing.T) {
	for _, tc := range []struct {
		wire     string
		declined bool
	}{
		{`{"meta":{"code":"1009"}}`, true},
		{`{"meta":{"code":"1009","message":"private"},"result":null}`, true},
		{`{"meta":{"code":"1009"},"result":false}`, true},
		{`{"meta":{"code":"1009"},"result":0}`, true},
		{`{"meta":{"code":"1009"},"result":{}}`, true},
		{`{"meta":{"code":"1009"},"result":{"hasFile":0,"fid":""}}`, true},
		{`{"meta":{"code":"1009"},"result":{"hasFile":"false","fileId":null,"wcFileId":""}}`, true},
		{`{"meta":{"code":"1009"},"result":{"hasFile":true}}`, false},
		{`{"meta":{"code":"1009"},"result":{"hasFile":null}}`, false},
		{`{"meta":{"code":"1009"},"result":{"hasFile":false,"fid":"f"}}`, false},
		{`{"meta":{"code":"1009"},"result":{"fileId":"f"}}`, false},
		{`{"meta":{"code":"1009"},"result":{"wcFileId":"f"}}`, false},
		{`{"meta":{"code":"1009"},"result":{"success":true}}`, false},
		{`{"meta":{"code":"1009","success":true}}`, false},
		{`{"meta":{"code":"1009"},"fid":"f"}`, false},
		{`{"meta":{"code":"1009"},"result":{"other":null}}`, false},
		{`{"meta":{"code":"1009"},"result":"unknown"}`, false},
		{`{"meta":{"code":"1009"},"result":[]}`, false},
	} {
		fid, hit, err := parseQuickTransferReceipt([]byte(tc.wire))
		var apiErr *APIError
		if fid != "" || hit || !errors.As(err, &apiErr) || apiErr.Code != "1009" || errors.Is(err, ErrQuickDeclined) != tc.declined {
			t.Errorf("%s: fid=%q hit=%v error=%v declined=%v", tc.wire, fid, hit, err, errors.Is(err, ErrQuickDeclined))
		}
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
			if !errors.As(err, &apiErr) || apiErr.Code != test.code || apiErr.Desc != test.desc || errors.Is(err, ErrQuickDeclined) {
				t.Fatalf("expected APIError code %s and description %q, got %v", test.code, test.desc, err)
			}
		})
	}
}
