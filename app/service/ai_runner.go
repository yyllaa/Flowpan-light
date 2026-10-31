package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	aiErrorNotConfigured    = "not_configured"
	aiErrorAuthFailed       = "auth_failed"
	aiErrorTimeout          = "upstream_timeout"
	aiErrorBadGateway       = "upstream_bad_gateway"
	aiErrorProtocolMismatch = "protocol_mismatch"
	aiErrorRateLimited      = "rate_limited"
	aiErrorNetwork          = "network_error"
	aiErrorUnknown          = "unknown"
)

type AIRunInfo struct {
	ProviderName string `json:"provider_name,omitempty"`
	Model        string `json:"model,omitempty"`
	UsedFallback bool   `json:"used_fallback"`
	ErrorType    string `json:"error_type,omitempty"`
	Message      string `json:"message,omitempty"`
}

type aiRunError struct {
	Kind    string
	Message string
	Err     error
}

func (err *aiRunError) Error() string {
	if err == nil {
		return ""
	}
	if strings.TrimSpace(err.Message) != "" {
		return err.Message
	}
	if err.Err != nil {
		return err.Err.Error()
	}
	return err.Kind
}

func (err *aiRunError) Unwrap() error {
	if err == nil {
		return nil
	}
	return err.Err
}

func runAIRecognitionWithFallback(ctx context.Context, cfg AIConfigPayload, input string) (organizeAIResult, AIRunInfo, error) {
	cfg = normalizeAIConfig(cfg)
	providers := cfg.providers()
	if len(providers) == 0 {
		err := &aiRunError{Kind: aiErrorNotConfigured, Message: "AI 未配置"}
		return organizeAIResult{}, AIRunInfo{ErrorType: err.Kind, Message: err.Message}, err
	}
	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	var lastErr error
	var lastInfo AIRunInfo
	for index, provider := range providers {
		client := newAIClientFromProvider(provider, timeout, cfg.HTTPProxy)
		if client == nil {
			continue
		}
		client.temperature = 0.2
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		result, err := client.recognize(callCtx, input)
		cancel()
		info := AIRunInfo{
			ProviderName: firstNonEmpty(provider.Name, provider.Model, "AI"),
			Model:        provider.Model,
			UsedFallback: index > 0,
		}
		if err == nil {
			return result, info, nil
		}
		runErr := classifyAIError(err)
		info.ErrorType = runErr.Kind
		info.Message = runErr.Message
		lastErr = runErr
		lastInfo = info
		if !shouldTryNextAIProvider(runErr) {
			break
		}
	}
	if lastErr == nil {
		lastErr = &aiRunError{Kind: aiErrorNotConfigured, Message: "AI 未配置"}
		lastInfo = AIRunInfo{ErrorType: aiErrorNotConfigured, Message: "AI 未配置"}
	}
	return organizeAIResult{}, lastInfo, lastErr
}

func runAITextWithFallback(ctx context.Context, cfg AIConfigPayload, systemPrompt string, userPrompt string, timeoutMS int) (string, AIRunInfo, error) {
	cfg = normalizeAIConfig(cfg)
	providers := cfg.providers()
	if len(providers) == 0 {
		err := &aiRunError{Kind: aiErrorNotConfigured, Message: "AI is not configured"}
		return "", AIRunInfo{ErrorType: err.Kind, Message: err.Message}, err
	}
	if timeoutMS <= 0 {
		timeoutMS = cfg.SummaryTimeoutMS
	}
	timeout := time.Duration(normalizeAITimeoutMS(timeoutMS, defaultAISummaryTimeoutMS)) * time.Millisecond
	var lastErr error
	var lastInfo AIRunInfo
	for index, provider := range providers {
		client := newAIClientFromProvider(provider, timeout, cfg.HTTPProxy)
		if client == nil {
			continue
		}
		client.temperature = 0.2
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		reply, err := client.completeText(callCtx, systemPrompt, userPrompt)
		cancel()
		info := AIRunInfo{
			ProviderName: firstNonEmpty(provider.Name, provider.Model, "AI"),
			Model:        provider.Model,
			UsedFallback: index > 0,
		}
		if err == nil {
			return strings.TrimSpace(reply), info, nil
		}
		runErr := classifyAIError(err)
		info.ErrorType = runErr.Kind
		info.Message = runErr.Message
		lastErr = runErr
		lastInfo = info
		if !shouldTryNextAIProvider(runErr) {
			break
		}
	}
	if lastErr == nil {
		lastErr = &aiRunError{Kind: aiErrorNotConfigured, Message: "AI is not configured"}
		lastInfo = AIRunInfo{ErrorType: aiErrorNotConfigured, Message: "AI is not configured"}
	}
	return "", lastInfo, lastErr
}

func (c *organizeAIClient) completeText(ctx context.Context, systemPrompt string, userPrompt string) (string, error) {
	if c == nil {
		return "", errors.New("AI client is not available")
	}
	if strings.TrimSpace(userPrompt) == "" {
		return "", errors.New("AI prompt is empty")
	}
	if c.wireAPI == "responses" {
		return c.completeTextResponses(ctx, systemPrompt, userPrompt)
	}
	return c.completeTextChatCompletions(ctx, systemPrompt, userPrompt)
}

func (c *organizeAIClient) completeTextChatCompletions(ctx context.Context, systemPrompt string, userPrompt string) (string, error) {
	messages := []map[string]string{}
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, map[string]string{
			"role":    "system",
			"content": strings.TrimSpace(systemPrompt),
		})
	}
	messages = append(messages, map[string]string{
		"role":    "user",
		"content": strings.TrimSpace(userPrompt),
	})
	payload := map[string]any{
		"model":       c.model,
		"temperature": c.temperature,
		"messages":    messages,
	}
	body, _ := json.Marshal(payload)
	respBody, err := c.postAIJSON(ctx, "/chat/completions", body)
	if err != nil {
		return "", err
	}
	return decodeResponsesAIContent(strings.NewReader(string(respBody)))
}

func (c *organizeAIClient) completeTextResponses(ctx context.Context, systemPrompt string, userPrompt string) (string, error) {
	payload := map[string]any{
		"model": c.model,
		"input": strings.TrimSpace(userPrompt),
	}
	if strings.TrimSpace(systemPrompt) != "" {
		payload["instructions"] = strings.TrimSpace(systemPrompt)
	}
	if c.disableResponseStorage {
		payload["store"] = false
	}
	if c.reasoningEffort != "" {
		payload["reasoning"] = map[string]string{"effort": c.reasoningEffort}
	}
	body, _ := json.Marshal(payload)
	respBody, err := c.postAIJSON(ctx, "/responses", body)
	if err != nil {
		return "", err
	}
	return decodeResponsesAIContent(strings.NewReader(string(respBody)))
}

func newAIClientFromProvider(provider AIProviderConfig, timeout time.Duration, proxyRaw ...string) *organizeAIClient {
	provider = normalizeAIProvider(provider)
	if !aiProviderConfigured(provider) {
		return nil
	}
	if timeout <= 0 {
		timeout = defaultAITimeoutMS * time.Millisecond
	}
	model := strings.TrimSpace(provider.Model)
	if model == "" {
		model = "gpt-4o-mini"
	}
	proxy := ""
	if provider.UseProxy && len(proxyRaw) > 0 {
		proxy = strings.TrimSpace(proxyRaw[0])
	}
	return &organizeAIClient{
		httpClient:             newAIHTTPClientWithProxy(timeout, false, proxy),
		httpClientIPv4:         newAIHTTPClientWithProxy(timeout, true, proxy),
		baseURL:                provider.BaseURL,
		model:                  model,
		apiKey:                 provider.APIKey,
		wireAPI:                normalizeOpenAIWireAPI(provider.WireAPI),
		reasoningEffort:        normalizeOpenAIReasoningEffort(provider.ReasoningEffort),
		disableResponseStorage: provider.DisableResponseStorage,
		temperature:            0.2,
	}
}

func classifyAIError(err error) *aiRunError {
	if err == nil {
		return nil
	}
	var httpErr *organizeAIHTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return &aiRunError{Kind: aiErrorAuthFailed, Message: "AI 鉴权失败，请检查 API Key", Err: err}
		case http.StatusTooManyRequests:
			return &aiRunError{Kind: aiErrorRateLimited, Message: "AI 请求过于频繁或额度受限", Err: err}
		case http.StatusBadGateway, http.StatusServiceUnavailable:
			return &aiRunError{Kind: aiErrorBadGateway, Message: "AI 上游网关异常", Err: err}
		case http.StatusGatewayTimeout:
			return &aiRunError{Kind: aiErrorTimeout, Message: "AI 上游超时", Err: err}
		case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
			return &aiRunError{Kind: aiErrorProtocolMismatch, Message: "AI 接口协议不兼容，请检查 Responses / Chat Completions", Err: err}
		default:
			if httpErr.StatusCode >= 500 {
				return &aiRunError{Kind: aiErrorBadGateway, Message: "AI 上游服务异常", Err: err}
			}
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &aiRunError{Kind: aiErrorTimeout, Message: "AI 请求超时", Err: err}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &aiRunError{Kind: aiErrorTimeout, Message: "AI 请求超时", Err: err}
	}
	text := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case strings.Contains(text, "deadline exceeded") || strings.Contains(text, "timeout"):
		return &aiRunError{Kind: aiErrorTimeout, Message: "AI 请求超时", Err: err}
	case strings.Contains(text, "unauthorized") || strings.Contains(text, "forbidden") || strings.Contains(text, "invalid api key"):
		return &aiRunError{Kind: aiErrorAuthFailed, Message: "AI 鉴权失败，请检查 API Key", Err: err}
	case strings.Contains(text, "bad gateway") || strings.Contains(text, "502"):
		return &aiRunError{Kind: aiErrorBadGateway, Message: "AI 上游网关异常", Err: err}
	case strings.Contains(text, "connection reset") || strings.Contains(text, "forcibly closed") || strings.Contains(text, "unexpected eof") || strings.Contains(text, "eof"):
		return &aiRunError{Kind: aiErrorNetwork, Message: "AI 网络连接异常", Err: err}
	}
	return &aiRunError{Kind: aiErrorUnknown, Message: trimAIErrorLine(err.Error(), 160), Err: err}
}

func shouldTryNextAIProvider(err *aiRunError) bool {
	if err == nil {
		return false
	}
	switch err.Kind {
	case aiErrorTimeout, aiErrorBadGateway, aiErrorNetwork, aiErrorRateLimited:
		return true
	default:
		return false
	}
}

func friendlyAIError(err error) (string, string) {
	runErr, ok := err.(*aiRunError)
	if !ok {
		runErr = classifyAIError(err)
	}
	if runErr == nil {
		return "", ""
	}
	return runErr.Kind, runErr.Message
}

func trimAIErrorLine(value string, limit int) string {
	value = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(value))
	if limit <= 0 {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "..."
}
