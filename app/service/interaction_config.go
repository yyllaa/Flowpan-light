package service

import (
	"errors"
	"flowpan/app/core"
	"flowpan/app/p115"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	interactionStatusQueued      = "queued"
	interactionStatusRunning     = "running"
	interactionStatusSuccess     = "success"
	interactionStatusFailed      = "failed"
	interactionStatusSkipped     = "skipped"
	interactionStatusInterrupted = "interrupted"
	interactionResultModeTool    = "tool"
)

type wecomTokenCacheEntry struct {
	Token     string
	ExpiresAt time.Time
}

type wecomNewsImageCacheEntry struct {
	URL       string
	ExpiresAt time.Time
}

var (
	wecomTokenCacheMu      sync.Mutex
	wecomTokenCache        = map[string]wecomTokenCacheEntry{}
	wecomNewsImageCacheMu  sync.Mutex
	wecomNewsImageCache    = map[string]wecomNewsImageCacheEntry{}
	interactionHTTP        = newHTTPClientWithoutProxy(35 * time.Second)
	interactionRecoverOnce sync.Once
)

const (
	wecomNewsImageCacheTTL = 30 * 24 * time.Hour
	wecomNewsImageMaxCache = 1000
	wecomPKCS7BlockSize    = 32
	wecomCallbackPath      = "/api/interaction/wecom/callback"
	wecomCallbackExample   = "https://flowpan.example.com/api/interaction/wecom/callback"
)

type InteractionConfigPayload struct {
	Telegram  InteractionTelegramConfig `json:"telegram"`
	WeCom     InteractionWeComConfig    `json:"wecom"`
	Notify    InteractionNotifyConfig   `json:"notify"`
	Workflow  InteractionWorkflowConfig `json:"workflow"`
	Callback  InteractionCallbackInfo   `json:"callback"`
	UpdatedAt string                    `json:"updated_at,omitempty"`
}

type InteractionTelegramConfig struct {
	Enabled         bool   `json:"enabled"`
	BotToken        string `json:"bot_token,omitempty"`
	BotTokenSaved   bool   `json:"bot_token_saved,omitempty"`
	PollEnabled     bool   `json:"poll_enabled"`
	Allowed         string `json:"allowed"`
	NotifyChats     string `json:"notify_chats"`
	LastUpdateID    int64  `json:"last_update_id,omitempty"`
	LastUpdateSaved bool   `json:"last_update_saved,omitempty"`
}

type InteractionWeComConfig struct {
	Enabled             bool   `json:"enabled"`
	CorpID              string `json:"corp_id"`
	AgentID             string `json:"agent_id"`
	Secret              string `json:"secret,omitempty"`
	SecretSaved         bool   `json:"secret_saved,omitempty"`
	Token               string `json:"token,omitempty"`
	TokenSaved          bool   `json:"token_saved,omitempty"`
	EncodingAESKey      string `json:"encoding_aes_key,omitempty"`
	EncodingAESKeySaved bool   `json:"encoding_aes_key_saved,omitempty"`
	Allowed             string `json:"allowed"`
	NotifyTo            string `json:"notify_to"`
}

type InteractionNotifyConfig struct {
	LinkTask        bool `json:"link_task"`
	StrmFull        bool `json:"strm_full"`
	StrmIncremental bool `json:"strm_incremental"`
	Audiobook       bool `json:"audiobook"`
	Plugin          bool `json:"plugin"`
	EmbyAdded       bool `json:"emby_added"`
	EmbyDeleted     bool `json:"emby_deleted"`
	EmbyPlayback    bool `json:"emby_playback"`
	EmbyLogin       bool `json:"emby_login"`
}

type InteractionWorkflowConfig struct {
	TransferTargetPath string `json:"transfer_target_path"`
	RemoveRepeat       bool   `json:"remove_repeat"`
	AutoOrganize       bool   `json:"auto_organize"`
	StrmMode           string `json:"strm_mode"`
}

type InteractionCallbackInfo struct {
	BaseURL  string `json:"base_url"`
	WeComURL string `json:"wecom_url"`
}

type InteractionTask struct {
	ID                 int64  `json:"id"`
	Channel            string `json:"channel"`
	Sender             string `json:"sender"`
	RawText            string `json:"raw_text"`
	ParsedJSON         string `json:"parsed_json"`
	TargetPath         string `json:"target_path"`
	Status             string `json:"status"`
	Stage              string `json:"stage"`
	Message            string `json:"message"`
	LinkTransferTaskID int64  `json:"link_transfer_task_id,omitempty"`
	ResultMode         string `json:"result_mode,omitempty"`
	ErrorReason        string `json:"error_reason,omitempty"`
	OrganizeJSON       string `json:"organize_json,omitempty"`
	StrmJSON           string `json:"strm_json,omitempty"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

type InteractionInboundMessage struct {
	Channel string
	Sender  string
	ChatID  string
	DeptIDs []string
	Text    string
}

type InteractionNotifyEvent struct {
	Type          string
	Title         string
	Status        string
	Message       string
	ImageURL      string
	ImageFetchURL string
	LinkURL       string
	ImageMode     string
}

type InteractionTestRequest struct {
	Channel string `json:"channel"`
	Message string `json:"message"`
}

type InteractionTelegramUpdate struct {
	UpdateID    int64                       `json:"update_id"`
	Message     *InteractionTelegramMessage `json:"message"`
	ChannelPost *InteractionTelegramMessage `json:"channel_post"`
}

type InteractionTelegramMessage struct {
	MessageID int64  `json:"message_id"`
	Text      string `json:"text"`
	Caption   string `json:"caption"`
	Chat      struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	From *struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	} `json:"from"`
}

func (f *Flowpan) InteractionConfig(baseURL string) InteractionConfigPayload {
	cfg := f.Config()
	callbackBaseURL := strings.TrimRight(strings.TrimSpace(cfg.InteractionCallbackBaseURL), "/")
	wecomURL := wecomCallbackExample
	if callbackBaseURL != "" {
		wecomURL = callbackBaseURL + wecomCallbackPath
	}
	targetPath := p115.CleanPath(cfg.OrganizeSourcePath)
	if targetPath == "" {
		targetPath = defaultLinkTransferTargetPath
	}
	return InteractionConfigPayload{
		Telegram: InteractionTelegramConfig{
			Enabled:         cfg.InteractionTelegramEnabled,
			BotToken:        strings.TrimSpace(cfg.InteractionTelegramBotToken),
			BotTokenSaved:   strings.TrimSpace(cfg.InteractionTelegramBotToken) != "",
			PollEnabled:     cfg.InteractionTelegramPollEnabled,
			Allowed:         cfg.InteractionTelegramAllowed,
			NotifyChats:     cfg.InteractionTelegramNotifyChats,
			LastUpdateID:    interactionTelegramLastUpdate(f.paths),
			LastUpdateSaved: interactionTelegramLastUpdate(f.paths) > 0,
		},
		WeCom: InteractionWeComConfig{
			Enabled:             cfg.InteractionWeComEnabled,
			CorpID:              cfg.InteractionWeComCorpID,
			AgentID:             cfg.InteractionWeComAgentID,
			Secret:              strings.TrimSpace(cfg.InteractionWeComSecret),
			SecretSaved:         strings.TrimSpace(cfg.InteractionWeComSecret) != "",
			Token:               strings.TrimSpace(cfg.InteractionWeComToken),
			TokenSaved:          strings.TrimSpace(cfg.InteractionWeComToken) != "",
			EncodingAESKey:      strings.TrimSpace(cfg.InteractionWeComEncodingAESKey),
			EncodingAESKeySaved: strings.TrimSpace(cfg.InteractionWeComEncodingAESKey) != "",
			Allowed:             cfg.InteractionWeComAllowed,
			NotifyTo:            cfg.InteractionWeComNotifyTo,
		},
		Notify: InteractionNotifyConfig{
			LinkTask:        cfg.InteractionNotifyLinkTask,
			StrmFull:        cfg.InteractionNotifyStrmFull,
			StrmIncremental: cfg.InteractionNotifyStrmIncremental,
			Audiobook:       cfg.InteractionNotifyAudiobook,
			Plugin:          cfg.InteractionNotifyPlugin,
			EmbyAdded:       cfg.InteractionNotifyEmbyAdded,
			EmbyDeleted:     cfg.InteractionNotifyEmbyDeleted,
			EmbyPlayback:    cfg.InteractionNotifyEmbyPlayback,
			EmbyLogin:       cfg.InteractionNotifyEmbyLogin,
		},
		Workflow: InteractionWorkflowConfig{
			TransferTargetPath: targetPath,
			RemoveRepeat:       true,
			AutoOrganize:       true,
			StrmMode:           "incremental",
		},
		Callback: InteractionCallbackInfo{
			BaseURL:  callbackBaseURL,
			WeComURL: wecomURL,
		},
	}
}

func (f *Flowpan) SaveInteractionConfig(input InteractionConfigPayload) (InteractionConfigPayload, error) {
	callbackInput := strings.TrimSpace(input.Callback.BaseURL)
	if callbackInput == "" {
		callbackInput = strings.TrimSpace(input.Callback.WeComURL)
	}
	if strings.EqualFold(strings.TrimRight(callbackInput, "/"), strings.TrimRight(wecomCallbackExample, "/")) {
		callbackInput = ""
	}
	callbackBaseURL, err := normalizeInteractionCallbackBaseURL(callbackInput)
	if err != nil {
		return InteractionConfigPayload{}, err
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.InteractionTelegramEnabled = input.Telegram.Enabled
		if strings.TrimSpace(input.Telegram.BotToken) != "" || !input.Telegram.BotTokenSaved {
			cfg.InteractionTelegramBotToken = strings.TrimSpace(input.Telegram.BotToken)
		}
		cfg.InteractionTelegramPollEnabled = input.Telegram.PollEnabled
		cfg.InteractionTelegramAllowed = strings.TrimSpace(input.Telegram.Allowed)
		cfg.InteractionTelegramNotifyChats = strings.TrimSpace(input.Telegram.NotifyChats)
		cfg.InteractionWeComEnabled = input.WeCom.Enabled
		cfg.InteractionWeComCorpID = strings.TrimSpace(input.WeCom.CorpID)
		cfg.InteractionWeComAgentID = strings.TrimSpace(input.WeCom.AgentID)
		if strings.TrimSpace(input.WeCom.Secret) != "" || !input.WeCom.SecretSaved {
			cfg.InteractionWeComSecret = strings.TrimSpace(input.WeCom.Secret)
		}
		if strings.TrimSpace(input.WeCom.Token) != "" || !input.WeCom.TokenSaved {
			cfg.InteractionWeComToken = strings.TrimSpace(input.WeCom.Token)
		}
		if strings.TrimSpace(input.WeCom.EncodingAESKey) != "" || !input.WeCom.EncodingAESKeySaved {
			cfg.InteractionWeComEncodingAESKey = strings.TrimSpace(input.WeCom.EncodingAESKey)
		}
		cfg.InteractionWeComAllowed = strings.TrimSpace(input.WeCom.Allowed)
		cfg.InteractionWeComNotifyTo = strings.TrimSpace(input.WeCom.NotifyTo)
		cfg.InteractionCallbackBaseURL = callbackBaseURL
		cfg.InteractionNotifyLinkTask = input.Notify.LinkTask
		cfg.InteractionNotifyStrmFull = input.Notify.StrmFull
		cfg.InteractionNotifyStrmIncremental = input.Notify.StrmIncremental
		cfg.InteractionNotifyAudiobook = input.Notify.Audiobook
		cfg.InteractionNotifyPlugin = input.Notify.Plugin
		cfg.InteractionNotifyEmbyAdded = input.Notify.EmbyAdded
		cfg.InteractionNotifyEmbyDeleted = input.Notify.EmbyDeleted
		cfg.InteractionNotifyEmbyPlayback = input.Notify.EmbyPlayback
		cfg.InteractionNotifyEmbyLogin = input.Notify.EmbyLogin
	}); err != nil {
		return InteractionConfigPayload{}, err
	}
	return f.InteractionConfig(""), nil
}

func (f *Flowpan) interactionTransferTargetPath() string {
	targetPath := p115.CleanPath(f.Config().OrganizeSourcePath)
	if targetPath == "" {
		targetPath = defaultLinkTransferTargetPath
	}
	return targetPath
}
func normalizeInteractionCallbackBaseURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if index := strings.Index(value, wecomCallbackPath); index >= 0 {
		value = value[:index]
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("交互回调基础地址格式错误")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
	default:
		return "", errors.New("交互回调基础地址只支持 http/https")
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}
