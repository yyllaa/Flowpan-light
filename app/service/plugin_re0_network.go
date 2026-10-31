package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

func (f *Flowpan) re0HTTPClient() (*http.Client, bool, error) {
	proxy := strings.TrimSpace(f.Config().HTTPProxy)
	f.re0HTTPMu.Lock()
	defer f.re0HTTPMu.Unlock()
	if f.re0HTTP != nil && f.re0HTTPProxy == proxy {
		return f.re0HTTP, proxy != "", nil
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") {
			return nil, true, errors.New("RE0 代理地址无效")
		}
		tr.Proxy = http.ProxyURL(u)
	}
	if f.re0HTTP != nil {
		f.re0HTTP.CloseIdleConnections()
	}
	f.re0HTTPProxy = proxy
	f.re0HTTP = &http.Client{Transport: tr, Timeout: 30 * time.Second}
	return f.re0HTTP, proxy != "", nil
}

type re0RequestError struct {
	path, phase, reason string
	attempts            int
	cause               error
}

func (e *re0RequestError) Error() string {
	return fmt.Sprintf("RE0 %s 请求失败：%s（阶段=%s，尝试=%d）", e.path, e.reason, e.phase, e.attempts)
}
func (e *re0RequestError) Unwrap() error { return e.cause }
func re0NetworkReason(err error) string {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "请求已取消"
	case errors.Is(err, context.DeadlineExceeded):
		return "连接超时"
	case errors.As(err, &dns):
		return "域名解析失败"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "连接提前关闭"
	case errors.As(err, &ne) && ne.Timeout():
		return "连接超时"
	default:
		return "连接失败"
	}
}
func re0NetworkRetryable(err error) bool {
	var ne net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &ne) && (ne.Timeout() || ne.Temporary()))
}

// Only read operations may replay a request after an ambiguous connection loss.
func (f *Flowpan) re0Request(ctx context.Context, path string, body []byte) (*http.Response, []byte, error) {
	client, _, err := f.re0HTTPClient()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	endpoint := re0Broker
	if f.re0Endpoint != "" {
		endpoint = f.re0Endpoint
	}
	attempts := 1
	if path == "/me" || path == "/resources" {
		attempts = 3
	}
	for attempt := 1; attempt <= attempts; attempt++ {
		var phase atomic.Value
		var reused, proxied atomic.Bool
		phase.Store("connect")
		trace := &httptrace.ClientTrace{
			DNSStart:             func(_ httptrace.DNSStartInfo) { phase.Store("dns") },
			ConnectStart:         func(_, _ string) { phase.Store("connect") },
			TLSHandshakeStart:    func() { phase.Store("tls") },
			GotConn:              func(info httptrace.GotConnInfo) { reused.Store(info.Reused); phase.Store("write") },
			WroteRequest:         func(_ httptrace.WroteRequestInfo) { phase.Store("response") },
			GotFirstResponseByte: func() { phase.Store("body") },
		}
		req, e := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, endpoint+path, bytes.NewReader(body))
		if e != nil {
			return nil, nil, errors.New("RE0 请求地址无效")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "auth-admin-hdhive-proxy-python/1.0")
		if tr, ok := client.Transport.(*http.Transport); ok && tr.Proxy != nil {
			p, pe := tr.Proxy(req)
			proxied.Store(pe == nil && p != nil)
		}
		started := time.Now()
		resp, e := client.Do(req)
		var raw []byte
		status := 0
		if e == nil {
			status = resp.StatusCode
			phase.Store("body")
			raw, e = io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
			_ = resp.Body.Close()
			if len(raw) > 4<<20 {
				e = errors.New("RE0 响应过大")
			}
		}
		retry := e != nil && re0NetworkRetryable(e)
		if e == nil {
			retry = status == 429 || status == 500 || status == 502 || status == 503 || status == 504
		}
		result := "ok"
		if e != nil {
			result = "network_error"
		} else if status >= 400 {
			result = "http_error"
		}
		f.log("[plugin][re0][http] path=%s proxy=%t phase=%s status=%d attempt=%d/%d elapsed=%dms reused=%t result=%s", path, proxied.Load(), phase.Load(), status, attempt, attempts, time.Since(started).Milliseconds(), reused.Load(), result)
		if !retry || attempt == attempts || ctx.Err() != nil {
			if e != nil {
				return nil, nil, &re0RequestError{path: path, phase: phase.Load().(string), reason: re0NetworkReason(e), attempts: attempt, cause: e}
			}
			return resp, raw, nil
		}
		timer := time.NewTimer(time.Duration(attempt) * 300 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil, &re0RequestError{path: path, phase: phase.Load().(string), reason: re0NetworkReason(ctx.Err()), attempts: attempt, cause: ctx.Err()}
		case <-timer.C:
		}
	}
	panic("unreachable")
}
