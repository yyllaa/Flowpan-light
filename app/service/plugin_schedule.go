package service

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const (
	defaultRecycleScheduleCron = "0 30 3 * * *"
	defaultSignScheduleCron    = "0 0 8 * * *"
)

type PluginScheduleConfig struct {
	Recycle     Plugin115RecycleScheduleConfig `json:"recycle"`
	Sign        Plugin115SignScheduleConfig    `json:"sign"`
	Cards       *PluginCardConfig              `json:"cards,omitempty"`
	Wallpaper   PluginWallpaperConfig          `json:"wallpaper"`
	FolderClean []Plugin115FolderCleanTarget   `json:"folder_clean"`
}

type PluginCardConfig struct {
	Recycle     bool `json:"recycle"`
	Sign        bool `json:"sign"`
	FolderClean bool `json:"folder_clean"`
	Wallpaper   bool `json:"wallpaper"`
}

type Plugin115RecycleScheduleConfig struct {
	Enabled           bool     `json:"enabled"`
	Cron              string   `json:"cron"`
	Days              int      `json:"days"`
	Accounts          []string `json:"accounts"`
	Password          string   `json:"password,omitempty"`
	MainPassword      string   `json:"main_password,omitempty"`
	SubPassword       string   `json:"sub_password,omitempty"`
	PasswordSaved     bool     `json:"password_saved,omitempty"`
	MainPasswordSaved bool     `json:"main_password_saved,omitempty"`
	SubPasswordSaved  bool     `json:"sub_password_saved,omitempty"`
}

type Plugin115SignScheduleConfig struct {
	Enabled  bool     `json:"enabled"`
	Cron     string   `json:"cron"`
	Accounts []string `json:"accounts"`
}

type PluginWallpaperConfig struct {
	Enabled         bool   `json:"enabled"`
	Source          string `json:"source"`
	IntervalSeconds int    `json:"interval_seconds"`
	UseProxy        bool   `json:"use_proxy"`
}

func (f *Flowpan) GetPluginScheduleConfig() PluginScheduleConfig {
	cfg := f.Config()
	recycleAccounts := f.normalizeAvailablePlugin115Accounts(strings.Split(cfg.Plugin115RecycleScheduleAccounts, ","))
	signAccounts := f.normalizeAvailablePlugin115Accounts(strings.Split(cfg.Plugin115SignScheduleAccounts, ","))
	legacyPassword := strings.TrimSpace(cfg.Plugin115RecycleSchedulePassword)
	mainPassword := strings.TrimSpace(cfg.Plugin115RecycleMainPassword)
	subPassword := strings.TrimSpace(cfg.Plugin115RecycleSubPassword)
	if mainPassword == "" && subPassword == "" && legacyPassword != "" {
		mainPassword = legacyPassword
		subPassword = legacyPassword
	}
	mainPasswordSaved := mainPassword != ""
	subPasswordSaved := subPassword != ""
	return PluginScheduleConfig{
		Recycle: Plugin115RecycleScheduleConfig{
			Enabled:           cfg.Plugin115RecycleScheduleEnabled,
			Cron:              NormalizeScheduleCron(cfg.Plugin115RecycleScheduleTime, defaultRecycleScheduleCron),
			Days:              normalizeRecycleDays(cfg.Plugin115RecycleScheduleDays),
			Accounts:          recycleAccounts,
			MainPassword:      mainPassword,
			SubPassword:       subPassword,
			PasswordSaved:     mainPasswordSaved || subPasswordSaved,
			MainPasswordSaved: mainPasswordSaved,
			SubPasswordSaved:  subPasswordSaved,
		},
		Sign: Plugin115SignScheduleConfig{
			Enabled:  cfg.Plugin115SignScheduleEnabled,
			Cron:     NormalizeScheduleCron(cfg.Plugin115SignScheduleTime, defaultSignScheduleCron),
			Accounts: signAccounts,
		},
		Cards: &PluginCardConfig{
			Recycle:     cfg.Plugin115RecycleEnabled,
			Sign:        cfg.Plugin115SignEnabled,
			FolderClean: cfg.Plugin115FolderCleanEnabled,
			Wallpaper:   cfg.PluginWallpaperEnabled,
		},
		Wallpaper: PluginWallpaperConfig{
			Enabled:         cfg.PluginWallpaperEnabled,
			Source:          normalizePluginWallpaperSource(cfg.PluginWallpaperSource),
			IntervalSeconds: normalizePluginWallpaperInterval(cfg.PluginWallpaperIntervalSeconds),
			UseProxy:        true,
		},
		FolderClean: decodePluginFolderCleanItems(cfg.Plugin115FolderCleanItems),
	}
}

func (f *Flowpan) SavePluginScheduleConfig(input PluginScheduleConfig) (PluginScheduleConfig, error) {
	recycleCron := normalizeScheduleCronInput(input.Recycle.Cron, defaultRecycleScheduleCron)
	signCron := normalizeScheduleCronInput(input.Sign.Cron, defaultSignScheduleCron)
	if err := ValidateScheduleCron(recycleCron); err != nil {
		return PluginScheduleConfig{}, fmt.Errorf("回收站定时规则无效：%w", err)
	}
	if err := ValidateScheduleCron(signCron); err != nil {
		return PluginScheduleConfig{}, fmt.Errorf("签到定时规则无效：%w", err)
	}
	recycleAccounts := f.normalizeAvailablePlugin115Accounts(input.Recycle.Accounts)
	signAccounts := f.normalizeAvailablePlugin115Accounts(input.Sign.Accounts)
	mainPassword := strings.TrimSpace(input.Recycle.MainPassword)
	subPassword := strings.TrimSpace(input.Recycle.SubPassword)
	hasWallpaperInput := strings.TrimSpace(input.Wallpaper.Source) != "" || input.Wallpaper.IntervalSeconds != 0
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Plugin115RecycleScheduleEnabled = input.Recycle.Enabled
		cfg.Plugin115RecycleScheduleTime = recycleCron
		cfg.Plugin115RecycleScheduleDays = normalizeRecycleDays(input.Recycle.Days)
		cfg.Plugin115RecycleScheduleAccounts = strings.Join(recycleAccounts, ",")
		if mainPassword != "" || subPassword != "" {
			cfg.Plugin115RecycleSchedulePassword = ""
		} else if strings.TrimSpace(input.Recycle.Password) != "" || strings.TrimSpace(cfg.Plugin115RecycleSchedulePassword) == "" {
			cfg.Plugin115RecycleSchedulePassword = strings.TrimSpace(input.Recycle.Password)
		}
		if mainPassword != "" {
			cfg.Plugin115RecycleMainPassword = mainPassword
		}
		if subPassword != "" {
			cfg.Plugin115RecycleSubPassword = subPassword
		}
		cfg.Plugin115SignScheduleEnabled = input.Sign.Enabled
		cfg.Plugin115SignScheduleTime = signCron
		cfg.Plugin115SignScheduleAccounts = strings.Join(signAccounts, ",")
		if input.Cards != nil {
			cfg.Plugin115RecycleEnabled = input.Cards.Recycle
			cfg.Plugin115SignEnabled = input.Cards.Sign
			cfg.Plugin115FolderCleanEnabled = input.Cards.FolderClean
		}
		if hasWallpaperInput {
			cfg.PluginWallpaperEnabled = input.Wallpaper.Enabled
			cfg.PluginWallpaperSource = normalizePluginWallpaperSource(input.Wallpaper.Source)
			cfg.PluginWallpaperIntervalSeconds = normalizePluginWallpaperInterval(input.Wallpaper.IntervalSeconds)
		}
		if input.FolderClean != nil {
			cfg.Plugin115FolderCleanItems = encodePluginFolderCleanItems(input.FolderClean)
		}
	}); err != nil {
		return PluginScheduleConfig{}, err
	}
	return f.GetPluginScheduleConfig(), nil
}

func decodePluginFolderCleanItems(raw string) []Plugin115FolderCleanTarget {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []Plugin115FolderCleanTarget{}
	}
	var items []Plugin115FolderCleanTarget
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []Plugin115FolderCleanTarget{}
	}
	return normalizePluginFolderCleanItems(items)
}

func encodePluginFolderCleanItems(items []Plugin115FolderCleanTarget) string {
	normalized := normalizePluginFolderCleanItems(items)
	if len(normalized) == 0 {
		return ""
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return ""
	}
	return string(data)
}

func normalizePluginFolderCleanItems(items []Plugin115FolderCleanTarget) []Plugin115FolderCleanTarget {
	if len(items) == 0 {
		return []Plugin115FolderCleanTarget{}
	}
	result := make([]Plugin115FolderCleanTarget, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		account := normalizeRecycleAccount(item.Account)
		targetPath := p115.CleanPath(item.Path)
		if targetPath == "" || targetPath == "/" {
			continue
		}
		key := account + "\x00" + targetPath
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, Plugin115FolderCleanTarget{
			Account: account,
			Path:    targetPath,
			CID:     strings.TrimSpace(item.CID),
			ID:      item.ID,
		})
	}
	return result
}

func normalizePluginWallpaperSource(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "tmdb", "bing":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return "rotate"
	}
}

func normalizePluginWallpaperInterval(seconds int) int {
	if seconds <= 0 {
		return 60
	}
	if seconds < 30 {
		return 30
	}
	if seconds > 3600 {
		return 3600
	}
	return seconds
}

func normalizeScheduleCronInput(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func NormalizeScheduleCron(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	if cron, ok := legacyDailyTimeToCron(value); ok {
		return cron
	}
	if err := ValidateScheduleCron(value); err == nil {
		return value
	}
	return fallback
}

func legacyDailyTimeToCron(value string) (string, bool) {
	if _, err := time.Parse("15:04", value); err != nil {
		return "", false
	}
	parts := strings.Split(value, ":")
	hour, _ := strconv.Atoi(parts[0])
	minute, _ := strconv.Atoi(parts[1])
	return fmt.Sprintf("0 %d %d * * *", minute, hour), true
}

func ValidateScheduleCron(value string) error {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) != 6 {
		return fmt.Errorf("需要 6 段 cron：秒 分 时 日 月 周，例如 0 0 8 * * *")
	}
	if fields[0] != "0" {
		return fmt.Errorf("秒字段请固定为 0，当前定时任务按分钟检查")
	}
	ranges := [][2]int{{0, 59}, {0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for index, field := range fields {
		if err := validateCronField(field, ranges[index][0], ranges[index][1]); err != nil {
			return fmt.Errorf("第 %d 段无效：%w", index+1, err)
		}
	}
	return nil
}

func ScheduleCronMatches(value string, now time.Time) bool {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) != 6 {
		return false
	}
	values := []int{
		now.Second(),
		now.Minute(),
		now.Hour(),
		now.Day(),
		int(now.Month()),
		int(now.Weekday()),
	}
	ranges := [][2]int{{0, 59}, {0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for index, field := range fields {
		if !cronFieldMatches(field, values[index], ranges[index][0], ranges[index][1]) {
			if index == 5 && values[index] == 0 && cronFieldMatches(field, 7, ranges[index][0], ranges[index][1]) {
				continue
			}
			return false
		}
	}
	return true
}

func validateCronField(field string, min int, max int) error {
	if field == "" {
		return fmt.Errorf("不能为空")
	}
	for _, part := range strings.Split(field, ",") {
		if !validateCronFieldPart(strings.TrimSpace(part), min, max) {
			return fmt.Errorf("%s 超出范围 %d-%d", field, min, max)
		}
	}
	return nil
}

func validateCronFieldPart(part string, min int, max int) bool {
	if part == "*" {
		return true
	}
	base := part
	if left, step, ok := strings.Cut(part, "/"); ok {
		base = left
		stepValue, err := strconv.Atoi(step)
		if err != nil || stepValue <= 0 {
			return false
		}
	}
	if base == "*" {
		return true
	}
	if left, right, ok := strings.Cut(base, "-"); ok {
		start, err1 := strconv.Atoi(left)
		end, err2 := strconv.Atoi(right)
		return err1 == nil && err2 == nil && start >= min && end <= max && start <= end
	}
	value, err := strconv.Atoi(base)
	return err == nil && value >= min && value <= max
}

func cronFieldMatches(field string, value int, min int, max int) bool {
	for _, part := range strings.Split(field, ",") {
		if cronFieldPartMatches(strings.TrimSpace(part), value, min, max) {
			return true
		}
	}
	return false
}

func cronFieldPartMatches(part string, value int, min int, max int) bool {
	if part == "" {
		return false
	}
	step := 1
	base := part
	if left, right, ok := strings.Cut(part, "/"); ok {
		base = left
		parsed, err := strconv.Atoi(right)
		if err != nil || parsed <= 0 {
			return false
		}
		step = parsed
	}
	start, end := min, max
	switch {
	case base == "*":
	case strings.Contains(base, "-"):
		left, right, _ := strings.Cut(base, "-")
		parsedStart, err1 := strconv.Atoi(left)
		parsedEnd, err2 := strconv.Atoi(right)
		if err1 != nil || err2 != nil {
			return false
		}
		start, end = parsedStart, parsedEnd
	default:
		parsed, err := strconv.Atoi(base)
		if err != nil {
			return false
		}
		start, end = parsed, parsed
	}
	if value < start || value > end {
		return false
	}
	return (value-start)%step == 0
}
