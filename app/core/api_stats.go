package core

import (
	"maps"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

type APIStats struct {
	Total         uint64                       `json:"total"`
	ByPath        map[string]uint64            `json:"by_path,omitempty"`
	ByAccount     map[string]uint64            `json:"by_account,omitempty"`
	ByAccountPath map[string]map[string]uint64 `json:"by_account_path,omitempty"`
}

type APIStatsCounter struct {
	total atomic.Uint64
	mu    sync.Mutex

	byPath        map[string]uint64
	byAccount     map[string]uint64
	byAccountPath map[string]map[string]uint64
}

func NewAPIStatsCounter() *APIStatsCounter {
	return &APIStatsCounter{
		byPath:        map[string]uint64{},
		byAccount:     map[string]uint64{},
		byAccountPath: map[string]map[string]uint64{},
	}
}

func (c *APIStatsCounter) Record(account string, method string, rawURL string) {
	if c == nil {
		return
	}
	c.total.Add(1)
	account = strings.TrimSpace(account)
	pathKey := APIRequestPathKey(method, rawURL)
	c.mu.Lock()
	c.byPath[pathKey]++
	c.byAccount[account]++
	if c.byAccountPath[account] == nil {
		c.byAccountPath[account] = map[string]uint64{}
	}
	c.byAccountPath[account][pathKey]++
	c.mu.Unlock()
}

func (c *APIStatsCounter) Stats() APIStats {
	if c == nil {
		return APIStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return APIStats{
		Total:         c.total.Load(),
		ByPath:        cloneUintMap(c.byPath),
		ByAccount:     cloneUintMap(c.byAccount),
		ByAccountPath: cloneNestedUintMap(c.byAccountPath),
	}
}

func (c *APIStatsCounter) Reset() {
	if c == nil {
		return
	}
	c.total.Store(0)
	c.mu.Lock()
	c.byPath = map[string]uint64{}
	c.byAccount = map[string]uint64{}
	c.byAccountPath = map[string]map[string]uint64{}
	c.mu.Unlock()
}

func APIRequestPathKey(method string, rawURL string) string {
	method = strings.ToUpper(strings.TrimSpace(method))
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimSpace(method + " " + rawURL)
	}
	cleanPath := path.Clean(parsed.Path)
	if cleanPath == "." {
		cleanPath = "/"
	}
	key := parsed.Scheme + "://" + parsed.Host + cleanPath
	values := parsed.Query()
	if len(values) > 0 {
		keys := make([]string, 0, len(values))
		for queryKey := range values {
			keys = append(keys, queryKey)
		}
		sort.Strings(keys)
		key += "?" + strings.Join(keys, "&")
	}
	return strings.TrimSpace(method + " " + key)
}

func cloneUintMap(source map[string]uint64) map[string]uint64 {
	result := maps.Clone(source)
	if result == nil {
		return map[string]uint64{}
	}
	return result
}

func cloneNestedUintMap(source map[string]map[string]uint64) map[string]map[string]uint64 {
	result := maps.Clone(source)
	if result == nil {
		return map[string]map[string]uint64{}
	}
	for key, values := range source {
		result[key] = cloneUintMap(values)
	}
	return result
}
