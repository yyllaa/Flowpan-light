package p115

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

type WebShareSendOptions struct {
	FileIDs    []int64           `json:"file_ids,omitempty"`
	FileIDsRaw string            `json:"file_ids_raw,omitempty"`
	IsAsc      *bool             `json:"is_asc,omitempty"`
	Order      string            `json:"order,omitempty"`
	IgnoreWarn *bool             `json:"ignore_warn,omitempty"`
	Extra      map[string]string `json:"extra,omitempty"`
}

type WebShareUpdateOptions struct {
	ShareCode              string            `json:"share_code"`
	ReceiveCode            string            `json:"receive_code,omitempty"`
	ShareDuration          *int              `json:"share_duration,omitempty"`
	IsCustomCode           *bool             `json:"is_custom_code,omitempty"`
	AutoFillReceiveCode    *bool             `json:"auto_fill_recvcode,omitempty"`
	AutoRenewal            *bool             `json:"auto_renewal,omitempty"`
	ShareChannel           *int              `json:"share_channel,omitempty"`
	Action                 string            `json:"action,omitempty"`
	SkipLoginDownFlowLimit string            `json:"skip_login_down_flow_limit,omitempty"`
	AccessUserIDs          string            `json:"access_user_ids,omitempty"`
	ReceiveUserLimit       *int              `json:"receive_user_limit,omitempty"`
	ResetReceiveUser       *bool             `json:"reset_receive_user,omitempty"`
	Extra                  map[string]string `json:"extra,omitempty"`
}

func (c *Client) WebShareInfo(ctx context.Context, shareCode string) (map[string]any, error) {
	shareCode = strings.TrimSpace(shareCode)
	if shareCode == "" {
		return nil, errors.New("分享码不能为空")
	}
	return c.webGetChecked(ctx, "/share/shareinfo", url.Values{"share_code": {shareCode}})
}

func (c *Client) WebShareSend(ctx context.Context, opts WebShareSendOptions) (map[string]any, error) {
	fileIDs := strings.TrimSpace(opts.FileIDsRaw)
	if fileIDs == "" {
		ids := uniquePositiveIDs(opts.FileIDs)
		if len(ids) > 0 {
			fileIDs = joinInt64(ids)
		}
	}
	if fileIDs == "" {
		return nil, errors.New("分享文件 ID 不能为空")
	}
	form := url.Values{
		"file_ids":    {fileIDs},
		"is_asc":      {"1"},
		"order":       {"file_name"},
		"ignore_warn": {"1"},
	}
	setBoolValue(form, "is_asc", opts.IsAsc)
	setStringValue(form, "order", opts.Order)
	setBoolValue(form, "ignore_warn", opts.IgnoreWarn)
	for key, value := range opts.Extra {
		key = strings.TrimSpace(key)
		if key != "" {
			form.Set(key, value)
		}
	}
	return c.webPostChecked(ctx, "/share/send", form)
}

func (c *Client) WebShareUpdate(ctx context.Context, opts WebShareUpdateOptions) (map[string]any, error) {
	shareCode := strings.TrimSpace(opts.ShareCode)
	if shareCode == "" {
		return nil, errors.New("分享码不能为空")
	}
	form := url.Values{"share_code": {shareCode}}
	setStringValue(form, "receive_code", opts.ReceiveCode)
	if opts.ShareDuration != nil {
		form.Set("share_duration", strconv.Itoa(*opts.ShareDuration))
	}
	setBoolValue(form, "is_custom_code", opts.IsCustomCode)
	setBoolValue(form, "auto_fill_recvcode", opts.AutoFillReceiveCode)
	setBoolValue(form, "auto_renewal", opts.AutoRenewal)
	if opts.ShareChannel != nil {
		form.Set("share_channel", strconv.Itoa(*opts.ShareChannel))
	}
	setStringValue(form, "action", opts.Action)
	setStringValue(form, "skip_login_down_flow_limit", opts.SkipLoginDownFlowLimit)
	setStringValue(form, "access_user_ids", opts.AccessUserIDs)
	if opts.ReceiveUserLimit != nil {
		form.Set("receive_user_limit", strconv.Itoa(*opts.ReceiveUserLimit))
	}
	setBoolValue(form, "reset_receive_user", opts.ResetReceiveUser)
	for key, value := range opts.Extra {
		key = strings.TrimSpace(key)
		if key != "" {
			form.Set(key, value)
		}
	}
	return c.webPostChecked(ctx, "/share/updateshare", form)
}

func (c *Client) WebShareActive(ctx context.Context, shareCode string) (map[string]any, error) {
	shareCode = strings.TrimSpace(shareCode)
	if shareCode == "" {
		return nil, errors.New("分享码不能为空")
	}
	return c.webPostChecked(ctx, "/share/activeshare", url.Values{"share_code": {shareCode}})
}

func (c *Client) WebShareCancel(ctx context.Context, shareCodes []string) (map[string]any, error) {
	joined := normalizeShareCodes(shareCodes)
	if joined == "" {
		return nil, errors.New("分享码不能为空")
	}
	return c.WebShareUpdate(ctx, WebShareUpdateOptions{ShareCode: joined, Action: "cancel"})
}

func (c *Client) WebShareDelete(ctx context.Context, shareCodes []string) (map[string]any, error) {
	joined := normalizeShareCodes(shareCodes)
	if joined == "" {
		return nil, errors.New("分享码不能为空")
	}
	return c.WebShareUpdate(ctx, WebShareUpdateOptions{ShareCode: joined, Action: "delete"})
}

func normalizeShareCodes(codes []string) string {
	seen := map[string]bool{}
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	return strings.Join(out, ",")
}
