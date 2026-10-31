package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
)

type HTTPProxyProbeResult struct {
	Scope      string `json:"scope"`
	Target     string `json:"target"`
	Proxy      string `json:"proxy,omitempty"`
	Reachable  bool   `json:"reachable"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
	Message    string `json:"message,omitempty"`
}

type NetworkProbeResult struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Target     string `json:"target"`
	Proxy      string `json:"proxy,omitempty"`
	Reachable  bool   `json:"reachable"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
	Message    string `json:"message,omitempty"`
}

type NetworkProbeSummary struct {
	DurationMS int64                `json:"duration_ms"`
	Results    []NetworkProbeResult `json:"results"`
}

type networkProbeTarget struct {
	Key             string
	Name            string
	Target          string
	FallbackTargets []string
	ProxyRaw        string
	Timeout         time.Duration
	Method          string
}

func newHTTPClientWithOptionalProxy(proxyRaw string, timeout time.Duration) (*http.Client, string, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	proxyRaw = core.NormalizeHTTPProxy(proxyRaw)
	if proxyRaw != "" {
		proxyURL, err := url.Parse(proxyRaw)
		if err != nil || proxyURL.Scheme == "" || proxyURL.Host == "" {
			return nil, proxyRaw, fmt.Errorf("HTTP 代理格式错误")
		}
		switch strings.ToLower(proxyURL.Scheme) {
		case "http", "https":
			transport.Proxy = http.ProxyURL(proxyURL)
		default:
			return nil, proxyRaw, fmt.Errorf("HTTP 代理只支持 http/https")
		}
	}
	return &http.Client{Timeout: timeout, Transport: transport}, proxyRaw, nil
}

func newHTTPClientWithoutProxy(timeout time.Duration) *http.Client {
	client, _, _ := newHTTPClientWithOptionalProxy("", timeout)
	return client
}

func (f *Flowpan) ProbeTMDBHTTPProxy(ctx context.Context, proxyRaw string) (HTTPProxyProbeResult, error) {
	cfg := f.Config()
	domain := strings.Trim(strings.TrimSpace(cfg.OrganizeTMDBDomain), "/")
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://")
	if domain == "" {
		domain = "api.tmdb.org"
	}
	target := "https://" + domain + "/3/configuration"
	result := HTTPProxyProbeResult{Scope: "tmdb", Target: target}
	client, proxy, err := newHTTPClientWithOptionalProxy(proxyRaw, 8*time.Second)
	result.Proxy = proxy
	if err != nil {
		result.Message = err.Error()
		return result, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		result.Message = err.Error()
		return result, err
	}
	start := time.Now()
	resp, err := client.Do(req)
	result.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		result.Message = err.Error()
		return result, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	result.Reachable = true
	result.StatusCode = resp.StatusCode
	result.Message = fmt.Sprintf("HTTP %d", resp.StatusCode)
	return result, nil
}

func (f *Flowpan) ProbeNetworkEnvironment(ctx context.Context) NetworkProbeSummary {
	cfg := f.Config()
	tmdbDomain := strings.Trim(strings.TrimSpace(cfg.OrganizeTMDBDomain), "/")
	tmdbDomain = strings.TrimPrefix(strings.TrimPrefix(tmdbDomain, "https://"), "http://")
	if tmdbDomain == "" {
		tmdbDomain = "api.tmdb.org"
	}
	proxyRaw := cfg.HTTPProxy
	targets := []networkProbeTarget{
		{Key: "baidu", Name: "百度", Target: "http://www.baidu.com/", Timeout: 10 * time.Second, Method: http.MethodHead},
		{Key: "telegram", Name: "TG", Target: "https://api.telegram.org/", ProxyRaw: proxyRaw, Method: http.MethodHead},
		{Key: "google", Name: "谷歌", Target: "https://www.google.com/generate_204", ProxyRaw: proxyRaw, Method: http.MethodHead},
		{Key: "tmdb", Name: "TMDB", Target: "https://" + tmdbDomain + "/3/configuration", ProxyRaw: proxyRaw, Method: http.MethodGet},
		{Key: "wechat", Name: "微信", Target: "https://weixin.qq.com/", Method: http.MethodHead},
	}
	start := time.Now()
	results := make([]NetworkProbeResult, len(targets))
	var wg sync.WaitGroup
	for index, target := range targets {
		wg.Add(1)
		go func(index int, target networkProbeTarget) {
			defer wg.Done()
			results[index] = probeNetworkTarget(ctx, target)
		}(index, target)
	}
	wg.Wait()
	return NetworkProbeSummary{
		DurationMS: time.Since(start).Milliseconds(),
		Results:    results,
	}
}

func probeNetworkTarget(ctx context.Context, target networkProbeTarget) NetworkProbeResult {
	result := NetworkProbeResult{
		Key:    target.Key,
		Name:   target.Name,
		Target: target.Target,
	}
	timeout := target.Timeout
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	client, proxy, err := newHTTPClientWithOptionalProxy(target.ProxyRaw, timeout)
	result.Proxy = proxy
	if err != nil {
		result.Message = err.Error()
		return result
	}
	start := time.Now()
	endpoints := append([]string{target.Target}, target.FallbackTargets...)
	var firstFailure string
	var lastFailure string
	for index, endpoint := range endpoints {
		statusCode, message, err := probeNetworkEndpoint(ctx, client, endpoint, target.Method)
		result.LatencyMS = time.Since(start).Milliseconds()
		if err == nil {
			result.Reachable = true
			result.StatusCode = statusCode
			result.Target = endpoint
			if index > 0 && firstFailure != "" {
				result.Message = fmt.Sprintf("HTTP %d；主链路失败后已兜底：%s", statusCode, trimNetworkProbeMessage(firstFailure, 90))
			} else {
				result.Message = message
			}
			return result
		}
		if firstFailure == "" {
			firstFailure = err.Error()
		}
		lastFailure = err.Error()
		if ctx.Err() != nil {
			break
		}
	}
	if firstFailure != "" && lastFailure != "" && lastFailure != firstFailure {
		result.Message = trimNetworkProbeMessage(firstFailure, 120) + "；兜底失败：" + trimNetworkProbeMessage(lastFailure, 80)
		return result
	}
	result.Message = firstNonEmpty(firstFailure, lastFailure)
	return result
}

func probeNetworkEndpoint(ctx context.Context, client *http.Client, endpoint string, method string) (int, string, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return 0, err.Error(), err
	}
	req.Header.Set("User-Agent", "Flowpan/1.0 NetworkTest")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err.Error(), err
	}
	if method == http.MethodHead && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
		resp.Body.Close()
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return 0, err.Error(), err
		}
		req.Header.Set("User-Agent", "Flowpan/1.0 NetworkTest")
		resp, err = client.Do(req)
		if err != nil {
			return 0, err.Error(), err
		}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode), nil
}

func trimNetworkProbeMessage(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len([]rune(value)) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "..."
}
