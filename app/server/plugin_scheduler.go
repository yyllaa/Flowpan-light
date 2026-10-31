package server

import (
	"context"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

func (s *server) startPluginScheduler() {
	s.runtime.goRun(func(ctx context.Context) {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			flowpan, err := s.flowpanService()
			if err != nil {
				continue
			}
			cfg := flowpan.GetPluginScheduleConfig()
			now := core.DisplayNow()
			slot := now.Truncate(time.Minute).Format("2006-01-02T15:04Z07:00")
			re0 := flowpan.RE0Config()
			submit := func(id, action, cron string, input map[string]any) {
				if !service.ScheduleCronMatches(cron, now) {
					return
				}
				if _, e := s.submitPlugin(ctx, id, action, input, true, "schedule:"+id+":"+slot, nil); e != nil {
					s.appendRuntimeLog("[plugin][%s] schedule: %v", id, e)
				}
			}
			if re0.Enabled && re0.Scheduled && re0.Authorized {
				submit("re0", "checkin", re0.Cron, nil)
			}
			if cfg.Recycle.Enabled {
				submit("115-recycle", "run", cfg.Recycle.Cron, nil)
			}
			if cfg.Sign.Enabled {
				submit("115-sign", "run", cfg.Sign.Cron, nil)
			}
			if st, e := s.pluginMarketStore(); e == nil {
				if all, e := st.ListInstallations(ctx); e == nil {
					for _, i := range all {
						if !i.Enabled || i.Manifest.Definition == nil {
							continue
						}
						values, _, e := st.ConfigValues(ctx, i.PluginID)
						if e != nil {
							continue
						}
						cron, _ := values["cron"].(string)
						scheduled, _ := values["scheduled"].(bool)
						if scheduled && len(i.Manifest.Definition.Actions) > 0 {
							submit(i.PluginID, i.Manifest.Definition.Actions[0].ID, cron, nil)
						}
					}
				}
			}

		}
	})
}

func (s *server) claimPluginSchedule(key string, cronExpr string, now time.Time) bool {
	now = now.Truncate(time.Minute)
	if !service.ScheduleCronMatches(cronExpr, now) {
		return false
	}
	slot := now.Format("2006-01-02 15:04")
	s.pluginSchedule.mu.Lock()
	defer s.pluginSchedule.mu.Unlock()
	if s.pluginSchedule.lastRun == nil {
		s.pluginSchedule.lastRun = map[string]string{}
	}
	if s.pluginSchedule.lastRun[key] == slot {
		return false
	}
	s.pluginSchedule.lastRun[key] = slot
	return true
}

func (s *server) runScheduled115Recycle(cfg service.Plugin115RecycleScheduleConfig) {
	s.appendRuntimeLog("[plugin][115-recycle] scheduled start cron=%s days=%d accounts=%v", cfg.Cron, cfg.Days, cfg.Accounts)
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[plugin][115-recycle] scheduled failed: %v", err)
		s.notifyInteractionEvent(service.Notify115RecycleFailed(true, err))
		return
	}
	ctx, cancel := context.WithTimeout(s.runtime.context(), 30*time.Minute)
	defer cancel()
	result, err := flowpan.Clean115RecycleAccounts(ctx, cfg.Days, cfg.Password, cfg.Accounts)
	if err != nil {
		s.appendRuntimeLog("[plugin][115-recycle] scheduled failed: %v", err)
		s.notifyInteractionEvent(service.Notify115RecycleFailed(true, err))
		return
	}
	s.appendRuntimeLog("[plugin][115-recycle] scheduled done total=%d matched=%d deleted=%d days=%d accounts=%v", result.Total, result.Matched, result.Deleted, result.Days, result.Accounts)
	s.notifyInteractionEvent(service.Notify115RecycleDone(true, result))
}

func (s *server) runScheduled115Sign(cfg service.Plugin115SignScheduleConfig) {
	s.appendRuntimeLog("[plugin][115-sign] scheduled start cron=%s accounts=%v", cfg.Cron, cfg.Accounts)
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[plugin][115-sign] scheduled failed: %v", err)
		s.notifyInteractionEvent(service.Notify115SignFailed(true, "", err))
		return
	}
	var messages []string
	failed := 0
	for _, account := range cfg.Accounts {
		ctx, cancel := context.WithTimeout(s.runtime.context(), 2*time.Minute)
		result, err := flowpan.Sign115(ctx, account)
		cancel()
		if err != nil {
			failed++
			s.appendRuntimeLog("[plugin][115-sign] scheduled failed account=%s err=%v", account, err)
			messages = append(messages, account+"：失败，"+err.Error())
			continue
		}
		s.appendRuntimeLog("[plugin][115-sign] scheduled done account=%s user_id=%d verified=%t already=%t msg=%s", result.Account, result.Result.UserID, result.Result.Verified, result.Result.AlreadySigned, result.Result.Message)
		messages = append(messages, service.Sign115Message(result))
	}
	if len(messages) == 0 {
		return
	}
	status := "完成"
	if failed > 0 {
		status = "部分失败"
		if failed == len(messages) {
			status = "失败"
		}
	}
	s.notifyInteractionEvent(service.NotifyPluginStatus("定时 115 签到", status, strings.Join(messages, "\n\n")))
}
