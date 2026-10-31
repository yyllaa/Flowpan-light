// Package fntv adapts the native fnOS video playback API to Flowpan STRM links.
package fntv

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const playPrefix = "/_flowpan/fntv/play/"
const maxResponseBytes = 4 << 20
const maxTickets = 4096
const ticketTTL = 6 * time.Hour

type Config struct {
	TargetURL string
	Logf      func(string, ...any)
}

type ticket struct {
	pickcode string
	scope    string
	expires  time.Time
}

type originKey struct{}

type Proxy struct {
	logf    func(string, ...any)
	proxy   *httputil.ReverseProxy
	resolve func(context.Context, string, string) (string, error)
	scope   func() string
	mu      sync.Mutex
	tickets map[string]ticket
}

func NewProxy(cfg Config, resolve func(context.Context, string, string) (string, error), scope func() string) (*Proxy, error) {
	u, err := url.Parse(cfg.TargetURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("飞牛地址应为 HTTP 或 HTTPS 服务地址，不带路径和账号")
	}
	if resolve == nil || scope == nil {
		return nil, errors.New("飞牛播放解析器未配置")
	}
	p := &Proxy{logf: cfg.Logf, resolve: resolve, scope: scope, tickets: make(map[string]ticket)}
	p.proxy = httputil.NewSingleHostReverseProxy(u)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // A LAN media server must not use the global HTTP proxy.
	transport.ResponseHeaderTimeout = 30 * time.Second
	p.proxy.Transport = transport
	director := p.proxy.Director
	p.proxy.Director = func(r *http.Request) {
		director(r)
		r.Host = u.Host
		if r.URL.Path == "/v/api/v1/stream" {
			r.Header.Set("Accept-Encoding", "identity")
		}
	}
	p.proxy.ModifyResponse = p.modifyResponse
	p.proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		p.log("[fntv][upstream] failed method=%s endpoint=upstream error_type=%T", r.Method, err)
		http.Error(w, "飞牛影视服务连接失败", http.StatusBadGateway)
	}
	return p, nil
}

func (p *Proxy) log(format string, args ...any) {
	if p.logf != nil {
		p.logf(format, args...)
	}
}

// Quote and bound client-controlled fields; never log signed URLs or tickets.
func logField(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, value)
	runes := []rune(value)
	if len(runes) > 160 {
		value = string(runes[:160]) + "..."
	}
	return strconv.Quote(value)
}

func (p *Proxy) Close() {
	p.proxy.Transport.(*http.Transport).CloseIdleConnections()
	p.mu.Lock()
	clear(p.tickets)
	p.mu.Unlock()
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/_flowpan/") {
		p.play(w, r)
		return
	}
	if r.URL.Path == "/v/api/v1/stream" {
		p.log("[fntv][metadata] request method=%s ua=%s", r.Method, logField(r.UserAgent()))
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	r = r.WithContext(context.WithValue(r.Context(), originKey{}, scheme+"://"+r.Host))
	p.proxy.ServeHTTP(w, r)
}

func (p *Proxy) play(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		p.log("[fntv][play] rejected reason=method method=%s status=405", r.Method)
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "请求方法不支持", http.StatusMethodNotAllowed)
		return
	}
	if !strings.HasPrefix(r.URL.Path, playPrefix) {
		http.NotFound(w, r)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, playPrefix)
	if before, _, ok := strings.Cut(id, "/"); ok {
		id = before
	}
	p.mu.Lock()
	t, ok := p.tickets[id]
	if ok && !time.Now().Before(t.expires) {
		delete(p.tickets, id)
		ok = false
	}
	p.mu.Unlock()
	if !ok || t.scope != p.scope() {
		p.log("[fntv][play] rejected reason=session-invalid status=410 method=%s ua=%s", r.Method, logField(r.UserAgent()))
		http.Error(w, "播放会话已失效，请重新打开影片", http.StatusGone)
		return
	}
	started := time.Now()
	kind := "stream"
	if r.Method == http.MethodHead {
		kind = "head-probe"
	} else if strings.TrimSpace(r.Header.Get("Range")) == "bytes=0-0" {
		kind = "range-probe"
	}
	p.log("[fntv][play] request kind=%s method=%s pickcode=%s range=%s ua=%s", kind, r.Method, t.pickcode, logField(r.Header.Get("Range")), logField(r.UserAgent()))
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	raw, err := p.resolve(ctx, t.pickcode, r.UserAgent())
	if err != nil {
		p.log("[fntv][play] failed pickcode=%s reason=resolve status=502 duration=%s error_type=%T", t.pickcode, time.Since(started).Round(time.Millisecond), err)
		http.Error(w, "115 播放地址解析失败，请重试", http.StatusBadGateway)
		return
	}
	if t.scope != p.scope() {
		p.log("[fntv][play] rejected pickcode=%s reason=account-changed status=410", t.pickcode)
		http.Error(w, "播放会话已失效，请重新打开影片", http.StatusGone)
		return
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		p.log("[fntv][play] failed pickcode=%s reason=invalid-url status=502", t.pickcode)
		http.Error(w, "115 播放地址无效", http.StatusBadGateway)
		return
	}
	hash := sha256.Sum256([]byte(raw))
	expires := "unknown"
	if unix, err := strconv.ParseInt(u.Query().Get("t"), 10, 64); err == nil {
		expires = time.Unix(unix, 0).UTC().Format(time.RFC3339)
	}
	p.log("[fntv][redirect] status=302 pickcode=%s method=%s cdn_host=%s url_hash=%s expires=%s ua=%s duration=%s", t.pickcode, r.Method, logField(u.Hostname()), fmt.Sprintf("%x", hash[:6]), expires, logField(r.UserAgent()), time.Since(started).Round(time.Millisecond))
	http.Redirect(w, r, raw, http.StatusFound)
}

// Only a successful, authenticated response from fnOS can mint a playback ticket.
// Other responses, including local media, subtitles and transcoding, pass through.
func (p *Proxy) modifyResponse(resp *http.Response) error {
	if resp.Request.URL.Path == "/v/api/v1/stream" {
		p.log("[fntv][metadata] response status=%d", resp.StatusCode)
	}
	if resp.Request.URL.Path != "/v/api/v1/stream" || resp.StatusCode != http.StatusOK {
		return nil
	}
	encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	if encoding != "" && encoding != "identity" && encoding != "gzip" {
		p.log("[fntv][metadata] passthrough reason=unsupported-encoding")
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(raw) > maxResponseBytes {
		p.log("[fntv][metadata] passthrough reason=body-read-or-limit")
		resp.Body = structReadCloser{Reader: io.MultiReader(bytes.NewReader(raw), resp.Body), Closer: resp.Body}
		return nil
	}
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	decoded := raw
	if encoding == "gzip" {
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		decoded, err = io.ReadAll(io.LimitReader(gz, maxResponseBytes+1))
		_ = gz.Close()
		if err != nil || len(decoded) > maxResponseBytes {
			return nil
		}
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(decoded, &envelope) != nil || string(envelope["code"]) != "0" {
		p.log("[fntv][metadata] passthrough reason=native-error-or-invalid-json")
		return nil
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(envelope["data"], &data) != nil {
		return nil
	}
	var stream struct {
		Path string `json:"path"`
	}
	var qualities []map[string]json.RawMessage
	if json.Unmarshal(data["file_stream"], &stream) != nil || json.Unmarshal(data["direct_link_qualities"], &qualities) != nil || len(qualities) == 0 {
		p.log("[fntv][metadata] passthrough reason=no-original-stream")
		return nil
	}
	var originalURL string
	if json.Unmarshal(qualities[0]["url"], &originalURL) != nil || originalURL == "" {
		return nil
	}
	if !strings.EqualFold(path.Ext(stream.Path), ".strm") {
		p.log("[fntv][metadata] passthrough reason=not-strm")
		return nil
	}
	pickcode, err := strmPickcode(originalURL)
	if err != nil {
		p.log("[fntv][metadata] passthrough reason=unrecognized-strm")
		return nil
	}
	scope := p.scope()
	if scope == "" {
		p.log("[fntv][metadata] passthrough reason=account-unavailable")
		return nil
	}
	idBytes := make([]byte, 24)
	if _, err := rand.Read(idBytes); err != nil {
		return err
	}
	id, now := hex.EncodeToString(idBytes), time.Now()
	p.mu.Lock()
	for key, value := range p.tickets {
		if !now.Before(value.expires) {
			delete(p.tickets, key)
		}
	}
	if len(p.tickets) >= maxTickets {
		var oldest string
		var at time.Time
		for key, value := range p.tickets {
			if oldest == "" || value.expires.Before(at) {
				oldest, at = key, value.expires
			}
		}
		delete(p.tickets, oldest)
	}
	p.tickets[id] = ticket{pickcode: pickcode, scope: scope, expires: now.Add(ticketTTL)}
	p.mu.Unlock()
	// Keep the public hostname and port. Resolve only when the actual player asks
	// for the stream: API and playback clients can use different User-Agents.
	origin, _ := resp.Request.Context().Value(originKey{}).(string)
	filename := strings.TrimSuffix(path.Base(strings.ReplaceAll(stream.Path, "\\", "/")), path.Ext(stream.Path))
	qualities[0]["url"], _ = json.Marshal(origin + playPrefix + id + "/" + url.PathEscape(filename))
	qualities[0]["resolution"], _ = json.Marshal("115 原画直链")
	qualities[0]["is_m3u8"] = json.RawMessage("false")
	data["direct_link_qualities"], _ = json.Marshal(qualities)
	envelope["data"], _ = json.Marshal(data)
	modified, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	p.log("[fntv][metadata] adapted pickcode=%s file=%s resolve=deferred cloud_request=0", pickcode, logField(path.Base(strings.ReplaceAll(stream.Path, "\\", "/"))))
	resp.Body = io.NopCloser(bytes.NewReader(modified))
	resp.ContentLength = int64(len(modified))
	resp.Header.Set("Content-Length", strconv.Itoa(len(modified)))
	resp.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp.Header.Set("Cache-Control", "no-store")
	resp.Header.Del("Content-Encoding")
	resp.Header.Del("ETag")
	resp.Header.Del("Content-MD5")
	return nil
}

type structReadCloser struct {
	io.Reader
	io.Closer
}

// Recognize the URL already supplied by fnOS from the existing STRM file.
// Parse only; never fetch an arbitrary source URL or scan/read the media directory.
func strmPickcode(source string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(strings.TrimPrefix(source, "\ufeff")))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errors.New("not a Flowpan STRM URL")
	}
	var pickcode string
	if strings.HasPrefix(u.Path, "/d/") {
		pickcode = strings.Split(strings.TrimPrefix(u.Path, "/d/"), "/")[0]
		pickcode = strings.Split(pickcode, ".")[0]
	} else if u.Path == "/api/strm/redirect" {
		pickcode = u.Query().Get("pickcode")
	}
	if len(pickcode) != 17 {
		return "", errors.New("invalid pickcode")
	}
	for _, c := range pickcode {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return "", errors.New("invalid pickcode")
		}
	}
	return strings.ToLower(pickcode), nil
}
