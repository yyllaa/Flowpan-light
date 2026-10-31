// Package plugins defines the persisted contract between Flowpan and plugin
// marketplaces. It deliberately does not load or execute plugin code.
package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flowpan/app/pluginapi"
	"fmt"
	"net/url"
	"path"
	"strings"
)

const (
	ManifestSchemaVersion = 1
	BuiltinSourceURL      = "builtin://flowpan"
	BuiltinSourceID       = "flowpan-builtin"
)

const (
	SourceKindBuiltin = "builtin"
	SourceKindGitHub  = "github"
	SourceKindIndex   = "index"
)

const (
	RuntimeKindBuiltin = "builtin"
	RuntimeKindWASM    = "wasm"
)

// SourceInput is the user-supplied marketplace location. GitHub repository
// URLs are resolved to a stable index URL without fetching any code.
type SourceInput struct {
	URL       string `json:"url"`
	Branch    string `json:"branch,omitempty"`
	IndexPath string `json:"index_path,omitempty"`
}

// SourceSpec is the normalized, network-safe representation of a source.
type SourceSpec struct {
	Kind          string `json:"kind"`
	URL           string `json:"url"`
	NormalizedURL string `json:"normalized_url"`
	IndexURL      string `json:"index_url"`
	Branch        string `json:"branch,omitempty"`
}

// PluginManifest is the declarative metadata accepted by the first plugin
// marketplace contract. Dynamic UI and arbitrary executable code are not part
// of this contract.
type PluginManifest struct {
	Definition          *pluginapi.Definition `json:"definition,omitempty"`
	SchemaVersion       int                   `json:"schema_version"`
	ID                  string                `json:"id"`
	Version             string                `json:"version"`
	Name                string                `json:"name"`
	Description         string                `json:"description,omitempty"`
	Category            string                `json:"category,omitempty"`
	MinHostVersion      string                `json:"min_host_version,omitempty"`
	ConfigSchemaVersion int                   `json:"config_schema_version,omitempty"`
	DataSchemaVersion   int                   `json:"data_schema_version,omitempty"`
	Runtime             PluginRuntime         `json:"runtime"`
	Package             PluginPackage         `json:"package,omitempty"`
	Permissions         []string              `json:"permissions,omitempty"`
	Config              []PluginConfigField   `json:"config,omitempty"`
	Actions             []PluginAction        `json:"actions,omitempty"`
}

type PluginRuntime struct {
	Kind   string `json:"kind"`
	Module string `json:"module,omitempty"`
}

// PluginPackage identifies one immutable release. Remote plugins must use a
// package hash and a resolved source commit before they are executable.
type PluginPackage struct {
	URL       string `json:"url,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	CommitSHA string `json:"commit_sha,omitempty"`
}

type PluginConfigField struct {
	Key      string   `json:"key"`
	Type     string   `json:"type"`
	Label    string   `json:"label"`
	Required bool     `json:"required,omitempty"`
	Options  []string `json:"options,omitempty"`
}

type PluginAction struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Kind        string `json:"kind"`
	Danger      bool   `json:"danger,omitempty"`
	Description string `json:"description,omitempty"`
}

// PluginIndex is the complete marketplace response persisted after a source
// refresh. Every entry embeds its manifest so catalog reads never execute or
// fetch per-plugin content.
type PluginIndex struct {
	SchemaVersion int              `json:"schema_version"`
	Name          string           `json:"name,omitempty"`
	Plugins       []PluginManifest `json:"plugins"`
}

// DecodeIndex validates a marketplace index before it reaches SQLite.
func DecodeIndex(data []byte) (PluginIndex, error) {
	var index PluginIndex
	if err := json.Unmarshal(data, &index); err != nil {
		return PluginIndex{}, fmt.Errorf("decode plugin index: %w", err)
	}
	return NormalizeIndex(index)
}

// NormalizeIndex validates an index and returns canonical field values that
// are safe to persist and use as filesystem keys later.
func NormalizeIndex(index PluginIndex) (PluginIndex, error) {
	if index.SchemaVersion != ManifestSchemaVersion {
		return PluginIndex{}, fmt.Errorf("unsupported plugin index schema version %d", index.SchemaVersion)
	}
	index.Name = strings.TrimSpace(index.Name)
	if len(index.Plugins) == 0 {
		return PluginIndex{}, fmt.Errorf("plugin index has no plugins")
	}
	seen := make(map[string]struct{}, len(index.Plugins))
	plugins := make([]PluginManifest, 0, len(index.Plugins))
	for _, manifest := range index.Plugins {
		normalized, err := NormalizeManifest(manifest)
		if err != nil {
			return PluginIndex{}, err
		}
		if _, exists := seen[normalized.ID]; exists {
			return PluginIndex{}, fmt.Errorf("plugin index contains duplicate id %q", normalized.ID)
		}
		seen[normalized.ID] = struct{}{}
		plugins = append(plugins, normalized)
	}
	index.Plugins = plugins
	return index, nil
}

// NormalizeManifest only permits declarative configuration and a built-in or
// WASM runtime. Go shared libraries and browser JavaScript are intentionally
// excluded because they are not portable or isolated enough for remote code.
func NormalizeManifest(manifest PluginManifest) (PluginManifest, error) {
	if manifest.Definition != nil {
		d := manifest.Definition
		if err := d.Validate(); err != nil {
			return PluginManifest{}, err
		}
		if d.ID != manifest.ID || d.Version != manifest.Version || d.Runtime != manifest.Runtime.Kind {
			return PluginManifest{}, fmt.Errorf("plugin definition differs from manifest")
		}
	}
	if manifest.SchemaVersion != ManifestSchemaVersion {
		return PluginManifest{}, fmt.Errorf("plugin %q has unsupported schema version %d", manifest.ID, manifest.SchemaVersion)
	}
	manifest.ID = strings.TrimSpace(manifest.ID)
	if !validPluginID(manifest.ID) {
		return PluginManifest{}, fmt.Errorf("invalid plugin id %q", manifest.ID)
	}
	manifest.Version = strings.TrimSpace(manifest.Version)
	if manifest.Version == "" || len(manifest.Version) > 128 {
		return PluginManifest{}, fmt.Errorf("plugin %q has invalid version", manifest.ID)
	}
	manifest.Name = strings.TrimSpace(manifest.Name)
	if manifest.Name == "" || len(manifest.Name) > 160 {
		return PluginManifest{}, fmt.Errorf("plugin %q has invalid name", manifest.ID)
	}
	manifest.Description = strings.TrimSpace(manifest.Description)
	manifest.Category = strings.TrimSpace(manifest.Category)
	manifest.MinHostVersion = strings.TrimSpace(manifest.MinHostVersion)
	if manifest.ConfigSchemaVersion < 0 || manifest.DataSchemaVersion < 0 {
		return PluginManifest{}, fmt.Errorf("plugin %q has invalid schema version", manifest.ID)
	}
	manifest.Runtime.Kind = strings.ToLower(strings.TrimSpace(manifest.Runtime.Kind))
	manifest.Runtime.Module = strings.TrimSpace(manifest.Runtime.Module)
	switch manifest.Runtime.Kind {
	case RuntimeKindBuiltin:
		if manifest.Runtime.Module != "" {
			return PluginManifest{}, fmt.Errorf("built-in plugin %q must not declare a runtime module", manifest.ID)
		}
		if manifest.Package.URL != "" || manifest.Package.SHA256 != "" || manifest.Package.CommitSHA != "" {
			return PluginManifest{}, fmt.Errorf("built-in plugin %q must not declare a package", manifest.ID)
		}
	case RuntimeKindWASM:
		if !validPackagePath(manifest.Runtime.Module) {
			return PluginManifest{}, fmt.Errorf("plugin %q has invalid WASM module path", manifest.ID)
		}
		if err := normalizePackage(&manifest.Package); err != nil {
			return PluginManifest{}, fmt.Errorf("plugin %q package: %w", manifest.ID, err)
		}
	default:
		return PluginManifest{}, fmt.Errorf("plugin %q runtime %q is not supported", manifest.ID, manifest.Runtime.Kind)
	}

	permissions, err := normalizeUniqueKeys(manifest.Permissions, validPermission, "permission")
	if err != nil {
		return PluginManifest{}, fmt.Errorf("plugin %q %w", manifest.ID, err)
	}
	manifest.Permissions = permissions
	if manifest.Definition != nil {
		d := manifest.Definition
		d.LegacyUI = false
		allowed := map[string]bool{}
		for _, p := range permissions {
			allowed[p] = true
		}
		known := map[string]bool{"data.read": true, "data.write": true, "log.write": true, "notification.send": true, "http.fetch": true, "files.read": true, "files.copy": true, "files.upload": true, "task.progress": true, "events.subscribe": true}
		for _, p := range d.Permissions {
			if !allowed[p] || !known[p] {
				return PluginManifest{}, fmt.Errorf("plugin capability not declared or registered: %s", p)
			}
		}
		if len(d.Subscriptions) > 0 && !allowed["events.subscribe"] {
			return PluginManifest{}, fmt.Errorf("event subscription capability required")
		}
	}
	config, err := normalizeConfigFields(manifest.Config)
	if err != nil {
		return PluginManifest{}, fmt.Errorf("plugin %q config: %w", manifest.ID, err)
	}
	manifest.Config = config
	actions, err := normalizeActions(manifest.Actions)
	if err != nil {
		return PluginManifest{}, fmt.Errorf("plugin %q actions: %w", manifest.ID, err)
	}
	manifest.Actions = actions
	return manifest, nil
}

func normalizePackage(pkg *PluginPackage) error {
	if pkg == nil {
		return fmt.Errorf("package is required")
	}
	pkg.URL = strings.TrimSpace(pkg.URL)
	pkg.SHA256 = strings.ToLower(strings.TrimSpace(pkg.SHA256))
	pkg.CommitSHA = strings.ToLower(strings.TrimSpace(pkg.CommitSHA))
	if err := validateHTTPSURL(pkg.URL); err != nil {
		return err
	}
	if !validSHA256(pkg.SHA256) {
		return fmt.Errorf("sha256 must be 64 lowercase hexadecimal characters")
	}
	if !validCommitSHA(pkg.CommitSHA) {
		return fmt.Errorf("commit_sha must be a 40-character hexadecimal Git commit")
	}
	return nil
}

func normalizeConfigFields(fields []PluginConfigField) ([]PluginConfigField, error) {
	seen := make(map[string]struct{}, len(fields))
	result := make([]PluginConfigField, 0, len(fields))
	for _, field := range fields {
		field.Key = strings.TrimSpace(field.Key)
		field.Type = strings.ToLower(strings.TrimSpace(field.Type))
		field.Label = strings.TrimSpace(field.Label)
		if !validPluginKey(field.Key) {
			return nil, fmt.Errorf("invalid field key %q", field.Key)
		}
		if _, exists := seen[field.Key]; exists {
			return nil, fmt.Errorf("duplicate field key %q", field.Key)
		}
		if !validConfigFieldType(field.Type) {
			return nil, fmt.Errorf("unsupported field type %q", field.Type)
		}
		if field.Label == "" {
			return nil, fmt.Errorf("field %q has no label", field.Key)
		}
		options, err := normalizeOptions(field.Options)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", field.Key, err)
		}
		if field.Type == "select" && len(options) == 0 {
			return nil, fmt.Errorf("field %q select needs options", field.Key)
		}
		field.Options = options
		seen[field.Key] = struct{}{}
		result = append(result, field)
	}
	return result, nil
}

func normalizeActions(actions []PluginAction) ([]PluginAction, error) {
	seen := make(map[string]struct{}, len(actions))
	result := make([]PluginAction, 0, len(actions))
	for _, action := range actions {
		action.ID = strings.TrimSpace(action.ID)
		action.Label = strings.TrimSpace(action.Label)
		action.Kind = strings.ToLower(strings.TrimSpace(action.Kind))
		action.Description = strings.TrimSpace(action.Description)
		if !validPluginKey(action.ID) {
			return nil, fmt.Errorf("invalid action id %q", action.ID)
		}
		if _, exists := seen[action.ID]; exists {
			return nil, fmt.Errorf("duplicate action id %q", action.ID)
		}
		if action.Label == "" {
			return nil, fmt.Errorf("action %q has no label", action.ID)
		}
		if action.Kind != "run" && action.Kind != "probe" {
			return nil, fmt.Errorf("action %q has unsupported kind %q", action.ID, action.Kind)
		}
		seen[action.ID] = struct{}{}
		result = append(result, action)
	}
	return result, nil
}

func normalizeUniqueKeys(values []string, valid func(string) bool, kind string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if !valid(value) {
			return nil, fmt.Errorf("invalid %s %q", kind, value)
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result, nil
}

func normalizeOptions(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || len(value) > 160 {
			return nil, fmt.Errorf("invalid option")
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result, nil
}

func validConfigFieldType(value string) bool {
	switch value {
	case "boolean", "number", "path", "secret", "select", "text", "textarea", "url":
		return true
	default:
		return false
	}
}

func validPluginID(value string) bool {
	if len(value) < 2 || len(value) > 96 || strings.Contains(value, "..") {
		return false
	}
	for index, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			if index == 0 && (r == '-' || r == '.') {
				return false
			}
			continue
		}
		return false
	}
	return !strings.HasSuffix(value, "-") && !strings.HasSuffix(value, ".")
}

func validPluginKey(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for index, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			if index == 0 && r == '-' {
				return false
			}
			continue
		}
		return false
	}
	return !strings.HasSuffix(value, "-")
}

func validPermission(value string) bool {
	if value == "" || len(value) > 96 || strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") || strings.Contains(value, "..") {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func validPackagePath(value string) bool {
	if value == "" || len(value) > 240 || strings.Contains(value, "\\") || path.IsAbs(value) {
		return false
	}
	clean := path.Clean(value)
	return clean == value && clean != "." && !strings.HasPrefix(clean, "../") && strings.HasSuffix(clean, ".wasm")
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validCommitSHA(value string) bool {
	if len(value) != 40 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validateHTTPSURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed == nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return fmt.Errorf("must be an HTTPS URL")
	}
	return nil
}

func manifestDigest(manifest PluginManifest) (string, string, error) {
	data, err := json.Marshal(manifest)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(data)
	return string(data), hex.EncodeToString(sum[:]), nil
}
