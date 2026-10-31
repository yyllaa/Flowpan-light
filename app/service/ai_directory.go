package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type AIBaseURLPreset struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value string `json:"value"`
}

type AIProviderDirectoryEntry struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	Runtime              string            `json:"runtime"`
	DefaultBaseURL       string            `json:"default_base_url"`
	BaseURLPresets       []AIBaseURLPreset `json:"base_url_presets,omitempty"`
	BaseURLEditable      bool              `json:"base_url_editable"`
	RequiresBaseURL      bool              `json:"requires_base_url"`
	SupportsAPIKey       bool              `json:"supports_api_key"`
	APIKeyLabel          string            `json:"api_key_label"`
	APIKeyHint           string            `json:"api_key_hint"`
	SupportsModelRefresh bool              `json:"supports_model_refresh"`
	DefaultWireAPI       string            `json:"default_wire_api"`
	Description          string            `json:"description,omitempty"`
}

type AIModelDirectoryEntry struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Family             string `json:"family,omitempty"`
	ContextTokens      int    `json:"context_tokens,omitempty"`
	ContextTokensK     int    `json:"context_tokens_k,omitempty"`
	SupportsReasoning  bool   `json:"supports_reasoning,omitempty"`
	SupportsTools      bool   `json:"supports_tools,omitempty"`
	SupportsImageInput bool   `json:"supports_image_input,omitempty"`
	SupportsAudioInput bool   `json:"supports_audio_input,omitempty"`
	Transport          string `json:"transport,omitempty"`
	Source             string `json:"source,omitempty"`
	Provider           string `json:"provider,omitempty"`
	Status             string `json:"status,omitempty"`
}

type AIModelListRequest struct {
	Provider      string `json:"provider"`
	BaseURL       string `json:"base_url"`
	BaseURLPreset string `json:"base_url_preset"`
	APIKey        string `json:"api_key"`
	UseProxy      bool   `json:"use_proxy"`
	ForceRefresh  bool   `json:"force_refresh"`
}

type AIModelListResponse struct {
	Provider  string                  `json:"provider"`
	BaseURL   string                  `json:"base_url"`
	Source    string                  `json:"source"`
	Refreshed bool                    `json:"refreshed"`
	Message   string                  `json:"message,omitempty"`
	Models    []AIModelDirectoryEntry `json:"models"`
}

func AIDirectoryProviders() []AIProviderDirectoryEntry {
	out := make([]AIProviderDirectoryEntry, len(aiProviderDirectory))
	copy(out, aiProviderDirectory)
	return out
}

func (f *Flowpan) ListAIModels(ctx context.Context, req AIModelListRequest) AIModelListResponse {
	req.Provider = normalizeAIProviderID(req.Provider)
	req.BaseURL = strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if req.Provider == "" {
		req.Provider = InferAIProvider(req.BaseURL)
	}
	if req.Provider == "" {
		req.Provider = "custom"
	}
	if req.BaseURL == "" {
		req.BaseURL = defaultAIBaseURL(req.Provider)
	}
	catalogReq := req
	catalogReq.ForceRefresh = false
	catalog, catalogErr := f.fetchModelsDevAIModels(ctx, catalogReq)
	fallback := mergeAIModelLists(catalog, presetAIModels(req.Provider))
	out := AIModelListResponse{
		Provider: req.Provider,
		BaseURL:  req.BaseURL,
		Source:   "models.dev",
		Models:   fallback,
	}
	if len(catalog) == 0 {
		out.Source = "preset"
		if catalogErr != nil && req.ForceRefresh {
			out.Message = sanitizeAIModelRefreshError(catalogErr)
		}
	}
	if !req.ForceRefresh {
		return out
	}
	if strings.TrimSpace(req.APIKey) == "" || req.BaseURL == "" {
		if strings.TrimSpace(req.APIKey) == "" {
			out.Message = "api_key_missing"
		}
		return out
	}
	models, err := f.fetchAIModels(ctx, req)
	if err != nil {
		if cached, ok := f.readCachedRemoteAIModels(req); ok {
			out.Source = "cache"
			out.Message = "remote_failed_using_cache: " + sanitizeAIModelRefreshError(err)
			out.Models = mergeAIModelLists(cached, fallback)
			return out
		}
		out.Message = sanitizeAIModelRefreshError(err)
		return out
	}
	if len(models) == 0 {
		out.Message = "remote_models_empty"
		return out
	}
	for index := range models {
		models[index].Provider = req.Provider
		models[index].Source = "remote"
		if models[index].Transport == "" {
			models[index].Transport = "openai"
		}
	}
	models = enrichAIModelsFromCatalog(models, fallback)
	f.writeCachedRemoteAIModels(req, models)
	out.Source = "remote"
	out.Refreshed = true
	out.Message = ""
	out.Models = mergeAIModelLists(models, fallback)
	return out
}

func normalizeAIProviderID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || value == "deepseek" {
		return value
	}
	return "custom"
}

func InferAIProvider(baseURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "deepseek.com" || strings.HasSuffix(host, ".deepseek.com") {
		return "deepseek"
	}
	return "custom"
}

const modelsDevCatalogURL = "https://models.dev/api.json"
const modelsDevCacheTTL = 24 * time.Hour
const modelsDevReadLimit = 16 << 20

type modelsDevProvider struct {
	Models map[string]modelsDevModel `json:"models"`
}

type modelsDevModel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Family     string `json:"family"`
	Status     string `json:"status"`
	Reasoning  bool   `json:"reasoning"`
	ToolCall   bool   `json:"tool_call"`
	Modalities struct {
		Input []string `json:"input"`
	} `json:"modalities"`
	Limit struct {
		Context int `json:"context"`
		Input   int `json:"input"`
		Output  int `json:"output"`
	} `json:"limit"`
}

func (f *Flowpan) fetchModelsDevAIModels(ctx context.Context, req AIModelListRequest) ([]AIModelDirectoryEntry, error) {
	providerID := modelsDevProviderID(req.Provider, req.BaseURL, req.BaseURLPreset)
	if providerID == "" {
		return nil, nil
	}
	catalog, err := f.loadModelsDevCatalog(ctx, req.ForceRefresh, req.UseProxy)
	if err != nil {
		return nil, err
	}
	provider, ok := catalog[providerID]
	if !ok || len(provider.Models) == 0 {
		return nil, nil
	}
	out := make([]AIModelDirectoryEntry, 0, len(provider.Models))
	for key, item := range provider.Models {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimSpace(key)
		}
		if id == "" {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = id
		}
		context := item.Limit.Context
		if context == 0 {
			context = item.Limit.Input
		}
		out = append(out, AIModelDirectoryEntry{
			ID:                 id,
			Name:               name,
			Family:             strings.TrimSpace(item.Family),
			ContextTokens:      context,
			ContextTokensK:     contextTokensK(context),
			SupportsReasoning:  item.Reasoning,
			SupportsTools:      item.ToolCall,
			SupportsImageInput: stringSliceContainsFold(item.Modalities.Input, "image"),
			SupportsAudioInput: stringSliceContainsFold(item.Modalities.Input, "audio"),
			Transport:          "openai",
			Source:             "models.dev",
			Provider:           req.Provider,
			Status:             strings.TrimSpace(item.Status),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (f *Flowpan) loadModelsDevCatalog(ctx context.Context, force bool, useProxy bool) (map[string]modelsDevProvider, error) {
	cachePath := filepath.Join(f.paths.ConfigDir, "runtime", "ai-models-dev-cache.json")
	if !force {
		if cached, ok := readModelsDevCache(cachePath, modelsDevCacheTTL); ok {
			return cached, nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsDevCatalogURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	proxy := ""
	if useProxy {
		proxy = strings.TrimSpace(f.Config().HTTPProxy)
	}
	resp, err := newAIHTTPClientWithProxy(20*time.Second, false, proxy).Do(req)
	if err != nil && ctx.Err() == nil && shouldRetryAITransportError(err) {
		resp, err = newAIHTTPClientWithProxy(20*time.Second, true, proxy).Do(req)
	}
	if err != nil {
		if cached, ok := readModelsDevCache(cachePath, 0); ok {
			return cached, nil
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, modelsDevReadLimit))
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if cached, ok := readModelsDevCache(cachePath, 0); ok {
			return cached, nil
		}
		return nil, &organizeAIHTTPError{StatusCode: resp.StatusCode, Status: resp.Status, Body: string(body)}
	}
	var catalog map[string]modelsDevProvider
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, err
	}
	if len(catalog) > 0 {
		_ = os.MkdirAll(filepath.Dir(cachePath), 0755)
		_ = os.WriteFile(cachePath, body, 0644)
	}
	return catalog, nil
}

func readModelsDevCache(path string, maxAge time.Duration) (map[string]modelsDevProvider, bool) {
	if strings.TrimSpace(path) == "" {
		return nil, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	if maxAge > 0 && time.Since(info.ModTime()) > maxAge {
		return nil, false
	}
	body, err := os.ReadFile(path)
	if err != nil || len(body) == 0 {
		return nil, false
	}
	var catalog map[string]modelsDevProvider
	if err := json.Unmarshal(body, &catalog); err != nil || len(catalog) == 0 {
		return nil, false
	}
	return catalog, true
}

type cachedAIModelLists struct {
	Version int                           `json:"version"`
	Items   map[string]cachedAIModelEntry `json:"items"`
}

type cachedAIModelEntry struct {
	SavedAt time.Time               `json:"saved_at"`
	Models  []AIModelDirectoryEntry `json:"models"`
}

func (f *Flowpan) cachedAIModelsPath() string {
	return filepath.Join(f.paths.ConfigDir, "runtime", "ai-models-cache.json")
}

func cachedAIModelsKey(req AIModelListRequest) string {
	parts := []string{
		normalizeAIProviderID(req.Provider),
		strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"),
		strings.TrimSpace(req.BaseURLPreset),
	}
	return strings.Join(parts, "\n")
}

func (f *Flowpan) readCachedRemoteAIModels(req AIModelListRequest) ([]AIModelDirectoryEntry, bool) {
	path := f.cachedAIModelsPath()
	body, err := os.ReadFile(path)
	if err != nil || len(body) == 0 {
		return nil, false
	}
	var payload cachedAIModelLists
	if err := json.Unmarshal(body, &payload); err != nil || len(payload.Items) == 0 {
		return nil, false
	}
	entry, ok := payload.Items[cachedAIModelsKey(req)]
	if !ok || len(entry.Models) == 0 {
		return nil, false
	}
	models := make([]AIModelDirectoryEntry, len(entry.Models))
	copy(models, entry.Models)
	for index := range models {
		models[index].Provider = req.Provider
		if models[index].Source == "" || models[index].Source == "remote" {
			models[index].Source = "cache"
		}
		if models[index].Transport == "" {
			models[index].Transport = "openai"
		}
	}
	return models, true
}

func (f *Flowpan) writeCachedRemoteAIModels(req AIModelListRequest, models []AIModelDirectoryEntry) {
	if len(models) == 0 || strings.TrimSpace(f.paths.ConfigDir) == "" {
		return
	}
	path := f.cachedAIModelsPath()
	payload := cachedAIModelLists{Version: 1, Items: map[string]cachedAIModelEntry{}}
	if body, err := os.ReadFile(path); err == nil && len(body) > 0 {
		_ = json.Unmarshal(body, &payload)
	}
	if payload.Items == nil {
		payload.Items = map[string]cachedAIModelEntry{}
	}
	cached := make([]AIModelDirectoryEntry, len(models))
	copy(cached, models)
	for index := range cached {
		if cached[index].Source == "" {
			cached[index].Source = "remote"
		}
		if cached[index].Transport == "" {
			cached[index].Transport = "openai"
		}
	}
	payload.Version = 1
	payload.Items[cachedAIModelsKey(req)] = cachedAIModelEntry{SavedAt: time.Now(), Models: cached}
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	_ = os.WriteFile(path, body, 0644)
}

func modelsDevProviderID(provider string, _ string, _ string) string {
	if normalizeAIProviderID(provider) == "deepseek" {
		return "deepseek"
	}
	return ""
}

func contextTokensK(tokens int) int {
	if tokens <= 0 {
		return 0
	}
	if tokens%1024 == 0 {
		return tokens / 1024
	}
	return int(math.Ceil(float64(tokens) / 1000.0))
}

func stringSliceContainsFold(items []string, needle string) bool {
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), needle) {
			return true
		}
	}
	return false
}

func enrichAIModelsFromCatalog(models []AIModelDirectoryEntry, catalog []AIModelDirectoryEntry) []AIModelDirectoryEntry {
	if len(models) == 0 || len(catalog) == 0 {
		return models
	}
	byID := map[string]AIModelDirectoryEntry{}
	bySuffix := map[string]AIModelDirectoryEntry{}
	for _, item := range catalog {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		byID[id] = item
		if slash := strings.LastIndex(id, "/"); slash >= 0 && slash+1 < len(id) {
			bySuffix[id[slash+1:]] = item
		}
	}
	out := make([]AIModelDirectoryEntry, len(models))
	copy(out, models)
	for index := range out {
		id := strings.TrimSpace(out[index].ID)
		meta, ok := byID[id]
		if !ok {
			meta, ok = bySuffix[id]
		}
		if !ok {
			continue
		}
		if strings.TrimSpace(out[index].Name) == "" || out[index].Name == out[index].ID {
			out[index].Name = meta.Name
		}
		out[index].Family = meta.Family
		out[index].ContextTokens = meta.ContextTokens
		out[index].ContextTokensK = meta.ContextTokensK
		out[index].SupportsReasoning = meta.SupportsReasoning
		out[index].SupportsTools = meta.SupportsTools
		out[index].SupportsImageInput = meta.SupportsImageInput
		out[index].SupportsAudioInput = meta.SupportsAudioInput
		out[index].Status = meta.Status
	}
	return out
}

func (f *Flowpan) fetchAIModels(ctx context.Context, modelReq AIModelListRequest) ([]AIModelDirectoryEntry, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(modelReq.BaseURL), "/") + "/models"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(modelReq.APIKey))
	httpReq.Header.Set("Accept", "application/json")
	proxy := ""
	if modelReq.UseProxy {
		proxy = strings.TrimSpace(f.Config().HTTPProxy)
	}
	client := newAIHTTPClientWithProxy(20*time.Second, false, proxy)
	resp, err := client.Do(httpReq)
	if err != nil && ctx.Err() == nil && shouldRetryAITransportError(err) {
		resp, err = newAIHTTPClientWithProxy(20*time.Second, true, proxy).Do(httpReq)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, aiHTTPReadLimit))
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &organizeAIHTTPError{StatusCode: resp.StatusCode, Status: resp.Status, Body: string(body)}
	}
	var decoded struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []AIModelDirectoryEntry
	add := func(id, name string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		if strings.TrimSpace(name) == "" {
			name = id
		}
		out = append(out, AIModelDirectoryEntry{ID: id, Name: strings.TrimSpace(name)})
	}
	for _, item := range decoded.Data {
		add(item.ID, item.ID)
	}
	for _, item := range decoded.Models {
		add(item.ID, item.Name)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func sanitizeAIModelRefreshError(err error) string {
	if err == nil {
		return ""
	}
	var httpErr *organizeAIHTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Status
	}
	text := strings.TrimSpace(err.Error())
	if text == "" {
		return "refresh_failed"
	}
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

func defaultAIBaseURL(provider string) string {
	for _, item := range aiProviderDirectory {
		if item.ID == provider {
			return item.DefaultBaseURL
		}
	}
	return ""
}

func mergeAIModelLists(primary []AIModelDirectoryEntry, fallback []AIModelDirectoryEntry) []AIModelDirectoryEntry {
	out := make([]AIModelDirectoryEntry, 0, len(primary)+len(fallback))
	seen := map[string]bool{}
	for _, group := range [][]AIModelDirectoryEntry{primary, fallback} {
		for _, item := range group {
			item.ID = strings.TrimSpace(item.ID)
			if item.ID == "" || seen[item.ID] {
				continue
			}
			if item.Name == "" {
				item.Name = item.ID
			}
			seen[item.ID] = true
			out = append(out, item)
		}
	}
	return out
}

func presetAIModels(provider string) []AIModelDirectoryEntry {
	provider = normalizeAIProviderID(provider)
	if models, ok := aiModelPresets[provider]; ok {
		out := make([]AIModelDirectoryEntry, len(models))
		copy(out, models)
		for index := range out {
			out[index].Provider = provider
			out[index].Source = "preset"
			out[index].Transport = "openai"
		}
		return out
	}
	return nil
}

func aiModel(id string, tokensK int, reasoning bool, tools bool) AIModelDirectoryEntry {
	return AIModelDirectoryEntry{
		ID:                id,
		Name:              id,
		ContextTokensK:    tokensK,
		ContextTokens:     tokensK * 1000,
		SupportsReasoning: reasoning,
		SupportsTools:     tools,
		Source:            "preset",
		Transport:         "openai",
	}
}

var aiProviderDirectory = []AIProviderDirectoryEntry{
	{ID: "deepseek", Name: "DeepSeek", Runtime: "openai_compatible", DefaultBaseURL: "https://api.deepseek.com", BaseURLPresets: []AIBaseURLPreset{{ID: "official", Label: "DeepSeek Official", Value: "https://api.deepseek.com"}}, BaseURLEditable: true, RequiresBaseURL: true, SupportsAPIKey: true, APIKeyLabel: "API Key", APIKeyHint: "DeepSeek API Key", SupportsModelRefresh: true, DefaultWireAPI: "chat_completions"},
	{ID: "custom", Name: "自定义 API", Runtime: "openai_compatible", DefaultBaseURL: "", BaseURLEditable: true, RequiresBaseURL: true, SupportsAPIKey: true, APIKeyLabel: "API Key", APIKeyHint: "OpenAI-compatible API Key", SupportsModelRefresh: true, DefaultWireAPI: "chat_completions"},
}

var aiModelPresets = map[string][]AIModelDirectoryEntry{
	"deepseek": {aiModel("deepseek-chat", 64, false, true), aiModel("deepseek-reasoner", 64, true, true), aiModel("deepseek-v4-flash", 64, false, true)},
}
