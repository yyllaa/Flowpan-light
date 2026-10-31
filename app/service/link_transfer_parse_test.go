package service

import "testing"

func TestParseLinkTransferTextED2KAllowsSpacesInFileName(t *testing.T) {
	link := "ed2k://|file|玉蒲团之偷情宝鉴（国粤双语中字.28.9G）-Sex and Zen 1991 AUS Blu-ray 1080p AVC DTS-HD MA 5.1.mkv|31076481853|48b436f0fa8393e6613af9069eb01f23|/"

	parsed := ParseLinkTransferText(link)
	if len(parsed.Offline) != 1 {
		t.Fatalf("offline links = %d, want 1: %+v", len(parsed.Offline), parsed.Offline)
	}
	if parsed.Offline[0].Type != "ed2k" || parsed.Offline[0].Link != link {
		t.Fatalf("offline link = %+v, want ed2k %q", parsed.Offline[0], link)
	}
}

func TestParseLinkTransferTextED2KAllowsTraditionalChineseAndParentheses(t *testing.T) {
	link := "ed2k://|file|二龍湖浩哥之亂世豪情 (2017) - SD.AVC.AAC2.0.SDR.mp4|1634718878|69BD52D2E3A2211C8ABC5A9F1F781F92|/"
	want := "ed2k://|file|二龍湖浩哥之亂世豪情 (2017) - SD.AVC.AAC2.0.SDR.mp4|1634718878|69bd52d2e3a2211c8abc5a9f1f781f92|/"

	parsed := ParseLinkTransferText(link)
	if len(parsed.Offline) != 1 {
		t.Fatalf("offline links = %d, want 1: %+v", len(parsed.Offline), parsed.Offline)
	}
	if parsed.Offline[0].Type != "ed2k" || parsed.Offline[0].Link != want {
		t.Fatalf("offline link = %+v, want ed2k %q", parsed.Offline[0], want)
	}
}

func TestParseLinkTransferTextED2KNormalizesUserSampleWithCommandPrefix(t *testing.T) {
	link := "ed2k://|file|二龍湖浩哥之亂世豪情 (2017) - SD.AVC.AAC2.0.SDR.mp4|1634718878|69BD52D2E3A2211C8ABC5A9F1F781F92|/"
	want := "ed2k://|file|二龍湖浩哥之亂世豪情 (2017) - SD.AVC.AAC2.0.SDR.mp4|1634718878|69bd52d2e3a2211c8abc5a9f1f781f92|/"
	text := "离线下载" + link + "这种不能识别"

	parsed := ParseLinkTransferText(text)
	if len(parsed.Offline) != 1 {
		t.Fatalf("offline links = %d, want 1: %+v", len(parsed.Offline), parsed.Offline)
	}
	if parsed.Offline[0].Type != "ed2k" || parsed.Offline[0].Link != want {
		t.Fatalf("offline link = %+v, want ed2k %q", parsed.Offline[0], want)
	}
}

func TestParseLinkTransferTextED2KNormalizesFullWidthSeparators(t *testing.T) {
	text := "ed2k://｜file｜二龍湖浩哥之亂世豪情 (2017) - SD.AVC.AAC2.0.SDR.mp4｜1634718878｜69BD52D2E3A2211C8ABC5A9F1F781F92｜/"
	want := "ed2k://|file|二龍湖浩哥之亂世豪情 (2017) - SD.AVC.AAC2.0.SDR.mp4|1634718878|69bd52d2e3a2211c8abc5a9f1f781f92|/"

	parsed := ParseLinkTransferText(text)
	if len(parsed.Offline) != 1 {
		t.Fatalf("offline links = %d, want 1: %+v", len(parsed.Offline), parsed.Offline)
	}
	if parsed.Offline[0].Type != "ed2k" || parsed.Offline[0].Link != want {
		t.Fatalf("offline link = %+v, want ed2k %q", parsed.Offline[0], want)
	}
}

func TestParseLinkTransferTextED2KDoesNotMergeLinksOnOneLine(t *testing.T) {
	first := "ed2k://|file|Movie One 1991.mkv|123|48b436f0fa8393e6613af9069eb01f23|/"
	second := "ed2k://|file|Movie Two 1992.mkv|456|58b436f0fa8393e6613af9069eb01f24|/"

	parsed := ParseLinkTransferText(first + " " + second)
	if len(parsed.Offline) != 2 {
		t.Fatalf("offline links = %d, want 2: %+v", len(parsed.Offline), parsed.Offline)
	}
	if parsed.Offline[0].Link != first || parsed.Offline[1].Link != second {
		t.Fatalf("offline links = %+v, want %q then %q", parsed.Offline, first, second)
	}
}

func TestParseLinkTransferTextED2KAllowsSurroundingNoise(t *testing.T) {
	link := "ed2k://|file|Sex and Zen 1991 AUS Blu-ray 1080p AVC DTS-HD MA 5.1.mkv|31076481853|48b436f0fa8393e6613af9069eb01f23|/"
	text := "115这种" + link + "不能识别，你看看咋回事加上干扰呢"

	parsed := ParseLinkTransferText(text)
	if len(parsed.Offline) != 1 {
		t.Fatalf("offline links = %d, want 1: %+v", len(parsed.Offline), parsed.Offline)
	}
	if parsed.Offline[0].Type != "ed2k" || parsed.Offline[0].Link != link {
		t.Fatalf("offline link = %+v, want ed2k %q", parsed.Offline[0], link)
	}
}

func TestParseLinkTransferText115ShareExtractsAccessAliases(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{name: "提取码", text: "https://115.com/s/abc123 提取码：a1B2", want: "a1B2"},
		{name: "授权码", text: "https://115.com/s/abc123 授权码 a1B2", want: "a1B2"},
		{name: "取件码", text: "https://115.com/s/abc123 取件码:a1B2", want: "a1B2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed := ParseLinkTransferText(tt.text)
			if len(parsed.Shares) != 1 {
				t.Fatalf("shares = %d, want 1: %+v", len(parsed.Shares), parsed.Shares)
			}
			if parsed.Shares[0].ReceiveCode != tt.want {
				t.Fatalf("receive code = %q, want %q", parsed.Shares[0].ReceiveCode, tt.want)
			}
		})
	}
}
