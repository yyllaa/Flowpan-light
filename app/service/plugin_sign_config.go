package service

import (
	"fmt"
	"strings"

	"flowpan/app/core"
)

type PluginSignConfig struct {
	Enabled   bool     `json:"enabled"`
	Scheduled bool     `json:"scheduled"`
	Cron      string   `json:"cron"`
	Accounts  []string `json:"accounts"`
}

func (f *Flowpan) PluginSignConfig() PluginSignConfig {
	schedule := f.GetPluginScheduleConfig()
	return PluginSignConfig{Enabled: schedule.Cards.Sign, Scheduled: schedule.Sign.Enabled, Cron: schedule.Sign.Cron, Accounts: schedule.Sign.Accounts}
}

// SavePluginSignConfig updates only sign fields under the existing config lock.
// Saving a plugin form never copies a stale snapshot of other plugins back.
func (f *Flowpan) SavePluginSignConfig(input PluginSignConfig) error {
	cron := normalizeScheduleCronInput(input.Cron, defaultSignScheduleCron)
	if err := ValidateScheduleCron(cron); err != nil {
		return fmt.Errorf("签到定时规则无效：%w", err)
	}
	if len(input.Accounts) == 0 {
		return fmt.Errorf("请选择签到账号")
	}
	accounts := f.normalizeAvailablePlugin115Accounts(input.Accounts)
	if len(accounts) != len(input.Accounts) {
		return fmt.Errorf("签到账号已失效，请重新选择")
	}
	for index, account := range accounts {
		if account != input.Accounts[index] {
			return fmt.Errorf("签到账号已失效，请重新选择")
		}
	}
	return f.updateConfig(func(cfg *core.Config) {
		cfg.Plugin115SignEnabled = input.Enabled
		cfg.Plugin115SignScheduleEnabled = input.Scheduled
		cfg.Plugin115SignScheduleTime = cron
		cfg.Plugin115SignScheduleAccounts = strings.Join(accounts, ",")
	})
}
