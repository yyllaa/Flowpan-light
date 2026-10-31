package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const aiHTTPReadLimit = 2 << 20

var aiHTTPClients = struct {
	sync.Mutex
	values map[string]*http.Client
}{
	values: map[string]*http.Client{},
}

func newAIHTTPClientWithProxy(timeout time.Duration, forceIPv4 bool, proxyRaw string) *http.Client {
	proxyRaw = strings.TrimSpace(proxyRaw)
	if timeout <= 0 {
		timeout = defaultAITimeoutMS * time.Millisecond
	}
	key := fmt.Sprintf("%d\x00%t\x00%s", timeout, forceIPv4, proxyRaw)
	aiHTTPClients.Lock()
	if client := aiHTTPClients.values[key]; client != nil {
		aiHTTPClients.Unlock()
		return client
	}
	client := buildAIHTTPClientWithProxy(timeout, forceIPv4, proxyRaw)
	aiHTTPClients.values[key] = client
	aiHTTPClients.Unlock()
	return client
}

func buildAIHTTPClientWithProxy(timeout time.Duration, forceIPv4 bool, proxyRaw string) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if proxyRaw != "" {
		client, _, err := newHTTPClientWithOptionalProxy(proxyRaw, timeout)
		if err == nil {
			if transportWithProxy, ok := client.Transport.(*http.Transport); ok {
				transport.Proxy = transportWithProxy.Proxy
			}
		}
	}
	if forceIPv4 {
		dialer := &net.Dialer{
			Timeout:   timeout,
			KeepAlive: 30 * time.Second,
		}
		transport.DialContext = func(ctx context.Context, network string, addr string) (net.Conn, error) {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(network)), "tcp") {
				network = "tcp4"
			}
			return dialer.DialContext(ctx, network, addr)
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
}

func (c *organizeAIClient) postAIJSON(ctx context.Context, path string, body []byte) ([]byte, error) {
	payload, err := c.doAIPost(ctx, c.httpClient, path, body)
	if err == nil || ctx.Err() != nil || !shouldRetryAITransportError(err) || c.httpClientIPv4 == nil {
		return payload, err
	}
	return c.doAIPost(ctx, c.httpClientIPv4, path, body)
}

func (c *organizeAIClient) doAIPost(ctx context.Context, client *http.Client, path string, body []byte) ([]byte, error) {
	if c == nil || client == nil {
		return nil, errors.New("AI 客户端不可用")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, aiHTTPReadLimit))
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &organizeAIHTTPError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Body:       string(respBody),
		}
	}
	return respBody, nil
}

func shouldRetryAITransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	text := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(text, "forcibly closed") ||
		strings.Contains(text, "connection reset") ||
		strings.Contains(text, "broken pipe") ||
		strings.Contains(text, "eof") ||
		strings.Contains(text, "connectex") ||
		strings.Contains(text, "failed to respond") ||
		strings.Contains(text, "use of closed network connection")
}
