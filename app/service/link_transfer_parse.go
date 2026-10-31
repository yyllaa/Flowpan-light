package service

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"flowpan/app/p115"
)

type LinkTransferShare struct {
	Link        string `json:"link"`
	Code        string `json:"code"`
	ReceiveCode string `json:"receive_code"`
}

type LinkTransferOffline struct {
	Link string `json:"link"`
	Type string `json:"type"`
}

type LinkTransferParsed struct {
	Shares      []LinkTransferShare   `json:"shares"`
	Offline     []LinkTransferOffline `json:"offline"`
	Unsupported []string              `json:"unsupported,omitempty"`
}

var (
	share115LinkRE    = regexp.MustCompile(`https?://(?:115|115cdn|anxia)\.com/s/[A-Za-z0-9]+(?:\?[^ \t\r\n<>"'，,]*)?`)
	sharePasswordRE   = regexp.MustCompile(`(?i)(?:提取码|访问码|授权码|取件码|密码|口令|password|passwd|pwd|pass)\s*[:：]?\s*([A-Za-z0-9]{4,8})`)
	magnetLinkRE      = regexp.MustCompile(`(?i)magnet:\?xt=urn:btih:[0-9A-Za-z]{32,40}[^ \t\r\n<>"'，,]*`)
	ed2kLinkRE        = regexp.MustCompile(`(?i)ed2k://\|file\|[^\r\n<>"']+?\|/`)
	ed2kHashRE        = regexp.MustCompile(`(?i)^[0-9a-f]{32}$`)
	offlineHTTPLinkRE = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^ \t\r\n<>"'，,]+`)
)

func ParseLinkTransferText(text string) LinkTransferParsed {
	text = strings.TrimSpace(text)
	fallbackPassword := ""
	if match := sharePasswordRE.FindStringSubmatch(text); len(match) > 1 {
		fallbackPassword = strings.TrimSpace(match[1])
	}
	seen := map[string]bool{}
	result := LinkTransferParsed{}
	for _, raw := range share115LinkRE.FindAllString(text, -1) {
		share, normalized, ok := parse115Share(raw, fallbackPassword)
		if !ok || seen["share:"+normalized] {
			continue
		}
		seen["share:"+normalized] = true
		result.Shares = append(result.Shares, LinkTransferShare{
			Link:        normalized,
			Code:        share.Code,
			ReceiveCode: share.ReceiveCode,
		})
	}
	addOffline := func(kind string, raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || is115ShareLink(raw) {
			return
		}
		key := kind + ":" + raw
		if seen[key] {
			return
		}
		seen[key] = true
		result.Offline = append(result.Offline, LinkTransferOffline{Link: raw, Type: kind})
	}
	for _, raw := range magnetLinkRE.FindAllString(text, -1) {
		addOffline("magnet", raw)
	}
	for _, raw := range ed2kLinkRE.FindAllString(normalizeED2KSeparators(text), -1) {
		if normalized, ok := normalizeED2KLink(raw); ok {
			addOffline("ed2k", normalized)
		}
	}
	for _, raw := range offlineHTTPLinkRE.FindAllString(text, -1) {
		if is115ShareLink(raw) {
			continue
		}
		addOffline("url", raw)
	}
	return result
}

func normalizeED2KSeparators(text string) string {
	text = strings.ReplaceAll(text, "｜", "|")
	text = strings.ReplaceAll(text, "／", "/")
	return text
}

func normalizeED2KLink(raw string) (string, bool) {
	raw = strings.TrimSpace(normalizeED2KSeparators(raw))
	if raw == "" {
		return "", false
	}
	fields := strings.Split(raw, "|")
	if len(fields) < 6 {
		return "", false
	}
	if !strings.EqualFold(fields[0], "ed2k://") || !strings.EqualFold(fields[1], "file") || fields[len(fields)-1] != "/" {
		return "", false
	}
	name := strings.TrimSpace(fields[2])
	sizeText := strings.TrimSpace(fields[3])
	hash := strings.TrimSpace(fields[4])
	if name == "" || sizeText == "" || hash == "" || !ed2kHashRE.MatchString(hash) {
		return "", false
	}
	if size, err := strconv.ParseInt(sizeText, 10, 64); err != nil || size <= 0 {
		return "", false
	}
	fields[0] = "ed2k://"
	fields[1] = "file"
	fields[2] = name
	fields[3] = sizeText
	fields[4] = strings.ToLower(hash)
	return strings.Join(fields, "|"), true
}

func parse115Share(raw string, fallbackPassword string) (p115.ShareInfo, string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return p115.ShareInfo{}, "", false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "s" {
		return p115.ShareInfo{}, "", false
	}
	code := strings.TrimSpace(parts[1])
	password := firstQueryValue(parsed.Query(), "password", "passwd", "pwd", "pass")
	if password == "" {
		password = strings.TrimSpace(fallbackPassword)
	}
	if code == "" {
		return p115.ShareInfo{}, "", false
	}
	normalized := "https://115.com/s/" + code
	if password != "" {
		normalized += "?password=" + url.QueryEscape(password)
	}
	return p115.ShareInfo{Code: code, ReceiveCode: password}, normalized, true
}

func is115ShareLink(raw string) bool {
	_, _, ok := parse115Share(raw, "")
	return ok
}

func firstQueryValue(values url.Values, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(values.Get(key)); value != "" {
			return value
		}
	}
	return ""
}
