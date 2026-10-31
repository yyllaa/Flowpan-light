package service

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	organizeAIMinConfidence           = 0.6
	organizeAIHTTPErrorMaxLen         = 2048
	organizeAIRecognitionCacheVersion = "recognition-v2"
)

const organizeAISystemPrompt = `你是影视文件识别助手。你必须只返回一个 JSON 对象，禁止返回 markdown、解释、前后缀文字。
返回字段固定为：name, year, type, season, episode, tmdb_id, confidence, reason。
type 只能是 movie 或 tv。
name 返回标准中文片名或最可靠片名，必须去掉发布组、字幕、音轨、平台、分辨率、编码、HDR/DoVi、特效字幕等发布信息。
year 可以根据非常明确的知名作品补全；不确定则返回空字符串，不要因为缺少年份就降低片名识别可信度。
season/episode 仅当 type=tv 且能识别时返回数字，否则返回 null。
tmdb_id 仅当路径中明确出现 tmdb id 时返回。
confidence 是 0 到 1 的片名识别可靠度，不是文件名完整度：
- 标准片名完全明确时应为 0.9 到 1，即使没有年份、发布组或版本信息。
- 明显错字、漏字但能可靠纠正到知名作品时应为 0.75 到 0.95。
- 只缺少年份、季集、清晰度、发布组时，不应把 confidence 降到 0。
- 仅在无法识别出任何可靠片名时才返回 0。
无法可靠识别也必须返回 JSON，例如 {"name":"","year":"","type":"movie","season":null,"episode":null,"tmdb_id":"","confidence":0,"reason":"无法识别"}。`

type organizeAIClient struct {
	httpClient             *http.Client
	httpClientIPv4         *http.Client
	baseURL                string
	model                  string
	apiKey                 string
	wireAPI                string
	reasoningEffort        string
	disableResponseStorage bool
	temperature            float64
}

type organizeAIResult struct {
	Name       string   `json:"name"`
	Year       string   `json:"year"`
	Type       string   `json:"type"`
	Season     *int     `json:"season"`
	Episode    *int     `json:"episode,omitempty"`
	TMDBID     string   `json:"tmdb_id,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`
	Reason     string   `json:"reason,omitempty"`
}

type organizeAIHTTPError struct {
	StatusCode int
	Status     string
	Body       string
}

func (err *organizeAIHTTPError) Error() string {
	body := strings.TrimSpace(err.Body)
	if body == "" {
		return "AI HTTP " + err.Status
	}
	return "AI HTTP " + err.Status + ": " + body
}

func newOrganizeAIClient(cfg OrganizeConfigPayload) *organizeAIClient {
	return newAIRecognitionClient(organizeAIConfigFromPayload(cfg))
}

func organizeAIConfigFromPayload(cfg OrganizeConfigPayload) AIConfigPayload {
	if len(normalizeAIConfig(cfg.AIConfig).providers()) > 0 {
		return normalizeAIConfig(cfg.AIConfig)
	}
	return normalizeAIConfig(AIConfigPayload{
		OpenAIBaseURL:                cfg.OpenAIBaseURL,
		OpenAIModel:                  cfg.OpenAIModel,
		OpenAIAPIKey:                 cfg.OpenAIAPIKey,
		OpenAIWireAPI:                cfg.OpenAIWireAPI,
		OpenAIReasoningEffort:        cfg.OpenAIReasoningEffort,
		OpenAIDisableResponseStorage: cfg.OpenAIDisableResponseStorage,
		OpenAIUseProxy:               strings.TrimSpace(cfg.HTTPProxy) != "" && !isLocalAIBaseURL(cfg.OpenAIBaseURL),
		HTTPProxy:                    cfg.HTTPProxy,
	})
}

func newAIRecognitionClient(cfg AIConfigPayload) *organizeAIClient {
	cfg = normalizeAIConfig(cfg)
	return newAIClientFromProvider(cfg.Primary, time.Duration(cfg.TimeoutMS)*time.Millisecond, cfg.HTTPProxy)
}

func (c *organizeAIClient) recognize(ctx context.Context, name string) (organizeAIResult, error) {
	result, err := c.recognizeOnce(ctx, name, true)
	if err != nil && shouldRetryOrganizeAIWithoutResponseFormat(err) {
		return c.recognizeOnce(ctx, name, false)
	}
	return result, err
}

func (c *organizeAIClient) recognizeOnce(ctx context.Context, name string, jsonMode bool) (organizeAIResult, error) {
	if c == nil {
		return organizeAIResult{}, errors.New("AI 未配置")
	}
	if c.wireAPI == "responses" {
		return c.recognizeResponsesOnce(ctx, name)
	}
	payload := map[string]any{
		"model":       c.model,
		"temperature": 0,
		"messages": []map[string]string{
			{
				"role":    "system",
				"content": organizeAISystemPrompt,
			},
			{
				"role":    "user",
				"content": "识别以下影视作品文件路径，只返回 JSON。片名明确时不要因为缺少年份或发布信息把 confidence 设为 0：" + name,
			},
		},
	}
	if jsonMode {
		payload["response_format"] = map[string]string{"type": "json_object"}
	}
	body, _ := json.Marshal(payload)
	respBody, err := c.postAIJSON(ctx, "/chat/completions", body)
	if err != nil {
		return organizeAIResult{}, err
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return organizeAIResult{}, err
	}
	if len(decoded.Choices) == 0 {
		return organizeAIResult{}, errors.New("AI 未返回 choices")
	}
	return parseOrganizeAIResult(decoded.Choices[0].Message.Content)
}

func (c *organizeAIClient) recognizeResponsesOnce(ctx context.Context, name string) (organizeAIResult, error) {
	payload := map[string]any{
		"model":        c.model,
		"instructions": organizeAISystemPrompt,
		"input":        "Identify this media file path and return JSON only: " + name,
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
		return organizeAIResult{}, err
	}
	content, err := decodeResponsesAIContent(bytes.NewReader(respBody))
	if err != nil {
		return organizeAIResult{}, err
	}
	return parseOrganizeAIResult(content)
}

func decodeResponsesAIContent(body io.Reader) (string, error) {
	var decoded struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(body).Decode(&decoded); err != nil {
		return "", err
	}
	if strings.TrimSpace(decoded.OutputText) != "" {
		return decoded.OutputText, nil
	}
	var parts []string
	for _, output := range decoded.Output {
		for _, content := range output.Content {
			if strings.TrimSpace(content.Text) != "" {
				parts = append(parts, content.Text)
			}
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, "\n"), nil
	}
	if len(decoded.Choices) > 0 {
		return decoded.Choices[0].Message.Content, nil
	}
	return "", errors.New("AI response missing output_text")
}

func shouldRetryOrganizeAIWithoutResponseFormat(err error) bool {
	var httpErr *organizeAIHTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	switch httpErr.StatusCode {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
	default:
		return false
	}
	message := strings.ToLower(httpErr.Status + " " + httpErr.Body)
	return strings.Contains(message, "response_format") ||
		strings.Contains(message, "json_object") ||
		strings.Contains(message, "json object")
}

// organizeAIText accepts text, null, or an unsigned integer without float conversion.
// Composite values, booleans, fractions and exponent notation remain invalid.
type organizeAIText string

func (value *organizeAIText) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*value = organizeAIText(text)
		return nil
	}
	for _, digit := range data {
		if digit < '0' || digit > '9' {
			return fmt.Errorf("AI text field expects a string or unsigned integer, got %s", data)
		}
	}
	*value = organizeAIText(data)
	return nil
}

func parseOrganizeAIResult(content string) (organizeAIResult, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return organizeAIResult{}, errors.New("AI 返回为空")
	}
	if match := regexp.MustCompile("(?is)```(?:json)?\\s*(\\{.*?\\})\\s*```").FindStringSubmatch(content); len(match) == 2 {
		content = strings.TrimSpace(match[1])
	} else if match := regexp.MustCompile(`(?s)(\{.*\})`).FindStringSubmatch(content); len(match) == 2 {
		content = strings.TrimSpace(match[1])
	}
	var result organizeAIResult
	// Models emit years/IDs as either strings or JSON integers. Keep the
	// internal/cache representation unchanged and validate all other fields normally.
	type resultFields organizeAIResult
	decoded := struct {
		*resultFields
		Year   organizeAIText `json:"year"`
		TMDBID organizeAIText `json:"tmdb_id"`
		Title  string         `json:"title"`
	}{resultFields: (*resultFields)(&result)}
	if err := json.Unmarshal([]byte(content), &decoded); err != nil {
		return organizeAIResult{}, err
	}
	result.Year = string(decoded.Year)
	result.TMDBID = string(decoded.TMDBID)
	result.Name = strings.TrimSpace(result.Name)
	if result.Name == "" {
		result.Name = strings.TrimSpace(decoded.Title)
	}
	result.Year = strings.TrimSpace(result.Year)
	result.TMDBID = strings.TrimSpace(result.TMDBID)
	result.Reason = strings.TrimSpace(result.Reason)
	result.Type = strings.ToLower(strings.TrimSpace(result.Type))
	if result.Type != "tv" {
		result.Type = "movie"
	}
	if result.Confidence != nil {
		value := *result.Confidence
		if value < 0 {
			value = 0
		}
		if value > 1 {
			value = 1
		}
		result.Confidence = &value
	}
	return result, nil
}

func (r organizeAIResult) confidence() float64 {
	if r.Confidence == nil {
		if strings.TrimSpace(r.Name) == "" {
			return 0
		}
		return 1
	}
	return *r.Confidence
}

func organizeAICacheKey(model string, input string, size int64) string {
	sum := sha1.Sum([]byte(strings.TrimSpace(model) + "\x00" + strings.TrimSpace(input) + "\x00" + strconv.FormatInt(size, 10)))
	return fmt.Sprintf("%x", sum[:])
}

func organizeAIRecognitionCacheScope(cfg AIConfigPayload) string {
	parts := []string{organizeAIRecognitionCacheVersion}
	for _, provider := range cfg.providers() {
		parts = append(parts,
			strings.TrimRight(strings.TrimSpace(provider.BaseURL), "/"),
			strings.TrimSpace(provider.Model),
			normalizeOpenAIWireAPI(provider.WireAPI),
			normalizeOpenAIReasoningEffort(provider.ReasoningEffort),
			strconv.FormatBool(provider.DisableResponseStorage),
		)
	}
	sum := sha1.Sum([]byte(strings.Join(parts, "\x00")))
	return organizeAIRecognitionCacheVersion + ":" + fmt.Sprintf("%x", sum[:])
}

func trimOrganizeAILog(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= 120 {
		return value
	}
	return string(runes[:120]) + "..."
}

func intPtrLog(value *int) string {
	if value == nil {
		return ""
	}
	return strconv.Itoa(*value)
}

func organizeAIDuration(duration time.Duration) string {
	return duration.Round(time.Millisecond).String()
}
