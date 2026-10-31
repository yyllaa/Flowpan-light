package service

import (
	"encoding/json"
	"strconv"
	"strings"

	"flowpan/app/core"
)

const (
	defaultAITimeoutMS        = 30000
	defaultAISummaryTimeoutMS = 18000
	defaultAICooldownSeconds  = 90
)

type AIProviderConfig struct {
	Name                   string `json:"name"`
	Provider               string `json:"provider,omitempty"`
	BaseURLPreset          string `json:"base_url_preset,omitempty"`
	BaseURL                string `json:"base_url"`
	Model                  string `json:"model"`
	APIKey                 string `json:"api_key"`
	WireAPI                string `json:"wire_api"`
	ReasoningEffort        string `json:"reasoning_effort"`
	DisableResponseStorage bool   `json:"disable_response_storage"`
	UseProxy               bool   `json:"use_proxy"`
}

type AIConfigPayload struct {
	Provider                     string             `json:"provider,omitempty"`
	BaseURLPreset                string             `json:"base_url_preset,omitempty"`
	OpenAIBaseURL                string             `json:"openai_base_url"`
	OpenAIModel                  string             `json:"openai_model"`
	OpenAIAPIKey                 string             `json:"openai_api_key"`
	OpenAIWireAPI                string             `json:"openai_wire_api"`
	OpenAIReasoningEffort        string             `json:"openai_reasoning_effort"`
	OpenAIDisableResponseStorage bool               `json:"openai_disable_response_storage"`
	OpenAIUseProxy               bool               `json:"openai_use_proxy"`
	Primary                      AIProviderConfig   `json:"primary"`
	Fallbacks                    []AIProviderConfig `json:"fallbacks"`
	HTTPProxy                    string             `json:"http_proxy,omitempty"`
	TimeoutMS                    int                `json:"timeout_ms"`
	SummaryTimeoutMS             int                `json:"summary_timeout_ms"`
	CooldownSeconds              int                `json:"cooldown_seconds"`
}

func (f *Flowpan) AIConfig() AIConfigPayload {
	return aiConfigFromCoreConfig(f.Config())
}

func aiConfigFromCoreConfig(cfg core.Config) AIConfigPayload {
	payload := AIConfigPayload{
		OpenAIBaseURL:                strings.TrimSpace(cfg.OrganizeOpenAIBaseURL),
		OpenAIModel:                  strings.TrimSpace(cfg.OrganizeOpenAIModel),
		OpenAIAPIKey:                 strings.TrimSpace(cfg.OrganizeOpenAIAPIKey),
		Provider:                     normalizeAIProviderID(cfg.OrganizeAIProvider),
		BaseURLPreset:                strings.TrimSpace(cfg.OrganizeAIBaseURLPreset),
		OpenAIWireAPI:                normalizeOpenAIWireAPI(cfg.OrganizeOpenAIWireAPI),
		OpenAIReasoningEffort:        normalizeOpenAIReasoningEffort(cfg.OrganizeOpenAIReasoningEffort),
		OpenAIDisableResponseStorage: cfg.OrganizeOpenAIDisableResponseStorage,
		OpenAIUseProxy:               defaultAIUseProxy(cfg),
		HTTPProxy:                    strings.TrimSpace(cfg.HTTPProxy),
		TimeoutMS:                    normalizeAITimeoutMS(cfg.OrganizeAITimeoutMS, defaultAITimeoutMS),
		SummaryTimeoutMS:             normalizeAITimeoutMS(cfg.OrganizeAISummaryTimeoutMS, defaultAISummaryTimeoutMS),
		CooldownSeconds:              normalizeAICooldownSeconds(cfg.OrganizeAICooldownSeconds),
	}
	payload.Primary = normalizeAIProvider(AIProviderConfig{
		Name:                   "主 AI",
		Provider:               payload.Provider,
		BaseURLPreset:          payload.BaseURLPreset,
		BaseURL:                payload.OpenAIBaseURL,
		Model:                  payload.OpenAIModel,
		APIKey:                 payload.OpenAIAPIKey,
		WireAPI:                payload.OpenAIWireAPI,
		ReasoningEffort:        payload.OpenAIReasoningEffort,
		DisableResponseStorage: payload.OpenAIDisableResponseStorage,
		UseProxy:               payload.OpenAIUseProxy,
	})
	payload.Fallbacks = decodeAIProviderFallbacks(cfg.OrganizeAIFallbacksJSON)
	return normalizeAIConfig(payload)
}

func defaultAIUseProxy(cfg core.Config) bool {
	if cfg.OrganizeAIUseProxySet {
		return cfg.OrganizeAIUseProxy
	}
	return strings.TrimSpace(cfg.HTTPProxy) != "" && !isLocalAIBaseURL(cfg.OrganizeOpenAIBaseURL)
}

func isLocalAIBaseURL(baseURL string) bool {
	value := strings.ToLower(strings.TrimSpace(baseURL))
	return strings.Contains(value, "127.0.0.1") ||
		strings.Contains(value, "localhost") ||
		strings.Contains(value, "[::1]") ||
		strings.Contains(value, ":11434") ||
		strings.Contains(value, ":1234")
}

func (f *Flowpan) SaveAIConfig(payload AIConfigPayload) (AIConfigPayload, error) {
	cfg := normalizeAIConfig(payload)
	if err := f.updateConfig(func(current *core.Config) {
		savedFallbacks := decodeAIProviderFallbacks(current.OrganizeAIFallbacksJSON)
		if payload.Fallbacks == nil && len(savedFallbacks) > 0 {
			cfg.Fallbacks = savedFallbacks
		} else if len(cfg.Fallbacks) > 0 && len(savedFallbacks) > 0 {
			cfg.Fallbacks = mergeAIProviderSavedSecrets(cfg.Fallbacks, savedFallbacks)
		}
		if cfg.OpenAIBaseURL == "" {
			cfg.OpenAIBaseURL = strings.TrimRight(strings.TrimSpace(current.OrganizeOpenAIBaseURL), "/")
		}
		if cfg.OpenAIModel == "" {
			cfg.OpenAIModel = strings.TrimSpace(current.OrganizeOpenAIModel)
		}
		if cfg.OpenAIAPIKey == "" {
			cfg.OpenAIAPIKey = strings.TrimSpace(current.OrganizeOpenAIAPIKey)
		}
		if strings.TrimSpace(payload.OpenAIWireAPI) == "" {
			cfg.OpenAIWireAPI = normalizeOpenAIWireAPI(current.OrganizeOpenAIWireAPI)
		}
		if strings.TrimSpace(payload.OpenAIReasoningEffort) == "" {
			cfg.OpenAIReasoningEffort = normalizeOpenAIReasoningEffort(current.OrganizeOpenAIReasoningEffort)
		}
		if cfg.TimeoutMS <= 0 {
			cfg.TimeoutMS = normalizeAITimeoutMS(current.OrganizeAITimeoutMS, defaultAITimeoutMS)
		}
		if cfg.SummaryTimeoutMS <= 0 {
			cfg.SummaryTimeoutMS = normalizeAITimeoutMS(current.OrganizeAISummaryTimeoutMS, defaultAISummaryTimeoutMS)
		}
		if cfg.CooldownSeconds <= 0 {
			cfg.CooldownSeconds = normalizeAICooldownSeconds(current.OrganizeAICooldownSeconds)
		}

		current.OrganizeOpenAIBaseURL = cfg.OpenAIBaseURL
		current.OrganizeOpenAIModel = cfg.OpenAIModel
		current.OrganizeOpenAIAPIKey = cfg.OpenAIAPIKey
		current.OrganizeOpenAIWireAPI = cfg.OpenAIWireAPI
		current.OrganizeOpenAIReasoningEffort = cfg.OpenAIReasoningEffort
		current.OrganizeOpenAIDisableResponseStorage = cfg.OpenAIDisableResponseStorage
		current.OrganizeAIUseProxy = cfg.OpenAIUseProxy
		current.OrganizeAIUseProxySet = true
		current.OrganizeAIProvider = cfg.Provider
		current.OrganizeAIBaseURLPreset = cfg.BaseURLPreset
		current.OrganizeAIFallbacksJSON = encodeAIProviderFallbacks(cfg.Fallbacks)
		current.OrganizeAITimeoutMS = cfg.TimeoutMS
		current.OrganizeAISummaryTimeoutMS = cfg.SummaryTimeoutMS
		current.OrganizeAICooldownSeconds = cfg.CooldownSeconds

	}); err != nil {
		return AIConfigPayload{}, err
	}
	return f.AIConfig(), nil
}

func mergeAIProviderSavedSecrets(incoming []AIProviderConfig, saved []AIProviderConfig) []AIProviderConfig {
	out := make([]AIProviderConfig, 0, len(incoming))
	usedSaved := map[int]bool{}
	for index, provider := range incoming {
		provider = normalizeAIProvider(provider)
		if provider.APIKey == "" {
			if matchIndex := findSavedAIProvider(provider, saved, usedSaved, index); matchIndex >= 0 {
				provider.APIKey = saved[matchIndex].APIKey
				usedSaved[matchIndex] = true
			}
		}
		out = append(out, provider)
	}
	return normalizeAIProviders(out)
}

func findSavedAIProvider(provider AIProviderConfig, saved []AIProviderConfig, used map[int]bool, preferredIndex int) int {
	matches := func(candidate AIProviderConfig) bool {
		candidate = normalizeAIProvider(candidate)
		nameOK := provider.Name == "" || candidate.Name == "" || strings.EqualFold(provider.Name, candidate.Name)
		return nameOK && provider.BaseURL == candidate.BaseURL && provider.Model == candidate.Model && provider.WireAPI == candidate.WireAPI
	}
	if preferredIndex >= 0 && preferredIndex < len(saved) && !used[preferredIndex] && matches(saved[preferredIndex]) {
		return preferredIndex
	}
	for index, candidate := range saved {
		if used[index] {
			continue
		}
		if matches(candidate) {
			return index
		}
	}
	return -1
}

func normalizeAIConfig(payload AIConfigPayload) AIConfigPayload {
	primary := normalizeAIProvider(payload.Primary)
	if primary.BaseURL == "" && primary.Model == "" && primary.APIKey == "" {
		primary = normalizeAIProvider(AIProviderConfig{
			Name:                   "主 AI",
			Provider:               payload.Provider,
			BaseURLPreset:          payload.BaseURLPreset,
			BaseURL:                payload.OpenAIBaseURL,
			Model:                  payload.OpenAIModel,
			APIKey:                 payload.OpenAIAPIKey,
			WireAPI:                payload.OpenAIWireAPI,
			ReasoningEffort:        payload.OpenAIReasoningEffort,
			DisableResponseStorage: payload.OpenAIDisableResponseStorage,
			UseProxy:               payload.OpenAIUseProxy,
		})
	}
	if primary.Name == "" {
		primary.Name = "主 AI"
	}
	if primary.Provider == "" {
		primary.Provider = normalizeAIProviderID(payload.Provider)
	}
	if primary.BaseURLPreset == "" {
		primary.BaseURLPreset = strings.TrimSpace(payload.BaseURLPreset)
	}
	out := AIConfigPayload{
		Provider:                     primary.Provider,
		BaseURLPreset:                primary.BaseURLPreset,
		OpenAIBaseURL:                strings.TrimRight(strings.TrimSpace(payload.OpenAIBaseURL), "/"),
		OpenAIModel:                  strings.TrimSpace(payload.OpenAIModel),
		OpenAIAPIKey:                 strings.TrimSpace(payload.OpenAIAPIKey),
		OpenAIWireAPI:                normalizeOpenAIWireAPI(payload.OpenAIWireAPI),
		OpenAIReasoningEffort:        normalizeOpenAIReasoningEffort(payload.OpenAIReasoningEffort),
		OpenAIDisableResponseStorage: payload.OpenAIDisableResponseStorage,
		OpenAIUseProxy:               payload.OpenAIUseProxy,
		Primary:                      primary,
		Fallbacks:                    normalizeAIProviders(payload.Fallbacks),
		HTTPProxy:                    strings.TrimSpace(payload.HTTPProxy),
		TimeoutMS:                    normalizeAITimeoutMS(payload.TimeoutMS, defaultAITimeoutMS),
		SummaryTimeoutMS:             normalizeAITimeoutMS(payload.SummaryTimeoutMS, defaultAISummaryTimeoutMS),
		CooldownSeconds:              normalizeAICooldownSeconds(payload.CooldownSeconds),
	}
	out.OpenAIBaseURL = primary.BaseURL
	out.OpenAIModel = primary.Model
	out.OpenAIAPIKey = primary.APIKey
	out.OpenAIWireAPI = primary.WireAPI
	out.OpenAIReasoningEffort = primary.ReasoningEffort
	out.OpenAIDisableResponseStorage = primary.DisableResponseStorage
	out.OpenAIUseProxy = primary.UseProxy
	return out
}

func normalizeAIProvider(provider AIProviderConfig) AIProviderConfig {
	return AIProviderConfig{
		Name:                   strings.TrimSpace(provider.Name),
		Provider:               normalizeAIProviderID(provider.Provider),
		BaseURLPreset:          strings.TrimSpace(provider.BaseURLPreset),
		BaseURL:                strings.TrimRight(strings.TrimSpace(provider.BaseURL), "/"),
		Model:                  strings.TrimSpace(provider.Model),
		APIKey:                 strings.TrimSpace(provider.APIKey),
		WireAPI:                normalizeOpenAIWireAPI(provider.WireAPI),
		ReasoningEffort:        normalizeOpenAIReasoningEffort(provider.ReasoningEffort),
		DisableResponseStorage: provider.DisableResponseStorage,
		UseProxy:               provider.UseProxy,
	}
}

func normalizeAIProviders(providers []AIProviderConfig) []AIProviderConfig {
	out := make([]AIProviderConfig, 0, len(providers))
	for index, provider := range providers {
		provider = normalizeAIProvider(provider)
		if provider.BaseURL == "" && provider.Model == "" && provider.APIKey == "" {
			continue
		}
		if provider.Name == "" {
			provider.Name = "备用 AI " + strconv.Itoa(index+1)
		}
		out = append(out, provider)
	}
	return out
}

func (cfg AIConfigPayload) providers() []AIProviderConfig {
	cfg = normalizeAIConfig(cfg)
	providers := make([]AIProviderConfig, 0, 1+len(cfg.Fallbacks))
	if aiProviderConfigured(cfg.Primary) {
		providers = append(providers, cfg.Primary)
	}
	for _, provider := range cfg.Fallbacks {
		if aiProviderConfigured(provider) {
			providers = append(providers, provider)
		}
	}
	return providers
}

func aiProviderConfigured(provider AIProviderConfig) bool {
	return strings.TrimSpace(provider.APIKey) != "" &&
		strings.TrimSpace(provider.BaseURL) != "" &&
		strings.TrimSpace(provider.Model) != ""
}

func decodeAIProviderFallbacks(raw string) []AIProviderConfig {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var providers []AIProviderConfig
	if err := json.Unmarshal([]byte(raw), &providers); err != nil {
		return nil
	}
	return normalizeAIProviders(providers)
}

func encodeAIProviderFallbacks(providers []AIProviderConfig) string {
	providers = normalizeAIProviders(providers)
	if len(providers) == 0 {
		return ""
	}
	data, err := json.Marshal(providers)
	if err != nil {
		return ""
	}
	return string(data)
}

func normalizeAITimeoutMS(value int, fallback int) int {
	if fallback <= 0 {
		fallback = defaultAITimeoutMS
	}
	if value <= 0 {
		return fallback
	}
	if value < 3000 {
		return 3000
	}
	if value > 120000 {
		return 120000
	}
	return value
}

func normalizeAICooldownSeconds(value int) int {
	if value <= 0 {
		return defaultAICooldownSeconds
	}
	if value > 3600 {
		return 3600
	}
	return value
}

func normalizeOpenAIWireAPI(value string) string {
	return core.NormalizeOpenAIWireAPI(value)
}

func normalizeOpenAIReasoningEffort(value string) string {
	return core.NormalizeOpenAIReasoningEffort(value)
}

func normalizeAIStatus(status string) string {
	return core.NormalizeAIStatus(status)
}
