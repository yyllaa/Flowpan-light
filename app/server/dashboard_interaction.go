package server

import (
	"fmt"
	"sort"
	"strings"
)

func formatDashboardInteractionStatus(data dashboardData) string {
	strm := data.Strm
	system := data.System
	apiCalls := data.APICalls
	lines := []string{
		"Flowpan 状态",
		fmt.Sprintf("STRM 文件：%d", strm.Files),
		fmt.Sprintf("字幕文件：%d", strm.Subtitles),
		fmt.Sprintf("账号 API 调用：%d", apiCalls.Total),
	}
	if detail := formatDashboardAPICallAccounts(apiCalls.ByAccount); detail != "" {
		lines = append(lines, "API 明细："+detail)
	}
	lines = append(lines,
		"CPU："+formatDashboardPercentText(system.CPU.Percent),
		"内存："+formatDashboardStorageText(system.Memory),
		"储存："+formatDashboardStorageText(system.Storage),
		"网络实时速度：↓ "+dashboardSpeedText(system.Network.ReceiveSpeed)+" / ↑ "+dashboardSpeedText(system.Network.TransmitSpeed),
	)
	if path := strings.TrimSpace(strm.Path); path != "" {
		lines = append(lines, "STRM 目录："+path)
	}
	var errors []string
	for _, errText := range []string{strm.Error, system.Error, data.Emby.Error} {
		errText = strings.TrimSpace(errText)
		if errText != "" {
			errors = append(errors, errText)
		}
	}
	if len(errors) > 0 {
		lines = append(lines, "异常："+strings.Join(errors, "；"))
	}
	return strings.Join(lines, "\n")
}

func formatDashboardPercentText(value float64) string {
	return fmt.Sprintf("%.1f%%", value)
}

func formatDashboardStorageText(stat dashboardStorageStats) string {
	used := strings.TrimSpace(stat.Used)
	total := strings.TrimSpace(stat.Total)
	if used == "" {
		used = "--"
	}
	if total == "" {
		total = "--"
	}
	return fmt.Sprintf("%s（%s / %s）", formatDashboardPercentText(stat.Percent), used, total)
}

func dashboardSpeedText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "--"
	}
	return value
}

func formatDashboardAPICallAccounts(values map[string]uint64) string {
	if len(values) == 0 {
		return ""
	}
	type row struct {
		Account string
		Count   uint64
	}
	rows := make([]row, 0, len(values))
	for account, count := range values {
		if count == 0 {
			continue
		}
		rows = append(rows, row{Account: dashboardAPICallAccountLabel(account), Count: count})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Count != rows[j].Count {
			return rows[i].Count > rows[j].Count
		}
		return rows[i].Account < rows[j].Account
	})
	if len(rows) > 5 {
		rows = rows[:5]
	}
	parts := make([]string, 0, len(rows))
	for _, item := range rows {
		parts = append(parts, fmt.Sprintf("%s=%d", item.Account, item.Count))
	}
	return strings.Join(parts, "；")
}

func dashboardAPICallAccountLabel(account string) string {
	switch strings.ToLower(strings.TrimSpace(account)) {
	case "main", "115", "p115":
		return "115大号"
	case "sub115", "115_sub", "sub":
		return "115小号"
	default:
		if strings.TrimSpace(account) == "" {
			return "未知账号"
		}
		return account
	}
}
