package core

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
)

const (
	DefaultAudiobookScanMinutes   = 20
	AudiobookScanMinMinutes       = 5
	AudiobookScanMaxMinutes       = 1440
	DefaultDevice                 = "alipaymini"
	DefaultStrmExts               = "mp4,mkv,avi,mov,wmv,flv,ts,iso,m2ts,rmvb,m4v"
	EmbyProxyPort                 = 8081
	EmbyModeRedirect              = "redirect"
	EmbyModeProxy                 = "proxy"
	EmbyModeInherit               = "inherit"
	EmbyModeDisabled              = "disabled"
	EmbyDashboardDefaultItemLimit = 16
	EmbyDashboardMaxItemLimit     = 64
)

const DefaultOrganizeCategoryRules = `# 配置电影的分类策略
movie:
  动画电影:
    genre_ids: "16"
  华语电影:
    origin_country: "CN,TW,HK"
  外语电影: {}

# 配置电视剧的分类策略
tv:
  儿童:
    genre_ids: "10762"
  国漫:
    genre_ids: "16"
    origin_country: "CN,TW,HK"
  日番:
    genre_ids: "16"
    origin_country: "JP"
  纪录片:
    genre_ids: "99"
  综艺:
    genre_ids: "10764,10767"
  国产剧:
    origin_country: "CN,TW,HK"
  欧美剧:
    origin_country: "US,FR,GB,DE,ES,IT,NL,PT,RU,UK"
  日韩剧:
    origin_country: "JP,KP,KR,TH,IN,SG"
  其它: {}
`

const DefaultOrganizeTidyRules = `电影洗版策略:
  mode: replace
  media_type: movie
  priority_level:
    - resource_pix: "2160p,4k"
      resource_source: "BluRay"
      resource_effect: "DV,HDR"
    - resource_pix: "2160p,4k"
      resource_source: "BluRay"
    - resource_pix: "2160p,4k"
      resource_source: "WEB-DL"
      resource_effect: "DV,HDR"
    - resource_team: "WiKi"
    - resource_pix: "1080p"
      resource_source: "BluRay"
    - resource_pix: "2160p,4k"
      resource_source: "WEB-DL"
    - resource_pix: "1080p"

剧集洗版策略:
  mode: replace
  media_type: tv
  priority_level:
    - resource_pix: "2160p,4k"
      resource_source: "BluRay"
      resource_effect: "DV,HDR"
    - resource_pix: "2160p,4k"
      resource_source: "BluRay"
    - resource_pix: "2160p,4k"
      resource_source: "WEB-DL"
      resource_effect: "DV,HDR"
    - resource_pix: "1080p"
      resource_source: "BluRay"
    - resource_pix: "2160p,4k"
      resource_source: "WEB-DL"
    - resource_pix: "1080p"

电影共存策略:
  media_type: movie
  mode: coexist

剧集跳过策略:
  media_type: tv
  mode: skip
`

var obsoleteConfigKeys = []string{
	"emby_direct_preheat",
	"interaction_transfer_target_path",
	"organize_after_transfer",
	"plugin_sub115_enabled",
	"strm_download_media_exts",
}

type Config struct {
	AudiobookCloudEnabled        bool   `json:"audiobook_cloud_enabled"`
	AudiobookCloudPath           string `json:"audiobook_cloud_path"`
	AudiobookEnabled             bool   `json:"audiobook_enabled"`
	AudiobookRoot                string `json:"audiobook_root"`
	AudiobookScanIntervalMinutes int    `json:"audiobook_scan_interval_minutes"`
	AudiobookHideAuthors         bool   `json:"audiobook_hide_authors"`

	CookieFilePath                       string                 `json:"cookie_file_path"`
	CookieString                         string                 `json:"cookie_string"`
	Device                               string                 `json:"device"`
	APIWaitTime                          float64                `json:"api_wait_time"`
	HTTPProxy                            string                 `json:"http_proxy"`
	AuthUsername                         string                 `json:"auth_username"`
	AuthPasswordHash                     string                 `json:"auth_password_hash"`
	ExternalAPIEnabled                   bool                   `json:"external_api_enabled"`
	ExternalAPIToken                     string                 `json:"external_api_token"`
	ExternalAPIScopes                    string                 `json:"external_api_scopes"`
	UseOpenAPI                           bool                   `json:"use_open_api"`
	FileBrowserOpenScope                 string                 `json:"file_browser_open_scope,omitempty"`
	OpenAppID                            int64                  `json:"open_app_id"`
	OpenAccessToken                      string                 `json:"open_access_token"`
	OpenRefreshToken                     string                 `json:"open_refresh_token"`
	OpenTokenUpdatedAt                   int64                  `json:"open_token_updated_at"`
	Sub115Enabled                        bool                   `json:"sub115_enabled"`
	Sub115CookieFilePath                 string                 `json:"sub115_cookie_file_path"`
	Sub115CookieString                   string                 `json:"sub115_cookie_string"`
	Sub115Device                         string                 `json:"sub115_device"`
	Sub115ReceivePath                    string                 `json:"sub115_receive_path"`
	Sub115ReceiveCID                     int64                  `json:"sub115_receive_cid"`
	Sub115PoolAccounts                   string                 `json:"sub115_pool_accounts"`
	Sub115PoolRules                      string                 `json:"sub115_pool_rules"`
	StrmEnabled                          bool                   `json:"strm_enabled"`
	StrmLocalPath                        string                 `json:"strm_local_path"`
	StrmPanPath                          string                 `json:"strm_pan_path"`
	StrmMediaExts                        string                 `json:"strm_media_exts"`
	StrmDownloadSubtitles                bool                   `json:"strm_download_subtitles"`
	StrmDownloadMetadata                 bool                   `json:"strm_download_metadata"`
	StrmDownloadImages                   bool                   `json:"strm_download_images"`
	StrmRequestInterval                  float64                `json:"strm_request_interval"`
	StrmIncrementalIntervalMinutes       int                    `json:"strm_incremental_interval_minutes"`
	StrmEventNotifyToken                 string                 `json:"strm_event_notify_token"`
	StrmInternalBaseURL                  string                 `json:"strm_internal_base_url"`
	StrmURLFormat                        string                 `json:"strm_url_format"`
	StrmURLEncode                        bool                   `json:"strm_url_encode"`
	StrmCleanOnPanPathChange             bool                   `json:"strm_clean_on_pan_path_change"`
	FNTVEnabled                          bool                   `json:"fntv_enabled"`
	FNTVTargetURL                        string                 `json:"fntv_target_url"`
	FNTVPort                             int                    `json:"fntv_port"`
	EmbyEnabled                          bool                   `json:"emby_enabled"`
	EmbyTargetURL                        string                 `json:"emby_target_url"`
	EmbyAPIKey                           string                 `json:"emby_api_key"`
	EmbyPlaybackMode                     string                 `json:"emby_playback_mode"`
	EmbyUserPlaybackRules                []EmbyUserPlaybackRule `json:"emby_user_playback_rules"`
	EmbyBypassLavfProbe                  bool                   `json:"emby_bypass_lavf_probe"`
	EmbyPort                             int                    `json:"emby_port"`
	EmbyNotifyToken                      string                 `json:"emby_notify_token"`
	EmbyDashboardRecentWatchedLimit      int                    `json:"emby_dashboard_recent_watched_limit"`
	EmbyDashboardRecentlyAddedLimit      int                    `json:"emby_dashboard_recently_added_limit"`
	Plugin115RecycleScheduleEnabled      bool                   `json:"plugin115_recycle_schedule_enabled"`
	Plugin115RecycleScheduleTime         string                 `json:"plugin115_recycle_schedule_time"`
	Plugin115RecycleScheduleDays         int                    `json:"plugin115_recycle_schedule_days"`
	Plugin115RecycleScheduleAccounts     string                 `json:"plugin115_recycle_schedule_accounts"`
	Plugin115RecycleSchedulePassword     string                 `json:"plugin115_recycle_schedule_password"`
	Plugin115RecycleMainPassword         string                 `json:"plugin115_recycle_main_password"`
	Plugin115RecycleSubPassword          string                 `json:"plugin115_recycle_sub_password"`
	Plugin115SignScheduleEnabled         bool                   `json:"plugin115_sign_schedule_enabled"`
	Plugin115SignScheduleTime            string                 `json:"plugin115_sign_schedule_time"`
	Plugin115SignScheduleAccounts        string                 `json:"plugin115_sign_schedule_accounts"`
	Plugin115RecycleEnabled              bool                   `json:"plugin115_recycle_enabled"`
	Plugin115SignEnabled                 bool                   `json:"plugin115_sign_enabled"`
	PluginRE0Config                      string                 `json:"plugin_re0_config"`
	Plugin115FolderCleanEnabled          bool                   `json:"plugin115_folder_clean_enabled"`
	PluginWallpaperEnabled               bool                   `json:"plugin_wallpaper_enabled"`
	PluginWallpaperSource                string                 `json:"plugin_wallpaper_source"`
	PluginWallpaperIntervalSeconds       int                    `json:"plugin_wallpaper_interval_seconds"`
	Plugin115FolderCleanItems            string                 `json:"plugin115_folder_clean_items"`
	TransferTargetPath                   string                 `json:"transfer_target_path"`
	TransferTargetCID                    string                 `json:"transfer_target_cid"`
	TransferRemoveRepeat                 bool                   `json:"transfer_remove_repeat"`
	TransferAutoOrganize                 bool                   `json:"transfer_auto_organize"`
	InteractionTelegramEnabled           bool                   `json:"interaction_telegram_enabled"`
	InteractionTelegramBotToken          string                 `json:"interaction_telegram_bot_token"`
	InteractionTelegramPollEnabled       bool                   `json:"interaction_telegram_poll_enabled"`
	InteractionTelegramAllowed           string                 `json:"interaction_telegram_allowed"`
	InteractionTelegramNotifyChats       string                 `json:"interaction_telegram_notify_chats"`
	InteractionWeComEnabled              bool                   `json:"interaction_wecom_enabled"`
	InteractionWeComCorpID               string                 `json:"interaction_wecom_corp_id"`
	InteractionWeComAgentID              string                 `json:"interaction_wecom_agent_id"`
	InteractionWeComSecret               string                 `json:"interaction_wecom_secret"`
	InteractionWeComToken                string                 `json:"interaction_wecom_token"`
	InteractionWeComEncodingAESKey       string                 `json:"interaction_wecom_encoding_aes_key"`
	InteractionWeComAllowed              string                 `json:"interaction_wecom_allowed"`
	InteractionWeComNotifyTo             string                 `json:"interaction_wecom_notify_to"`
	InteractionCallbackBaseURL           string                 `json:"interaction_callback_base_url"`
	InteractionNotifyLinkTask            bool                   `json:"interaction_notify_link_task"`
	InteractionNotifyStrmFull            bool                   `json:"interaction_notify_strm_full"`
	InteractionNotifyStrmIncremental     bool                   `json:"interaction_notify_strm_incremental"`
	InteractionNotifyAudiobook           bool                   `json:"interaction_notify_audiobook"`
	InteractionNotifyPlugin              bool                   `json:"interaction_notify_plugin"`
	InteractionNotifyEmbyAdded           bool                   `json:"interaction_notify_emby_added"`
	InteractionNotifyEmbyDeleted         bool                   `json:"interaction_notify_emby_deleted"`
	InteractionNotifyEmbyPlayback        bool                   `json:"interaction_notify_emby_playback"`
	InteractionNotifyEmbyLogin           bool                   `json:"interaction_notify_emby_login"`
	OrganizeSourcePath                   string                 `json:"organize_source_path"`
	OrganizeSourceCID                    string                 `json:"organize_source_cid"`
	OrganizeMoviePath                    string                 `json:"organize_movie_path"`
	OrganizeTVPath                       string                 `json:"organize_tv_path"`
	OrganizeExistingPath                 string                 `json:"organize_existing_path"`
	OrganizeExistingCID                  string                 `json:"organize_existing_cid"`
	OrganizeFailedPath                   string                 `json:"organize_failed_path"`
	OrganizeFailedCID                    string                 `json:"organize_failed_cid"`
	OrganizeRedundantPath                string                 `json:"organize_redundant_path"`
	OrganizeRedundantCID                 string                 `json:"organize_redundant_cid"`
	OrganizeMediaExts                    string                 `json:"organize_media_exts"`
	OrganizeSidecarExts                  string                 `json:"organize_sidecar_exts"`
	OrganizeMinVideoSizeMB               float64                `json:"organize_min_video_size_mb"`
	OrganizeMovieDirRule                 string                 `json:"organize_movie_dir_rule"`
	OrganizeMovieFileRule                string                 `json:"organize_movie_file_rule"`
	OrganizeTVDirRule                    string                 `json:"organize_tv_dir_rule"`
	OrganizeTVSeasonDirRule              string                 `json:"organize_tv_season_dir_rule"`
	OrganizeTVFileRule                   string                 `json:"organize_tv_file_rule"`
	OrganizeCategoryRules                string                 `json:"organize_category_rules"`
	OrganizeTidyRules                    string                 `json:"organize_tidy_rules"`
	OrganizeTidyNoRecordAction           string                 `json:"organize_tidy_no_record_action"`
	OrganizeCustomWords                  string                 `json:"organize_custom_words"`
	OrganizeCustomRegex                  string                 `json:"organize_custom_regex"`
	OrganizeTMDBDomain                   string                 `json:"organize_tmdb_domain"`
	OrganizeTMDBImageDomain              string                 `json:"organize_tmdb_image_domain"`
	OrganizeTMDBAPIKey                   string                 `json:"organize_tmdb_api_key"`
	OrganizeTMDBLanguage                 string                 `json:"organize_tmdb_language"`
	OrganizeGPTStatus                    string                 `json:"organize_gpt_status"`
	OrganizeOpenAIBaseURL                string                 `json:"organize_openai_base_url"`
	OrganizeOpenAIModel                  string                 `json:"organize_openai_model"`
	OrganizeOpenAIAPIKey                 string                 `json:"organize_openai_api_key"`
	OrganizeOpenAIWireAPI                string                 `json:"organize_openai_wire_api"`
	OrganizeOpenAIReasoningEffort        string                 `json:"organize_openai_reasoning_effort"`
	OrganizeOpenAIDisableResponseStorage bool                   `json:"organize_openai_disable_response_storage"`
	OrganizeAIUseProxy                   bool                   `json:"organize_ai_use_proxy"`
	OrganizeAIUseProxySet                bool                   `json:"organize_ai_use_proxy_set"`
	OrganizeAIProvider                   string                 `json:"organize_ai_provider"`
	OrganizeAIBaseURLPreset              string                 `json:"organize_ai_base_url_preset"`
	OrganizeAIFallbacksJSON              string                 `json:"organize_ai_fallbacks_json"`
	OrganizeAITimeoutMS                  int                    `json:"organize_ai_timeout_ms"`
	OrganizeAISummaryTimeoutMS           int                    `json:"organize_ai_summary_timeout_ms"`
	OrganizeAICooldownSeconds            int                    `json:"organize_ai_cooldown_seconds"`
}

type EmbyUserPlaybackRule struct {
	UserID   string `json:"user_id"`
	UserName string `json:"user_name,omitempty"`
	Mode     string `json:"mode"`
}

func NormalizeEmbyUserPlaybackMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case EmbyModeRedirect:
		return EmbyModeRedirect
	case EmbyModeProxy:
		return EmbyModeProxy
	case EmbyModeDisabled:
		return EmbyModeDisabled
	default:
		return EmbyModeInherit
	}
}

func NormalizeEmbyUserPlaybackRules(rules []EmbyUserPlaybackRule) []EmbyUserPlaybackRule {
	if len(rules) == 0 {
		return nil
	}
	result := make([]EmbyUserPlaybackRule, 0, len(rules))
	indexByUserID := make(map[string]int, len(rules))
	for _, rule := range rules {
		userID := strings.TrimSpace(rule.UserID)
		if userID == "" {
			continue
		}
		normalized := EmbyUserPlaybackRule{
			UserID:   userID,
			UserName: strings.TrimSpace(rule.UserName),
			Mode:     NormalizeEmbyUserPlaybackMode(rule.Mode),
		}
		if index, ok := indexByUserID[strings.ToLower(userID)]; ok {
			result[index] = normalized
			continue
		}
		indexByUserID[strings.ToLower(userID)] = len(result)
		result = append(result, normalized)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func ResolveEmbyPlaybackMode(cfg Config, userID string) (string, string) {
	globalMode := cfg.EmbyPlaybackMode
	if globalMode != EmbyModeProxy {
		globalMode = EmbyModeRedirect
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return globalMode, "global"
	}
	for _, rule := range cfg.EmbyUserPlaybackRules {
		if !strings.EqualFold(strings.TrimSpace(rule.UserID), userID) {
			continue
		}
		switch mode := NormalizeEmbyUserPlaybackMode(rule.Mode); mode {
		case EmbyModeRedirect, EmbyModeProxy, EmbyModeDisabled:
			return mode, "user-rule"
		default:
			return globalMode, "user-inherit"
		}
	}
	return globalMode, "global"
}

type Paths struct {
	// CloudIndexFile allows independent consumers to reuse the index implementation.
	CloudIndexFile string
	Root           string
	ConfigDir      string
	LogsDir        string
	MediaDir       string
	WebDir         string
	ConfigFile     string
	CookiesFile    string
}

func projectRoot() string {
	if root := strings.TrimSpace(os.Getenv("FLOWPAN_ROOT")); root != "" {
		root = filepath.Clean(root)
		if !(looksLikeContainerRuntime() && root == string(filepath.Separator)) {
			return root
		}
	}
	if looksLikeContainerRuntime() {
		if info, err := os.Stat("/app/web"); err == nil && info.IsDir() {
			return "/app"
		}
	}
	_, filename, _, ok := runtime.Caller(0)
	if ok {
		return filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func DefaultHome() string {
	if home := os.Getenv("FLOWPAN_HOME"); home != "" {
		return normalizeContainerDataDir("config", home)
	}
	if isContainerRuntime() {
		return "/config"
	}
	return filepath.Join(projectRoot(), "config")
}

func NewPaths(home string) (Paths, error) {
	root := projectRoot()
	if home == "" {
		home = DefaultHome()
	} else {
		home = normalizeContainerDataDir("config", home)
	}
	configDir, err := filepath.Abs(home)
	if err != nil {
		return Paths{}, err
	}
	paths := Paths{
		Root:        root,
		ConfigDir:   configDir,
		LogsDir:     defaultDataDir("logs", "FLOWPAN_LOGS_DIR", root),
		MediaDir:    defaultDataDir("media", "FLOWPAN_MEDIA_DIR", root),
		WebDir:      filepath.Join(root, "web"),
		ConfigFile:  filepath.Join(configDir, "config.db"),
		CookiesFile: filepath.Join(configDir, "115-cookies.txt"),
	}
	for _, dir := range []string{paths.ConfigDir, paths.LogsDir, paths.MediaDir, paths.WebDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Paths{}, err
		}
	}
	return paths, nil
}

func defaultDataDir(name string, envName string, root string) string {
	if env := strings.TrimSpace(os.Getenv(envName)); env != "" {
		return normalizeContainerDataDir(name, env)
	}
	if isContainerRuntime() {
		return "/" + name
	}
	return filepath.Join(root, name)
}

func isContainerRuntime() bool {
	if looksLikeContainerRuntime() {
		return true
	}
	return filepath.Clean(projectRoot()) == "/app"
}

func looksLikeContainerRuntime() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if strings.TrimSpace(os.Getenv("FLOWPAN_CONTAINER")) == "1" {
		return true
	}
	return false
}

func normalizeContainerDataDir(name string, value string) string {
	return normalizeContainerDataDirValue(name, value, looksLikeContainerRuntime())
}

func normalizeContainerDataDirValue(name string, value string, inContainer bool) string {
	value = filepath.Clean(strings.TrimSpace(value))
	if !inContainer {
		return value
	}
	if value == filepath.Clean("/app/"+name) {
		return "/" + name
	}
	return value
}

func LoadConfig(paths Paths) (Config, error) {
	cfg := defaultConfig(paths)
	db, err := openConfigDB(paths)
	if err != nil {
		return Config{}, err
	}
	defer func() { _ = db.Close() }()
	if err := removeObsoleteConfigKeys(db); err != nil {
		return Config{}, err
	}

	values, err := loadConfigValues(db)
	if err != nil {
		return Config{}, err
	}
	applyConfigValues(&cfg, values)
	return normalizeConfig(paths, cfg), nil
}

func SaveConfig(paths Paths, cfg Config) error {
	cfg = normalizeConfig(paths, cfg)
	db, err := openConfigDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	values, err := loadConfigValues(db)
	if err != nil {
		return err
	}
	if cfg.AuthUsername == "" {
		cfg.AuthUsername = strings.TrimSpace(values["auth_username"])
	}
	if cfg.AuthPasswordHash == "" {
		cfg.AuthPasswordHash = strings.TrimSpace(values["auth_password_hash"])
	}
	return saveConfigValues(db, cfg)
}

func removeObsoleteConfigKeys(db *sql.DB) error {
	for _, key := range obsoleteConfigKeys {
		if _, err := db.Exec(`DELETE FROM config WHERE key = ?`, key); err != nil {
			return err
		}
	}
	return nil
}

func NormalizeEmbyDashboardItemLimit(value int) int {
	if value <= 0 {
		return EmbyDashboardDefaultItemLimit
	}
	if value > EmbyDashboardMaxItemLimit {
		return EmbyDashboardMaxItemLimit
	}
	return value
}

const DefaultExternalAPIScopes = "read,write,upload,delete"

func NormalizeExternalAPIScopes(value string) string {
	seen := map[string]bool{}
	ordered := make([]string, 0, 4)
	for _, part := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' || r == '|'
	}) {
		scope := strings.ToLower(strings.TrimSpace(part))
		switch scope {
		case "admin":
			return "admin"
		case "read", "write", "upload", "delete":
			if !seen[scope] {
				seen[scope] = true
				ordered = append(ordered, scope)
			}
		}
	}
	return strings.Join(ordered, ",")
}

func saveConfigValues(db *sql.DB, cfg Config) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO config(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer func() { _ = stmt.Close() }()

	for key, value := range configValues(cfg) {
		if _, err := stmt.Exec(key, value); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	for _, key := range obsoleteConfigKeys {
		if _, err := tx.Exec(`DELETE FROM config WHERE key = ?`, key); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func openConfigDB(paths Paths) (*sql.DB, error) {
	db, err := OpenSQLiteDB(paths.ConfigFile, SQLiteBusyNormalMS)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS config (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func loadConfigValues(db *sql.DB) (map[string]string, error) {
	rows, err := db.Query(`SELECT key, value FROM config`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	values := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, rows.Err()
}

func defaultConfig(paths Paths) Config {
	return Config{
		CookieFilePath:                   paths.CookiesFile,
		Device:                           DefaultDevice,
		Sub115CookieFilePath:             filepath.Join(paths.ConfigDir, "115-sub-cookies.txt"),
		Sub115Device:                     DefaultDevice,
		Sub115ReceivePath:                "/FlowpanSub115",
		APIWaitTime:                      1,
		StrmMediaExts:                    DefaultStrmExts,
		StrmRequestInterval:              1.5,
		EmbyDashboardRecentWatchedLimit:  EmbyDashboardDefaultItemLimit,
		EmbyDashboardRecentlyAddedLimit:  EmbyDashboardDefaultItemLimit,
		Plugin115RecycleScheduleTime:     "0 30 3 * * *",
		Plugin115RecycleScheduleAccounts: "main",
		Plugin115SignScheduleTime:        "0 0 8 * * *",
		Plugin115SignScheduleAccounts:    "main",
		PluginWallpaperEnabled:           true,
		PluginWallpaperSource:            "rotate",
		PluginWallpaperIntervalSeconds:   60,
		TransferTargetPath:               "/FlowpanTransfer",
		TransferRemoveRepeat:             true,
		InteractionNotifyLinkTask:        true,
		InteractionNotifyStrmFull:        true,
		InteractionNotifyStrmIncremental: true,
		InteractionNotifyAudiobook:       true,
		InteractionNotifyPlugin:          true,
		InteractionNotifyEmbyAdded:       true,
		InteractionNotifyEmbyDeleted:     true,
		InteractionNotifyEmbyPlayback:    true,
		InteractionNotifyEmbyLogin:       true,
		OrganizeSourcePath:               "/FlowpanTransfer",
		OrganizeMoviePath:                "/电影",
		OrganizeTVPath:                   "/剧集",
		OrganizeExistingPath:             "/已存在",
		OrganizeFailedPath:               "/整理失败",
		OrganizeRedundantPath:            "/冗余数据",
		OrganizeMediaExts:                DefaultStrmExts,
		OrganizeSidecarExts:              "srt,ass,ssa,sub,idx,sup,vtt,lrc,smi,sami,ttml,dfxp,stl,scc,mcc,cap,sbv,usf,rt,aqt,jss,mpl,mpl2,pjs,psb,mks",
		OrganizeMovieDirRule:             "{{title}}{% if year %} ({{year}}){% endif %}",
		OrganizeMovieFileRule:            "{{title}}{% if year %} ({{year}}){% endif %}{% if part %}-{{part}}{% endif %}{% if videoFormat %} - {{videoFormat}}{% endif %}{{fileExt}}",
		OrganizeTVDirRule:                "{{title}}{% if year %} ({{year}}){% endif %}",
		OrganizeTVSeasonDirRule:          "Season {{season}}",
		OrganizeTVFileRule:               "{{title}} - {{season_episode}}{% if part %}-{{part}}{% endif %}{% if episode %} - 第 {{episode}} 集{% endif %}{{fileExt}}",
		OrganizeCategoryRules:            DefaultOrganizeCategoryRules,
		OrganizeTidyRules:                DefaultOrganizeTidyRules,
		OrganizeTidyNoRecordAction:       "replace",
		OrganizeTMDBDomain:               "api.tmdb.org",
		OrganizeTMDBImageDomain:          "https://image.tmdb.org",
		OrganizeTMDBLanguage:             "zh-CN",
		OrganizeGPTStatus:                "disabled",
		OrganizeOpenAIWireAPI:            "chat_completions",
		OrganizeAITimeoutMS:              30000,
		OrganizeAISummaryTimeoutMS:       18000,
		OrganizeAICooldownSeconds:        90,
	}
}

func normalizeConfig(paths Paths, cfg Config) Config {
	if cfg.CookieFilePath == "" {
		cfg.CookieFilePath = paths.CookiesFile
	}
	if cfg.Device == "" {
		cfg.Device = DefaultDevice
	}
	if cfg.Sub115CookieFilePath == "" {
		cfg.Sub115CookieFilePath = filepath.Join(paths.ConfigDir, "115-sub-cookies.txt")
	}
	if cfg.Sub115Device == "" {
		cfg.Sub115Device = DefaultDevice
	}
	cfg.Sub115ReceivePath = strings.TrimSpace(cfg.Sub115ReceivePath)
	if cfg.Sub115ReceivePath == "" {
		cfg.Sub115ReceivePath = "/FlowpanSub115"
	}
	if cfg.APIWaitTime <= 0 {
		cfg.APIWaitTime = 1
	}
	cfg.AuthUsername = strings.TrimSpace(cfg.AuthUsername)
	cfg.AuthPasswordHash = strings.TrimSpace(cfg.AuthPasswordHash)
	cfg.ExternalAPIToken = strings.TrimSpace(cfg.ExternalAPIToken)
	cfg.ExternalAPIScopes = NormalizeExternalAPIScopes(cfg.ExternalAPIScopes)
	if cfg.ExternalAPIEnabled && cfg.ExternalAPIToken != "" && cfg.ExternalAPIScopes == "" {
		cfg.ExternalAPIScopes = DefaultExternalAPIScopes
	}
	if cfg.StrmMediaExts == "" {
		cfg.StrmMediaExts = DefaultStrmExts
	}
	if cfg.StrmRequestInterval <= 0 {
		cfg.StrmRequestInterval = 1.5
	}
	cfg.StrmEventNotifyToken = strings.TrimSpace(cfg.StrmEventNotifyToken)
	cfg.StrmInternalBaseURL = strings.TrimRight(strings.TrimSpace(cfg.StrmInternalBaseURL), "/")
	switch cfg.StrmIncrementalIntervalMinutes {
	case 0, 20, 40, 60:
	default:
		cfg.StrmIncrementalIntervalMinutes = 0
	}
	if cfg.StrmURLFormat == "" {
		cfg.StrmURLFormat = "pickcode"
	}
	if cfg.StrmURLFormat != "pickname" && cfg.StrmURLFormat != "query" {
		cfg.StrmURLFormat = "pickcode"
	}
	cfg.AudiobookRoot = strings.TrimSpace(cfg.AudiobookRoot)
	cfg.AudiobookScanIntervalMinutes = NormalizeAudiobookScanInterval(cfg.AudiobookScanIntervalMinutes)
	cfg.OrganizeOpenAIWireAPI = NormalizeOpenAIWireAPI(cfg.OrganizeOpenAIWireAPI)
	cfg.OrganizeOpenAIReasoningEffort = NormalizeOpenAIReasoningEffort(cfg.OrganizeOpenAIReasoningEffort)
	cfg.OrganizeAIFallbacksJSON = strings.TrimSpace(cfg.OrganizeAIFallbacksJSON)
	if cfg.OrganizeAITimeoutMS <= 0 {
		cfg.OrganizeAITimeoutMS = 30000
	}
	if cfg.OrganizeAISummaryTimeoutMS <= 0 {
		cfg.OrganizeAISummaryTimeoutMS = 18000
	}
	if cfg.OrganizeAICooldownSeconds <= 0 {
		cfg.OrganizeAICooldownSeconds = 90
	}
	cfg.EmbyTargetURL = strings.TrimSpace(cfg.EmbyTargetURL)
	cfg.EmbyAPIKey = strings.TrimSpace(cfg.EmbyAPIKey)
	cfg.EmbyNotifyToken = strings.TrimSpace(cfg.EmbyNotifyToken)
	if cfg.EmbyPort <= 0 {
		cfg.EmbyPort = EmbyProxyPort
	}
	cfg.EmbyUserPlaybackRules = NormalizeEmbyUserPlaybackRules(cfg.EmbyUserPlaybackRules)
	cfg.EmbyDashboardRecentWatchedLimit = NormalizeEmbyDashboardItemLimit(cfg.EmbyDashboardRecentWatchedLimit)
	cfg.EmbyDashboardRecentlyAddedLimit = NormalizeEmbyDashboardItemLimit(cfg.EmbyDashboardRecentlyAddedLimit)
	cfg.Plugin115RecycleScheduleTime = strings.TrimSpace(cfg.Plugin115RecycleScheduleTime)
	if cfg.Plugin115RecycleScheduleTime == "" {
		cfg.Plugin115RecycleScheduleTime = "0 30 3 * * *"
	}
	cfg.Plugin115RecycleScheduleAccounts = strings.TrimSpace(cfg.Plugin115RecycleScheduleAccounts)
	if cfg.Plugin115RecycleScheduleAccounts == "" {
		cfg.Plugin115RecycleScheduleAccounts = "main"
	}
	cfg.Plugin115RecycleSchedulePassword = strings.TrimSpace(cfg.Plugin115RecycleSchedulePassword)
	cfg.Plugin115RecycleMainPassword = strings.TrimSpace(cfg.Plugin115RecycleMainPassword)
	cfg.Plugin115RecycleSubPassword = strings.TrimSpace(cfg.Plugin115RecycleSubPassword)
	cfg.Plugin115SignScheduleTime = strings.TrimSpace(cfg.Plugin115SignScheduleTime)
	if cfg.Plugin115SignScheduleTime == "" {
		cfg.Plugin115SignScheduleTime = "0 0 8 * * *"
	}
	cfg.Plugin115SignScheduleAccounts = strings.TrimSpace(cfg.Plugin115SignScheduleAccounts)
	if cfg.Plugin115SignScheduleAccounts == "" {
		cfg.Plugin115SignScheduleAccounts = "main"
	}
	cfg.PluginWallpaperSource = normalizeWallpaperSourceValue(cfg.PluginWallpaperSource)
	if cfg.PluginWallpaperIntervalSeconds <= 0 {
		cfg.PluginWallpaperIntervalSeconds = 60
	}
	if cfg.PluginWallpaperIntervalSeconds < 30 {
		cfg.PluginWallpaperIntervalSeconds = 30
	}
	if cfg.PluginWallpaperIntervalSeconds > 3600 {
		cfg.PluginWallpaperIntervalSeconds = 3600
	}
	cfg.InteractionTelegramBotToken = strings.TrimSpace(cfg.InteractionTelegramBotToken)
	cfg.InteractionTelegramAllowed = strings.TrimSpace(cfg.InteractionTelegramAllowed)
	cfg.InteractionTelegramNotifyChats = strings.TrimSpace(cfg.InteractionTelegramNotifyChats)
	cfg.InteractionWeComCorpID = strings.TrimSpace(cfg.InteractionWeComCorpID)
	cfg.InteractionWeComAgentID = strings.TrimSpace(cfg.InteractionWeComAgentID)
	cfg.InteractionWeComSecret = strings.TrimSpace(cfg.InteractionWeComSecret)
	cfg.InteractionWeComToken = strings.TrimSpace(cfg.InteractionWeComToken)
	cfg.InteractionWeComEncodingAESKey = strings.TrimSpace(cfg.InteractionWeComEncodingAESKey)
	cfg.InteractionWeComAllowed = strings.TrimSpace(cfg.InteractionWeComAllowed)
	cfg.InteractionWeComNotifyTo = strings.TrimSpace(cfg.InteractionWeComNotifyTo)
	cfg.InteractionCallbackBaseURL = strings.TrimRight(strings.TrimSpace(cfg.InteractionCallbackBaseURL), "/")
	cfg.TransferTargetPath = cleanCloudConfigPath(cfg.TransferTargetPath, "/FlowpanTransfer")
	cfg.TransferTargetCID = strings.TrimSpace(cfg.TransferTargetCID)
	cfg.OrganizeSourcePath = cleanCloudConfigPath(cfg.OrganizeSourcePath, "/FlowpanTransfer")
	cfg.OrganizeSourceCID = strings.TrimSpace(cfg.OrganizeSourceCID)
	cfg.OrganizeMoviePath = cleanCloudConfigPath(cfg.OrganizeMoviePath, "/电影")
	cfg.OrganizeTVPath = cleanCloudConfigPath(cfg.OrganizeTVPath, "/剧集")
	cfg.OrganizeExistingPath = cleanCloudConfigPath(cfg.OrganizeExistingPath, "/已存在")
	cfg.OrganizeExistingCID = strings.TrimSpace(cfg.OrganizeExistingCID)
	cfg.OrganizeFailedPath = cleanCloudConfigPath(cfg.OrganizeFailedPath, "/整理失败")
	cfg.OrganizeFailedCID = strings.TrimSpace(cfg.OrganizeFailedCID)
	cfg.OrganizeRedundantPath = cleanCloudConfigPath(cfg.OrganizeRedundantPath, "/冗余数据")
	cfg.OrganizeRedundantCID = strings.TrimSpace(cfg.OrganizeRedundantCID)
	cfg.OrganizeMediaExts = strings.TrimSpace(cfg.OrganizeMediaExts)
	if cfg.OrganizeMediaExts == "" {
		cfg.OrganizeMediaExts = DefaultStrmExts
	}
	cfg.OrganizeSidecarExts = strings.TrimSpace(cfg.OrganizeSidecarExts)
	cfg.OrganizeSidecarExts = normalizeOrganizeSubtitleExts(cfg.OrganizeSidecarExts)
	if cfg.OrganizeMinVideoSizeMB < 0 {
		cfg.OrganizeMinVideoSizeMB = 0
	}
	if strings.TrimSpace(cfg.OrganizeMovieDirRule) == "" {
		cfg.OrganizeMovieDirRule = "{{title}}{% if year %} ({{year}}){% endif %}"
	}
	if strings.TrimSpace(cfg.OrganizeMovieFileRule) == "" {
		cfg.OrganizeMovieFileRule = "{{title}}{% if year %} ({{year}}){% endif %}{% if part %}-{{part}}{% endif %}{% if videoFormat %} - {{videoFormat}}{% endif %}{{fileExt}}"
	}
	if strings.TrimSpace(cfg.OrganizeTVDirRule) == "" {
		cfg.OrganizeTVDirRule = "{{title}}{% if year %} ({{year}}){% endif %}"
	}
	if strings.TrimSpace(cfg.OrganizeTVSeasonDirRule) == "" {
		cfg.OrganizeTVSeasonDirRule = "Season {{season}}"
	}
	if strings.TrimSpace(cfg.OrganizeTVFileRule) == "" {
		cfg.OrganizeTVFileRule = "{{title}} - {{season_episode}}{% if part %}-{{part}}{% endif %}{% if episode %} - 第 {{episode}} 集{% endif %}{{fileExt}}"
	}
	if strings.TrimSpace(cfg.OrganizeCategoryRules) == "" {
		cfg.OrganizeCategoryRules = DefaultOrganizeCategoryRules
	} else if looksLikeQuestionMarkMojibake(cfg.OrganizeCategoryRules) {
		cfg.OrganizeCategoryRules = DefaultOrganizeCategoryRules
	}
	if strings.TrimSpace(cfg.OrganizeTidyRules) == "" {
		cfg.OrganizeTidyRules = DefaultOrganizeTidyRules
	} else if looksLikeQuestionMarkMojibake(cfg.OrganizeTidyRules) {
		cfg.OrganizeTidyRules = DefaultOrganizeTidyRules
	}
	cfg.OrganizeTidyNoRecordAction = strings.ToLower(strings.TrimSpace(cfg.OrganizeTidyNoRecordAction))
	switch cfg.OrganizeTidyNoRecordAction {
	case "skip":
	default:
		cfg.OrganizeTidyNoRecordAction = "replace"
	}
	cfg.OrganizeTMDBDomain = strings.Trim(strings.TrimSpace(cfg.OrganizeTMDBDomain), "/")
	cfg.OrganizeTMDBDomain = strings.TrimPrefix(strings.TrimPrefix(cfg.OrganizeTMDBDomain, "https://"), "http://")
	if cfg.OrganizeTMDBDomain == "" {
		cfg.OrganizeTMDBDomain = "api.tmdb.org"
	}
	cfg.OrganizeTMDBImageDomain = strings.TrimRight(strings.TrimSpace(cfg.OrganizeTMDBImageDomain), "/")
	if cfg.OrganizeTMDBImageDomain == "" {
		cfg.OrganizeTMDBImageDomain = "https://image.tmdb.org"
	}
	cfg.OrganizeTMDBLanguage = strings.TrimSpace(cfg.OrganizeTMDBLanguage)
	if cfg.OrganizeTMDBLanguage == "" {
		cfg.OrganizeTMDBLanguage = "zh-CN"
	}
	cfg.HTTPProxy = NormalizeHTTPProxy(cfg.HTTPProxy)
	cfg.OrganizeGPTStatus = NormalizeAIStatus(cfg.OrganizeGPTStatus)
	switch strings.ToLower(strings.TrimSpace(cfg.EmbyPlaybackMode)) {
	case EmbyModeProxy:
		cfg.EmbyPlaybackMode = EmbyModeProxy
	default:
		cfg.EmbyPlaybackMode = EmbyModeRedirect
	}
	return cfg
}

func looksLikeQuestionMarkMojibake(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	questionCount := strings.Count(value, "?")
	if questionCount < 6 {
		return false
	}
	chineseCount := 0
	for _, r := range value {
		if r >= '\u4e00' && r <= '\u9fff' {
			chineseCount++
			if chineseCount >= 2 {
				return false
			}
		}
	}
	return true
}

func NormalizeHTTPProxy(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if !strings.Contains(value, "://") {
		return "http://" + value
	}
	return value
}

func NormalizeAIStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "assist", "assist_use":
		return "assist_use"
	case "force", "force_use":
		return "force_use"
	default:
		return "disabled"
	}
}

func NormalizeOpenAIWireAPI(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "responses", "response":
		return "responses"
	default:
		return "chat_completions"
	}
}

func NormalizeOpenAIReasoningEffort(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "minimal", "low", "medium", "high", "xhigh":
		return value
	default:
		return ""
	}
}

func cleanCloudConfigPath(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = strings.TrimSpace(fallback)
	}
	if value == "" {
		return "/"
	}
	value = strings.ReplaceAll(value, "\\", "/")
	for strings.Contains(value, "//") {
		value = strings.ReplaceAll(value, "//", "/")
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	if len(value) > 1 {
		value = strings.TrimRight(value, "/")
	}
	return value
}

func normalizeOrganizeSubtitleExts(value string) string {
	const defaults = "srt,ass,ssa,sub,idx,sup,vtt,lrc,smi,sami,ttml,dfxp,stl,scc,mcc,cap,sbv,usf,rt,aqt,jss,mpl,mpl2,pjs,psb,mks"
	allowed := map[string]bool{}
	for _, item := range strings.Split(defaults, ",") {
		allowed[item] = true
	}
	seen := map[string]bool{}
	var result []string
	for _, item := range strings.Split(value, ",") {
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(item)), ".")
		if !allowed[ext] || seen[ext] {
			continue
		}
		seen[ext] = true
		result = append(result, ext)
	}
	if len(result) == 0 {
		return defaults
	}
	return strings.Join(result, ",")
}

func applyConfigValues(cfg *Config, values map[string]string) {
	if cfg == nil || len(values) == 0 {
		return
	}
	structValue := reflect.ValueOf(cfg).Elem()
	structType := structValue.Type()
	for i := 0; i < structType.NumField(); i++ {
		field := structValue.Field(i)
		if !field.CanSet() {
			continue
		}
		key := configFieldKey(structType.Field(i))
		if key == "" || key == "-" {
			continue
		}
		switch field.Kind() {
		case reflect.String:
			field.SetString(stringConfig(values, key, field.String()))
		case reflect.Bool:
			field.SetBool(boolConfig(values, key, field.Bool()))
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			field.SetInt(int64Config(values, key, field.Int()))
		case reflect.Float32, reflect.Float64:
			field.SetFloat(floatConfig(values, key, field.Float()))
		case reflect.Slice:
			raw := strings.TrimSpace(values[key])
			if raw == "" {
				continue
			}
			decoded := reflect.New(field.Type())
			if err := json.Unmarshal([]byte(raw), decoded.Interface()); err == nil {
				field.Set(decoded.Elem())
			}
		}
	}
}

func configValues(cfg Config) map[string]string {
	structValue := reflect.ValueOf(cfg)
	structType := structValue.Type()
	values := make(map[string]string, structType.NumField())
	for i := 0; i < structType.NumField(); i++ {
		key := configFieldKey(structType.Field(i))
		if key == "" || key == "-" {
			continue
		}
		field := structValue.Field(i)
		switch field.Kind() {
		case reflect.String:
			values[key] = field.String()
		case reflect.Bool:
			values[key] = strconv.FormatBool(field.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			values[key] = strconv.FormatInt(field.Int(), 10)
		case reflect.Float32, reflect.Float64:
			values[key] = strconv.FormatFloat(field.Float(), 'f', -1, 64)
		case reflect.Slice:
			if encoded, err := json.Marshal(field.Interface()); err == nil {
				values[key] = string(encoded)
			}
		}
	}
	return values
}

func configFieldKey(field reflect.StructField) string {
	name := field.Tag.Get("json")
	if comma := strings.IndexByte(name, ','); comma >= 0 {
		name = name[:comma]
	}
	return strings.TrimSpace(name)
}

func stringConfig(values map[string]string, key string, fallback string) string {
	if value, ok := values[key]; ok {
		return value
	}
	return fallback
}

func normalizeCloudProviderValue(value string) string {
	return "115"
}

func normalizeWallpaperSourceValue(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "tmdb", "bing":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return "rotate"
	}
}

func boolConfig(values map[string]string, key string, fallback bool) bool {
	value, ok := values[key]
	if !ok {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func int64Config(values map[string]string, key string, fallback int64) int64 {
	value, ok := values[key]
	if !ok {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func floatConfig(values map[string]string, key string, fallback float64) float64 {
	value, ok := values[key]
	if !ok {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func NormalizeAudiobookScanInterval(value int) int {
	if value <= 0 {
		return DefaultAudiobookScanMinutes
	}
	if value < AudiobookScanMinMinutes {
		return AudiobookScanMinMinutes
	}
	if value > AudiobookScanMaxMinutes {
		return AudiobookScanMaxMinutes
	}
	return value
}
