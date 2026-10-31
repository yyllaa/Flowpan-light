package p115

import (
	"context"
	"net/http"
	"net/url"
)

type SpaceUsage struct {
	Used  int64
	Total int64
}

func (c *Client) SpaceUsage(ctx context.Context) (SpaceUsage, error) {
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/files/index_info", url.Values{"count_space_nums": {"0"}}, nil, nil)
	if err != nil {
		return SpaceUsage{}, err
	}
	used, total := spaceUsageBytes(resp)
	return SpaceUsage{Used: used, Total: total}, nil
}

func spaceUsageBytes(resp map[string]any) (int64, int64) {
	for _, candidate := range loginInfoSpaceCandidates(resp) {
		if used, total, ok := spaceUsageBytesFromMap(candidate); ok {
			return used, total
		}
	}
	return 0, 0
}

func spaceUsageBytesFromMap(source map[string]any) (int64, int64, bool) {
	if len(source) == 0 {
		return 0, 0, false
	}
	containers := []map[string]any{source}
	if nested, ok := source["rt_space_info"].(map[string]any); ok && len(nested) > 0 {
		containers = append([]map[string]any{nested}, containers...)
	}
	if nested, ok := source["space_info"].(map[string]any); ok && len(nested) > 0 {
		containers = append([]map[string]any{nested}, containers...)
	}
	for _, container := range containers {
		used, total := spaceUsageByteValues(container)
		if used != 0 || total != 0 {
			return used, total, true
		}
	}
	return 0, 0, false
}

func spaceUsageByteValues(source map[string]any) (int64, int64) {
	var used int64
	var total int64
	if allUse, ok := source["all_use"].(map[string]any); ok {
		used = firstInt64(allUse, "size", "bytes", "byte", "value")
	}
	if allTotal, ok := source["all_total"].(map[string]any); ok {
		total = firstInt64(allTotal, "size", "bytes", "byte", "value")
	}
	if used != 0 || total != 0 {
		return used, total
	}
	used = firstInt64(source, "size_used", "used_size", "used", "used_bytes")
	total = firstInt64(source, "size_total", "total_size", "total", "total_bytes")
	return used, total
}
