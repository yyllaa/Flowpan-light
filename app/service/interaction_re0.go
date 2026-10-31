package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type interactionRE0Session struct {
	CreatedAt int64              `json:"created_at"`
	Stage     string             `json:"stage"`
	Media     []organizeTMDBInfo `json:"media,omitempty"`
	Resources []map[string]any   `json:"resources,omitempty"`
}

func interactionRE0SessionKey(msg InteractionInboundMessage) string {
	// Include both sender and chat: users in a group must not share selections.
	return "re0:session:" + jsonCompact([]string{msg.Channel, msg.Sender, msg.ChatID})
}

func interactionRE0Selection(text string) (int, bool) {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "选择"))
	n, err := strconv.Atoi(text)
	return n, err == nil
}

func searchInteractionRE0Media(ctx context.Context, client *organizeTMDBClient, query string) ([]organizeTMDBInfo, error) {
	var result struct {
		Results []map[string]any `json:"results"`
	}
	if err := client.getJSON(ctx, "/search/multi", url.Values{"query": {query}, "include_adult": {"false"}}, &result); err != nil {
		// Transport errors can contain the TMDB key in the request URL.
		return nil, fmt.Errorf("TMDB 搜索失败，请检查网络和 TMDB 配置")
	}
	items := []organizeTMDBInfo{}
	for _, raw := range result.Results {
		kind := stringFromAny(raw["media_type"])
		if kind != "movie" && kind != "tv" {
			continue
		}
		info := tmdbInfoFromRaw(kind, raw)
		if info.TMDBID == "0" || info.Title == "" {
			continue
		}
		items = append(items, info)
		if len(items) == 5 {
			break
		}
	}
	return items, nil
}

func interactionRE0Resources(raw json.RawMessage) ([]map[string]any, error) {
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		var wrapped struct {
			Resources []map[string]any `json:"resources"`
			Data      []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(raw, &wrapped); err != nil {
			return nil, fmt.Errorf("RE0 资源响应格式异常")
		}
		items = wrapped.Resources
		if items == nil {
			items = wrapped.Data
		}
		if items == nil {
			return nil, fmt.Errorf("RE0 资源响应格式异常")
		}
	}
	filtered := []map[string]any{}
	for _, item := range items {
		if stringFromAny(item["pan_type"]) == "115" && strings.TrimSpace(stringFromAny(item["slug"])) != "" {
			filtered = append(filtered, item)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return int64FromAny(filtered[i]["unlock_points"]) < int64FromAny(filtered[j]["unlock_points"])
	})
	if len(filtered) > 20 {
		filtered = filtered[:20]
	}
	return filtered, nil
}

func (f *Flowpan) processInteractionRE0Message(ctx context.Context, msg InteractionInboundMessage, baseURL string) (InteractionTask, bool, error) {
	text := strings.TrimSpace(msg.Text)
	query := text
	explicit := false
	for _, prefix := range []string{"搜索", "搜", "/search "} {
		if strings.HasPrefix(query, prefix) {
			query = strings.TrimSpace(strings.TrimPrefix(query, prefix))
			explicit = true
			break
		}
	}
	n, selection := interactionRE0Selection(text)
	cancel := text == "取消"
	var session interactionRE0Session
	key := interactionRE0SessionKey(msg)
	_ = json.Unmarshal([]byte(loadInteractionState(f.paths, key)), &session)
	valid := session.CreatedAt > 0 && time.Since(time.Unix(session.CreatedAt, 0)) < 10*time.Minute
	// Numeric titles such as 1984 are searches when no selection is pending.
	if selection && !valid && n > 20 && !strings.HasPrefix(text, "选择") {
		selection = false
	}
	c := f.RE0Config()
	if !explicit && !selection && !cancel && !c.Enabled {
		return InteractionTask{}, false, nil
	}
	reply := func(message string, failure error) (InteractionTask, bool, error) {
		status := interactionStatusSuccess
		if failure != nil {
			status = interactionStatusFailed
		}
		task, err := createInteractionTask(f.paths, InteractionTask{Channel: msg.Channel, Sender: msg.Sender, RawText: msg.Text, Status: status, Stage: "re0", Message: message})
		if err != nil {
			return task, true, err
		}
		f.log("[interaction][re0] task=%d stage=%s success=%t", task.ID, session.Stage, failure == nil)
		if err := f.sendInteractionDirectMessage(ctx, msg, message); err != nil {
			return task, true, err
		}
		return task, true, failure
	}
	fail := func(err error) (InteractionTask, bool, error) { return reply("RE0："+err.Error(), err) }
	save := func() error { return saveInteractionState(f.paths, key, jsonCompact(session)) }
	if !c.Enabled || !c.Authorized {
		return fail(fmt.Errorf("请先在辅助插件中启用并授权 RE0"))
	}
	if cancel {
		if err := saveInteractionState(f.paths, key, ""); err != nil {
			return fail(err)
		}
		return reply("RE0 搜索已取消", nil)
	}
	if selection {
		if !valid {
			return fail(fmt.Errorf("没有有效搜索结果或结果已过期，请重新发送影视名称"))
		}
		if session.Stage == "media" {
			if n < 1 || n > len(session.Media) {
				return fail(fmt.Errorf("候选序号超出范围"))
			}
			media := session.Media[n-1]
			raw, err := f.RE0Action(ctx, "resources", media.Type, media.TMDBID, "")
			if err != nil {
				return fail(err)
			}
			session.Resources, err = interactionRE0Resources(raw)
			if err != nil {
				return fail(err)
			}
			session.Stage, session.CreatedAt = "resources", time.Now().Unix()
			if err := save(); err != nil {
				return fail(err)
			}
			if len(session.Resources) == 0 {
				return reply("RE0：该作品没有可选的 115 资源，请重新发送影视名称", nil)
			}
			lines := []string{fmt.Sprintf("RE0：%s (%s)", media.Title, media.Year)}
			for i, item := range session.Resources {
				resolution := strings.Join(stringSliceFromAny(item["video_resolution"]), "/")
				lines = append(lines, fmt.Sprintf("%d. %s\n%s · %s · %d积分", i+1, firstNonEmpty(stringFromAny(item["title"]), stringFromAny(item["name"]), media.Title), firstNonEmpty(resolution, stringFromAny(item["resolution"])), firstNonEmpty(stringFromAny(item["share_size"]), stringFromAny(item["size"])), int64FromAny(item["unlock_points"])))
			}
			lines = append(lines, "回复资源序号直接解锁并转存。10分钟内有效。")
			return reply(strings.Join(lines, "\n\n"), nil)
		}
		if session.Stage != "resources" || n < 1 || n > len(session.Resources) {
			return fail(fmt.Errorf("资源序号超出范围"))
		}
		item := session.Resources[n-1]
		// Consume selection before the paid request; an ambiguous failure must not charge twice.
		if err := saveInteractionState(f.paths, key, ""); err != nil {
			return fail(err)
		}
		raw, err := f.RE0Action(ctx, "unlock", "", "", stringFromAny(item["slug"]))
		if err != nil {
			return fail(err)
		}
		var unlocked map[string]any
		if json.Unmarshal(raw, &unlocked) != nil {
			return fail(fmt.Errorf("解锁响应格式异常，请到插件页面检查"))
		}
		link := firstNonEmpty(stringFromAny(unlocked["url"]), stringFromAny(unlocked["share_url"]), stringFromAny(unlocked["share_link"]), stringFromAny(unlocked["link"]))
		password := firstNonEmpty(stringFromAny(unlocked["password"]), stringFromAny(unlocked["access_code"]))
		if password != "" {
			link += " 提取码：" + password
		}
		if len(ParseLinkTransferText(link).Shares) == 0 {
			return fail(fmt.Errorf("解锁成功，但没有可转存的 115 分享链接，请到插件页面检查"))
		}
		task, err := f.processInteractionTransfer(ctx, msg, baseURL, link)
		return task, true, err
	}
	if query == "" || len([]rune(query)) > 100 {
		return fail(fmt.Errorf("请发送 1–100 字的影视名称"))
	}
	if err := saveInteractionState(f.paths, key, ""); err != nil {
		return fail(err)
	}
	client := newOrganizeTMDBClient(f.OrganizeConfig())
	if client == nil {
		return fail(fmt.Errorf("请先配置 TMDB API Key"))
	}
	media, err := searchInteractionRE0Media(ctx, client, query)
	if err != nil {
		return fail(err)
	}
	if len(media) == 0 {
		return reply("RE0：未找到匹配作品，请换个名称搜索", nil)
	}
	session = interactionRE0Session{CreatedAt: time.Now().Unix(), Stage: "media", Media: media}
	if err := save(); err != nil {
		return fail(err)
	}
	lines := []string{"RE0 搜索：" + query}
	for i, item := range media {
		lines = append(lines, fmt.Sprintf("%d. %s (%s) · %s", i+1, item.Title, item.Year, item.Type))
	}
	lines = append(lines, "回复候选序号（如 1 或 选择1）查看资源。10分钟内有效。")
	return reply(strings.Join(lines, "\n"), nil)
}
