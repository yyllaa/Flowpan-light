package service

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type StrmURLRewriteResult struct {
	TargetURL  string `json:"target_url"`
	Scanned    int    `json:"scanned"`
	Mismatched int    `json:"mismatched"`
	Updated    int    `json:"updated"`
	Remaining  int    `json:"remaining"`
	Missing    int    `json:"missing"`
	Failed     int    `json:"failed"`
}

func normalizeStrmInternalBaseURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return "", errors.New("STRM 内网播放地址格式无效")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("STRM 内网播放地址仅支持 http 或 https")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", errors.New("STRM 内网播放地址只能填写协议、局域网 IP 和端口")
	}
	ip := net.ParseIP(parsed.Hostname())
	if ip == nil || !ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() {
		return "", errors.New("STRM 内网播放地址必须使用局域网 IP，不能使用外网域名、公网 IP 或 127.0.0.1")
	}
	return (&url.URL{Scheme: parsed.Scheme, Host: parsed.Host}).String(), nil
}

func strmInternalBaseURLForConfig(savedBaseURL, requestBaseURL string) string {
	if request, err := normalizeStrmInternalBaseURL(requestBaseURL); err == nil && request != "" {
		return request
	}
	if saved, err := normalizeStrmInternalBaseURL(savedBaseURL); err == nil && saved != "" {
		return saved
	}
	return ""
}

func resolveStrmInternalBaseURL(savedBaseURL, requestBaseURL string) (string, error) {
	if baseURL := strmInternalBaseURLForConfig(savedBaseURL, requestBaseURL); baseURL != "" {
		return baseURL, nil
	}
	return "", errors.New("STRM 内网播放地址未配置，请先通过局域网 IP 打开 STRM 配置并保存")
}

func (f *Flowpan) InspectStrmInternalURLs(rewrite bool) (StrmURLRewriteResult, error) {
	if !f.strmURLRewriteMu.TryLock() {
		return StrmURLRewriteResult{}, errors.New("STRM 地址检查正在运行")
	}
	defer f.strmURLRewriteMu.Unlock()

	cfg := f.Config()
	baseURL, err := resolveStrmInternalBaseURL(cfg.StrmInternalBaseURL, "")
	if err != nil {
		return StrmURLRewriteResult{}, err
	}
	target, err := url.Parse(baseURL)
	if err != nil {
		return StrmURLRewriteResult{}, err
	}
	sources := []struct {
		dbPath    string
		localPath string
	}{
		{filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath},
	}
	result := StrmURLRewriteResult{TargetURL: baseURL}
	seen := map[string]bool{}
	for _, source := range sources {
		if strings.TrimSpace(source.localPath) == "" {
			continue
		}
		manifest, err := loadStrmManifest(source.dbPath, source.localPath)
		if err != nil {
			return result, err
		}
		for _, relPath := range manifest.Files {
			if !strings.EqualFold(filepath.Ext(relPath), ".strm") {
				continue
			}
			filename, err := manifestFilePath(source.localPath, relPath)
			if err != nil || seen[filename] {
				continue
			}
			seen[filename] = true
			mismatched, updated, err := inspectStrmFileBaseURL(filename, target, rewrite)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					result.Missing++
					f.log("[strm] internal URL check missing path=%s", filename)
					continue
				}
				result.Failed++
				f.log("[strm] internal URL check failed path=%s error=%v", filename, err)
				continue
			}
			result.Scanned++
			if mismatched {
				result.Mismatched++
			}
			if updated {
				result.Updated++
			}
		}
	}
	result.Remaining = result.Mismatched - result.Updated
	return result, nil
}

func inspectStrmFileBaseURL(filename string, target *url.URL, rewrite bool) (bool, bool, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return false, false, err
	}
	raw := string(content)
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || !isFlowpanStrmPath(parsed.Path) {
		return false, false, nil
	}
	if parsed.Scheme == target.Scheme && parsed.Host == target.Host {
		return false, false, nil
	}
	if !rewrite {
		return true, false, nil
	}
	parsed.Scheme = target.Scheme
	parsed.Host = target.Host
	start := strings.Index(raw, trimmed)
	updated := raw[:start] + parsed.String() + raw[start+len(trimmed):]
	info, err := os.Stat(filename)
	if err != nil {
		return true, false, err
	}
	if err := os.WriteFile(filename, []byte(updated), info.Mode().Perm()); err != nil {
		return true, false, err
	}
	return true, true, nil
}

func isFlowpanStrmPath(value string) bool {
	return strings.HasPrefix(value, "/d/") ||
		value == "/api/strm/redirect"
}
