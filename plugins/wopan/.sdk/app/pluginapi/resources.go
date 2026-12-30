package pluginapi

import (
	"slices"
	"strings"
)

// BrowserAccess declares the network origins and secret fields used by a plugin.
// Executables, profiles and browser maintenance belong to the project.
type BrowserAccess struct {
	Hosts       []string `json:"hosts"`
	Credentials []string `json:"credentials,omitempty"`
}

// ServiceConnection binds an optional external service to declared configuration
// fields. Credentials are inserted by the host, never exposed to the WASM guest.
type ServiceConnection struct {
	URLField    string   `json:"url_field"`
	TokenField  string   `json:"token_field"`
	Credentials []string `json:"credentials,omitempty"`
}

const (
	ResourceKindBT      = StorageTransferKindBT
	ResourceKindED2K    = StorageTransferKindED2K
	ResourceKindThunder = StorageTransferKindThunder
	ResourceKindURL     = StorageTransferKindURL
	ResourceKindOffline = StorageTransferKindOffline
	ResourceBTFeature   = "resources.bt"
	ResourceED2KFeature = "resources.ed2k"
)

// ResourceProvider adds the same resources workspace to any external plugin.
type ResourceProvider struct {
	Kind         string   `json:"kind,omitempty"`  // Empty for the original cloud share protocol.
	Kinds        []string `json:"kinds,omitempty"` // Additional offline protocols of a cloud provider.
	SearchAction string   `json:"search_action"`
	UnlockAction string   `json:"unlock_action"`
	FilterAction string   `json:"filter_action,omitempty"`
}

func IsOfflineResourceKind(kind string) bool {
	return kind != StorageTransferKindShare && IsStorageTransferKind(kind)
}

// ResourcePanType normalizes protocol labels shared by search, quote and
// delivery. An old "离线" result has no verified protocol until it is resolved.
func ResourcePanType(value string) string {
	kind := strings.ToLower(strings.TrimSpace(value))
	switch kind {
	case "115", "p115":
		return "115"
	case "139", "p139":
		return "139"
	case "magnet":
		return ResourceKindBT
	case "离线":
		return ResourceKindOffline
	case "http", "https", "ftp":
		return ResourceKindURL
	}
	return kind
}

func (p ResourceProvider) validKinds() bool {
	if p.Kind != "" {
		return IsOfflineResourceKind(p.Kind) && p.Kinds == nil
	}
	for i, kind := range p.Kinds {
		if !IsOfflineResourceKind(kind) || slices.Contains(p.Kinds[:i], kind) {
			return false
		}
	}
	return true
}

// SupportedKinds lists the primary protocol followed by declared additional protocols.
func (p ResourceProvider) SupportedKinds() []string {
	if p.Kind != "" {
		return []string{p.Kind}
	}
	return append([]string{"cloud"}, p.Kinds...)
}

func (p ResourceProvider) SupportsKind(kind string) bool {
	if kind == "cloud" || kind == "" {
		return p.Kind == ""
	}
	return IsOfflineResourceKind(kind) && (p.Kind == kind || p.Kind == "" && slices.Contains(p.Kinds, kind))
}

// Mixed sources may add a protocol before updating their manifest. Use
// the per-item type, keeping single-protocol resolvers bound to their type.
func (p ResourceProvider) AcceptsResultKind(kind string) bool {
	return p.SupportsKind(kind) || (p.Kind == "" || p.Kind == ResourceKindOffline) && IsOfflineResourceKind(kind)
}

type Resource struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Size        string   `json:"size,omitempty"`
	Points      int      `json:"points"`
	Owned       bool     `json:"owned"`
	IsUnlocked  *bool    `json:"is_unlocked,omitempty"` // Search-time status. Omitted when the provider cannot verify it.
	PanType     string   `json:"pan_type"`
	Files       []string `json:"files,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// UnlockStatus keeps an absent status distinct from a known locked resource.
// Legacy providers only supplied owned, whose zero value can also mean absent.
func (r Resource) UnlockStatus() (unlocked, known bool) {
	if r.IsUnlocked != nil {
		return *r.IsUnlocked, true
	}
	return r.Owned, r.Owned
}

// QuotePoints is the authorization ceiling. It never measures an actual debit.
func (r Resource) QuotePoints() int {
	if unlocked, _ := r.UnlockStatus(); unlocked && r.Points > 0 {
		return 0
	}
	return r.Points
}

type ResourceLinks struct {
	Links    []string `json:"links"`
	Password string   `json:"password,omitempty"`
	Balance  *int     `json:"balance,omitempty"`
	Already  bool     `json:"already,omitempty"`
}
