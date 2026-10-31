package plugins

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
)

const DatabaseName = "plugins.db"

const (
	InstallStateRegistered = "registered"
	InstallStateInstalled  = "installed"
	InstallStateDisabled   = "disabled" // Kept for legacy records created by early marketplace builds.
)

var (
	ErrPluginNotInstalled   = errors.New("plugin is not installed")
	ErrPluginNotReady       = errors.New("plugin package is not installed")
	ErrSecretStoreRequired  = errors.New("plugin secrets require the host secret store")
	ErrPluginConfigNotFound = errors.New("plugin config field is not declared")
)

// Store owns marketplace metadata and plugin-owned persistent data. It never
// exposes the core configuration database to a plugin.
type Store struct {
	configDir string
	rootDir   string
	dbPath    string
	db        *sql.DB
	now       func() time.Time
	installMu sync.Mutex
	secretMu  sync.Mutex
}

type Source struct {
	ID            int64  `json:"id"`
	Kind          string `json:"kind"`
	URL           string `json:"url"`
	NormalizedURL string `json:"normalized_url"`
	IndexURL      string `json:"index_url"`
	Branch        string `json:"branch,omitempty"`
	Enabled       bool   `json:"enabled"`
	TrustLevel    string `json:"trust_level"`
	ETag          string `json:"etag,omitempty"`
	LastModified  string `json:"last_modified,omitempty"`
	LastCommit    string `json:"last_commit,omitempty"`
	LastSyncedAt  string `json:"last_synced_at,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type CatalogItem struct {
	Source         Source         `json:"source"`
	Manifest       PluginManifest `json:"manifest"`
	ManifestSHA256 string         `json:"manifest_sha256"`
	UpdatedAt      string         `json:"updated_at"`
}

type Installation struct {
	PluginID            string         `json:"plugin_id"`
	SourceID            int64          `json:"source_id"`
	Version             string         `json:"version"`
	CommitSHA           string         `json:"commit_sha,omitempty"`
	PackageSHA256       string         `json:"package_sha256,omitempty"`
	PackageDir          string         `json:"package_dir"`
	DataDir             string         `json:"data_dir"`
	Enabled             bool           `json:"enabled"`
	State               string         `json:"state"`
	Manifest            PluginManifest `json:"manifest"`
	ConfigSchemaVersion int            `json:"config_schema_version"`
	DataSchemaVersion   int            `json:"data_schema_version"`
	InstalledAt         string         `json:"installed_at"`
	UpdatedAt           string         `json:"updated_at"`
	LastError           string         `json:"last_error,omitempty"`
}

// Open creates the marketplace store below the configured data directory.
// Package releases and plugin-owned data are intentionally separate from the
// executable application directory and from config.db.
func Open(configDir string) (*Store, error) {
	configDir = strings.TrimSpace(configDir)
	if configDir == "" {
		return nil, fmt.Errorf("plugin config directory is empty")
	}
	rootDir := filepath.Join(configDir, "plugins")
	for _, directory := range []string{
		rootDir,
		filepath.Join(rootDir, "packages"),
		filepath.Join(rootDir, "data"),
	} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return nil, err
		}
	}
	dbPath := filepath.Join(configDir, DatabaseName)
	db, err := core.OpenSQLiteDB(dbPath, core.SQLiteBusyNormalMS)
	if err != nil {
		return nil, err
	}
	store := &Store{
		configDir: configDir,
		rootDir:   rootDir,
		dbPath:    dbPath,
		db:        db,
		now:       time.Now,
	}
	if err := store.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) DatabasePath() string {
	if s == nil {
		return ""
	}
	return s.dbPath
}

func (s *Store) RootDir() string {
	if s == nil {
		return ""
	}
	return s.rootDir
}

func (s *Store) initSchema() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("plugin store is not open")
	}
	_, err := s.db.Exec(`
		PRAGMA foreign_keys = ON;
		CREATE TABLE IF NOT EXISTS plugin_sources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_kind TEXT NOT NULL,
			url TEXT NOT NULL,
			normalized_url TEXT NOT NULL UNIQUE,
			index_url TEXT NOT NULL,
			branch TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			trust_level TEXT NOT NULL DEFAULT 'untrusted',
			etag TEXT NOT NULL DEFAULT '',
			last_modified TEXT NOT NULL DEFAULT '',
			last_commit TEXT NOT NULL DEFAULT '',
			last_synced_at TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS plugin_catalog (
			source_id INTEGER NOT NULL,
			plugin_id TEXT NOT NULL,
			version TEXT NOT NULL,
			manifest_json TEXT NOT NULL,
			manifest_sha256 TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (source_id, plugin_id),
			FOREIGN KEY (source_id) REFERENCES plugin_sources(id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS idx_plugin_catalog_plugin ON plugin_catalog(plugin_id);
		CREATE TABLE IF NOT EXISTS plugin_installs (
			plugin_id TEXT PRIMARY KEY,
			source_id INTEGER NOT NULL,
			version TEXT NOT NULL,
			commit_sha TEXT NOT NULL DEFAULT '',
			package_sha256 TEXT NOT NULL DEFAULT '',
			package_dir TEXT NOT NULL,
			data_dir TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 0,
			state TEXT NOT NULL,
			manifest_json TEXT NOT NULL,
			config_schema_version INTEGER NOT NULL DEFAULT 0,
			data_schema_version INTEGER NOT NULL DEFAULT 0,
			installed_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			last_error TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (source_id) REFERENCES plugin_sources(id)
		);
		CREATE INDEX IF NOT EXISTS idx_plugin_installs_source ON plugin_installs(source_id);
		CREATE TABLE IF NOT EXISTS plugin_config (
			plugin_id TEXT NOT NULL,
			key TEXT NOT NULL,
			value_json TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (plugin_id, key),
			FOREIGN KEY (plugin_id) REFERENCES plugin_installs(plugin_id) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS plugin_state (
			plugin_id TEXT NOT NULL,
			key TEXT NOT NULL,
			value_json TEXT NOT NULL,
			expires_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL,
			PRIMARY KEY (plugin_id, key),
			FOREIGN KEY (plugin_id) REFERENCES plugin_installs(plugin_id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS idx_plugin_state_expiry ON plugin_state(expires_at);
		CREATE TABLE IF NOT EXISTS plugin_migrations (
			plugin_id TEXT NOT NULL,
			migration_id TEXT NOT NULL,
			checksum TEXT NOT NULL,
			applied_at TEXT NOT NULL,
			PRIMARY KEY (plugin_id, migration_id),
			FOREIGN KEY (plugin_id) REFERENCES plugin_installs(plugin_id) ON DELETE CASCADE
		);
	`)
	return err
}

// AddSource records a user-provided GitHub plugin source. Adding a source does
// not fetch, install, or execute anything; a later refresh operation can use
// Source.IndexURL with conditional HTTP headers.
func (s *Store) AddSource(ctx context.Context, input SourceInput) (Source, error) {
	spec, err := NormalizeSource(input)
	if err != nil {
		return Source{}, err
	}
	if spec.Kind == SourceKindBuiltin {
		return Source{}, fmt.Errorf("built-in source is managed by Flowpan")
	}
	return s.upsertSource(ctx, spec, "untrusted", false)
}

// EnsureBuiltinSource installs or refreshes the local source catalog. This is
// metadata-only: existing Go implementations remain the running built-ins.
func (s *Store) EnsureBuiltinSource(ctx context.Context) (Source, error) {
	spec, err := NormalizeSource(SourceInput{URL: BuiltinSourceURL})
	if err != nil {
		return Source{}, err
	}
	source, err := s.upsertSource(ctx, spec, "builtin", true)
	if err != nil {
		return Source{}, err
	}
	if err := s.ReplaceCatalog(ctx, source.ID, BuiltinIndex()); err != nil {
		return Source{}, err
	}
	return s.GetSource(ctx, source.ID)
}

func (s *Store) upsertSource(ctx context.Context, spec SourceSpec, trustLevel string, forceEnabled bool) (Source, error) {
	if s == nil || s.db == nil {
		return Source{}, fmt.Errorf("plugin store is not open")
	}
	now := s.timestamp()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO plugin_sources (
			source_kind, url, normalized_url, index_url, branch, enabled, trust_level, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(normalized_url) DO UPDATE SET
			source_kind = excluded.source_kind,
			url = excluded.url,
			index_url = excluded.index_url,
			branch = excluded.branch,
			enabled = CASE WHEN ? THEN 1 ELSE plugin_sources.enabled END,
			trust_level = CASE WHEN ? THEN excluded.trust_level ELSE plugin_sources.trust_level END,
			updated_at = excluded.updated_at
	`, spec.Kind, spec.URL, spec.NormalizedURL, spec.IndexURL, spec.Branch, 1, trustLevel, now, now, boolToInt(forceEnabled), boolToInt(forceEnabled)); err != nil {
		return Source{}, err
	}
	return s.getSourceByNormalizedURL(ctx, spec.NormalizedURL)
}

func (s *Store) GetSource(ctx context.Context, id int64) (Source, error) {
	if id <= 0 {
		return Source{}, sql.ErrNoRows
	}
	return scanSource(s.db.QueryRowContext(ctx, sourceSelect+` WHERE id = ?`, id))
}

func (s *Store) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, sourceSelect+` ORDER BY CASE source_kind WHEN 'builtin' THEN 0 ELSE 1 END, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []Source{}
	for rows.Next() {
		item, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) SetSourceEnabled(ctx context.Context, id int64, enabled bool) error {
	if id <= 0 {
		return sql.ErrNoRows
	}
	result, err := s.db.ExecContext(ctx, `UPDATE plugin_sources SET enabled = ?, updated_at = ? WHERE id = ?`, boolToInt(enabled), s.timestamp(), id)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RecordSourceSyncError keeps the last catalog failure with the source rather
// than returning an opaque transient error to the UI. It intentionally stores
// only a bounded error message and never request headers or credentials.
func (s *Store) RecordSourceSyncError(ctx context.Context, id int64, syncErr error) error {
	if id <= 0 {
		return sql.ErrNoRows
	}
	message := "插件目录同步失败"
	if syncErr != nil && strings.TrimSpace(syncErr.Error()) != "" {
		message = strings.TrimSpace(syncErr.Error())
	}
	if len(message) > 800 {
		message = message[:800]
	}
	result, err := s.db.ExecContext(ctx, `UPDATE plugin_sources SET last_error = ?, updated_at = ? WHERE id = ?`, message, s.timestamp(), id)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ReplaceCatalog atomically stores a fully validated marketplace index. The
// caller remains responsible for fetching it with a pinned HTTPS source.
func (s *Store) ReplaceCatalog(ctx context.Context, sourceID int64, index PluginIndex) error {
	if sourceID <= 0 {
		return sql.ErrNoRows
	}
	index, err := NormalizeIndex(index)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var found int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM plugin_sources WHERE id = ?`, sourceID).Scan(&found); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM plugin_catalog WHERE source_id = ?`, sourceID); err != nil {
		return err
	}
	now := s.timestamp()
	for _, manifest := range index.Plugins {
		manifestJSON, digest, err := manifestDigest(manifest)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO plugin_catalog (source_id, plugin_id, version, manifest_json, manifest_sha256, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, sourceID, manifest.ID, manifest.Version, manifestJSON, digest, now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE plugin_sources
		SET last_synced_at = ?, last_error = '', updated_at = ?
		WHERE id = ?
	`, now, now, sourceID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListCatalog(ctx context.Context, sourceID int64) ([]CatalogItem, error) {
	query := `
		SELECT ` + sourceColumns(`s`) + `, c.manifest_json, c.manifest_sha256, c.updated_at
		FROM plugin_catalog c
		JOIN plugin_sources s ON s.id = c.source_id
	`
	args := []any{}
	if sourceID > 0 {
		query += ` WHERE c.source_id = ?`
		args = append(args, sourceID)
	}
	query += ` ORDER BY s.id, c.plugin_id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []CatalogItem{}
	for rows.Next() {
		item, err := scanCatalogItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// InstallCatalogPlugin records a catalog item in the isolated plugin store.
// Built-ins are already compiled into the host and are immediately installable.
// Remote packages remain registered until InstallRemoteCatalogPlugin verifies
// and extracts the immutable package release.
func (s *Store) InstallCatalogPlugin(ctx context.Context, sourceID int64, pluginID string) (Installation, error) {
	manifest, manifestJSON, err := s.catalogManifest(ctx, sourceID, pluginID)
	if err != nil {
		return Installation{}, err
	}
	if manifest.Runtime.Kind == RuntimeKindWASM {
		dataDir := s.pluginDataDir(manifest.ID)
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return Installation{}, err
		}
		return s.upsertInstallation(ctx, sourceID, manifest, manifestJSON, packageReleaseDir(s, manifest), dataDir, InstallStateRegistered)
	}
	packageDir := s.builtinPackageDir(manifest.ID)
	dataDir := s.pluginDataDir(manifest.ID)
	for _, directory := range []string{dataDir, packageDir} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return Installation{}, err
		}
	}
	return s.upsertInstallation(ctx, sourceID, manifest, manifestJSON, packageDir, dataDir, InstallStateInstalled)
}

func (s *Store) catalogManifest(ctx context.Context, sourceID int64, pluginID string) (PluginManifest, string, error) {
	pluginID = strings.TrimSpace(pluginID)
	if sourceID <= 0 || !validPluginID(pluginID) {
		return PluginManifest{}, "", sql.ErrNoRows
	}
	var manifestJSON string
	if err := s.db.QueryRowContext(ctx, `
		SELECT manifest_json FROM plugin_catalog WHERE source_id = ? AND plugin_id = ?
	`, sourceID, pluginID).Scan(&manifestJSON); err != nil {
		return PluginManifest{}, "", err
	}
	var manifest PluginManifest
	if err := json.Unmarshal([]byte(manifestJSON), &manifest); err != nil {
		return PluginManifest{}, "", fmt.Errorf("decode stored plugin manifest: %w", err)
	}
	manifest, err := NormalizeManifest(manifest)
	if err != nil {
		return PluginManifest{}, "", err
	}
	canonicalJSON, _, err := manifestDigest(manifest)
	if err != nil {
		return PluginManifest{}, "", err
	}
	return manifest, canonicalJSON, nil
}

// upsertInstallation only persists metadata for a package release that has
// already been verified or has been intentionally registered for a later
// verified download. It never executes a runtime module.
func (s *Store) upsertInstallation(ctx context.Context, sourceID int64, manifest PluginManifest, manifestJSON string, packageDir string, dataDir string, state string) (Installation, error) {
	if state != InstallStateRegistered && state != InstallStateInstalled {
		return Installation{}, fmt.Errorf("invalid plugin installation state %q", state)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return Installation{}, err
	}
	now := s.timestamp()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO plugin_installs (
			plugin_id, source_id, version, commit_sha, package_sha256, package_dir, data_dir,
			enabled, state, manifest_json, config_schema_version, data_schema_version, installed_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(plugin_id) DO UPDATE SET
			source_id = excluded.source_id,
			version = excluded.version,
			commit_sha = excluded.commit_sha,
			package_sha256 = excluded.package_sha256,
			package_dir = CASE
				WHEN plugin_installs.version = excluded.version
				 AND plugin_installs.package_sha256 = excluded.package_sha256
				 AND plugin_installs.state = 'installed'
				THEN plugin_installs.package_dir
				ELSE excluded.package_dir
			END,
			data_dir = excluded.data_dir,
			enabled = CASE
				WHEN plugin_installs.version = excluded.version
				 AND plugin_installs.package_sha256 = excluded.package_sha256
				 AND plugin_installs.state = 'installed'
				THEN plugin_installs.enabled
				ELSE 0
			END,
			state = CASE
				WHEN plugin_installs.version = excluded.version
				 AND plugin_installs.package_sha256 = excluded.package_sha256
				 AND plugin_installs.state = 'installed'
				THEN plugin_installs.state
				ELSE excluded.state
			END,
			manifest_json = excluded.manifest_json,
			config_schema_version = excluded.config_schema_version,
			data_schema_version = excluded.data_schema_version,
			installed_at = CASE
				WHEN excluded.state = 'installed' AND plugin_installs.state <> 'installed'
				THEN excluded.installed_at
				ELSE plugin_installs.installed_at
			END,
			updated_at = excluded.updated_at,
			last_error = ''
	`, manifest.ID, sourceID, manifest.Version, manifest.Package.CommitSHA, manifest.Package.SHA256,
		packageDir, dataDir, state, manifestJSON, manifest.ConfigSchemaVersion,
		manifest.DataSchemaVersion, now, now); err != nil {
		return Installation{}, err
	}
	return s.GetInstallation(ctx, manifest.ID)
}

func (s *Store) GetInstallation(ctx context.Context, pluginID string) (Installation, error) {
	pluginID = strings.TrimSpace(pluginID)
	if !validPluginID(pluginID) {
		return Installation{}, ErrPluginNotInstalled
	}
	installation, err := scanInstallation(s.db.QueryRowContext(ctx, installationSelect+` WHERE plugin_id = ?`, pluginID))
	if errors.Is(err, sql.ErrNoRows) {
		return Installation{}, ErrPluginNotInstalled
	}
	return installation, err
}

func (s *Store) ListInstallations(ctx context.Context) ([]Installation, error) {
	rows, err := s.db.QueryContext(ctx, installationSelect+` ORDER BY plugin_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []Installation{}
	for rows.Next() {
		item, err := scanInstallation(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) SetInstallationEnabled(ctx context.Context, pluginID string, enabled bool) error {
	pluginID = strings.TrimSpace(pluginID)
	if !validPluginID(pluginID) {
		return ErrPluginNotInstalled
	}
	installation, err := s.GetInstallation(ctx, pluginID)
	if err != nil {
		return err
	}
	if enabled && installation.State != InstallStateInstalled {
		return ErrPluginNotReady
	}
	result, err := s.db.ExecContext(ctx, `UPDATE plugin_installs SET enabled = ?, updated_at = ? WHERE plugin_id = ?`, boolToInt(enabled), s.timestamp(), pluginID)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrPluginNotInstalled
	}
	return nil
}

// SetPluginConfig persists one declarative configuration value. Secret fields
// deliberately fail until the host secret vault is implemented, preventing
// plaintext remote-plugin secrets from entering plugins.db.
func (s *Store) SetPluginConfig(ctx context.Context, pluginID string, key string, value json.RawMessage) error {
	installation, err := s.GetInstallation(ctx, pluginID)
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !validPluginKey(key) {
		return ErrPluginConfigNotFound
	}
	field, found := manifestConfigField(installation.Manifest, key)
	if !found {
		return ErrPluginConfigNotFound
	}
	if field.Type == "secret" {
		return ErrSecretStoreRequired
	}
	value = append(json.RawMessage(nil), value...)
	if len(value) == 0 || len(value) > 1<<20 || !json.Valid(value) {
		return fmt.Errorf("plugin config value must be valid JSON up to 1 MiB")
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO plugin_config (plugin_id, key, value_json, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(plugin_id, key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at
	`, installation.PluginID, key, string(value), s.timestamp())
	return err
}

func (s *Store) PluginConfig(ctx context.Context, pluginID string) (map[string]json.RawMessage, error) {
	if _, err := s.GetInstallation(ctx, pluginID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, value_json FROM plugin_config WHERE plugin_id = ? ORDER BY key`, strings.TrimSpace(pluginID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	values := map[string]json.RawMessage{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = json.RawMessage(value)
	}
	return values, rows.Err()
}

func (s *Store) PutPluginState(ctx context.Context, pluginID string, key string, value json.RawMessage, expiresAt time.Time) error {
	installation, err := s.GetInstallation(ctx, pluginID)
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !validPluginKey(key) {
		return fmt.Errorf("invalid plugin state key")
	}
	value = append(json.RawMessage(nil), value...)
	if len(value) == 0 || len(value) > 1<<20 || !json.Valid(value) {
		return fmt.Errorf("plugin state value must be valid JSON up to 1 MiB")
	}
	expires := ""
	if !expiresAt.IsZero() {
		expires = expiresAt.UTC().Format(time.RFC3339)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO plugin_state (plugin_id, key, value_json, expires_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(plugin_id, key) DO UPDATE SET
			value_json = excluded.value_json,
			expires_at = excluded.expires_at,
			updated_at = excluded.updated_at
	`, installation.PluginID, key, string(value), expires, s.timestamp())
	return err
}

func (s *Store) PluginState(ctx context.Context, pluginID string, now time.Time) (map[string]json.RawMessage, error) {
	if _, err := s.GetInstallation(ctx, pluginID); err != nil {
		return nil, err
	}
	if now.IsZero() {
		now = s.now()
	}
	cutoff := now.UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM plugin_state WHERE plugin_id = ? AND expires_at <> '' AND expires_at <= ?`, strings.TrimSpace(pluginID), cutoff); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, value_json FROM plugin_state WHERE plugin_id = ? ORDER BY key`, strings.TrimSpace(pluginID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	values := map[string]json.RawMessage{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = json.RawMessage(value)
	}
	return values, rows.Err()
}

func (s *Store) pluginDataDir(pluginID string) string {
	return filepath.Join(s.rootDir, "data", pluginID)
}

func (s *Store) pluginReleasesDir(pluginID string) string {
	return filepath.Join(s.rootDir, "packages", pluginID, "releases")
}

func (s *Store) builtinPackageDir(pluginID string) string {
	return filepath.Join(s.rootDir, "packages", pluginID, "builtin")
}

func (s *Store) timestamp() string {
	now := time.Now
	if s != nil && s.now != nil {
		now = s.now
	}
	return now().UTC().Format(time.RFC3339)
}

const sourceSelect = `SELECT ` + sourceColumnList + ` FROM plugin_sources`

const sourceColumnList = `id, source_kind, url, normalized_url, index_url, branch, enabled, trust_level, etag, last_modified, last_commit, last_synced_at, last_error, created_at, updated_at`

func sourceColumns(alias string) string {
	columns := strings.Split(sourceColumnList, ", ")
	for index, column := range columns {
		columns[index] = alias + "." + column
	}
	return strings.Join(columns, ", ")
}

type sourceScanner interface {
	Scan(dest ...any) error
}

func scanSource(row sourceScanner) (Source, error) {
	var source Source
	err := scanSourceInto(row, &source)
	return source, err
}

func scanSourceInto(row sourceScanner, source *Source) error {
	if source == nil {
		return fmt.Errorf("plugin source target is nil")
	}
	var enabled int
	if err := row.Scan(
		&source.ID, &source.Kind, &source.URL, &source.NormalizedURL, &source.IndexURL, &source.Branch,
		&enabled, &source.TrustLevel, &source.ETag, &source.LastModified, &source.LastCommit,
		&source.LastSyncedAt, &source.LastError, &source.CreatedAt, &source.UpdatedAt,
	); err != nil {
		return err
	}
	source.Enabled = enabled != 0
	return nil
}

func scanCatalogItem(row sourceScanner) (CatalogItem, error) {
	var item CatalogItem
	var enabled int
	var manifestJSON string
	if err := row.Scan(
		&item.Source.ID, &item.Source.Kind, &item.Source.URL, &item.Source.NormalizedURL, &item.Source.IndexURL, &item.Source.Branch,
		&enabled, &item.Source.TrustLevel, &item.Source.ETag, &item.Source.LastModified, &item.Source.LastCommit,
		&item.Source.LastSyncedAt, &item.Source.LastError, &item.Source.CreatedAt, &item.Source.UpdatedAt,
		&manifestJSON, &item.ManifestSHA256, &item.UpdatedAt,
	); err != nil {
		return CatalogItem{}, err
	}
	if err := json.Unmarshal([]byte(manifestJSON), &item.Manifest); err != nil {
		return CatalogItem{}, fmt.Errorf("decode stored plugin manifest: %w", err)
	}
	item.Source.Enabled = enabled != 0
	return item, nil
}

const installationSelect = `
	SELECT plugin_id, source_id, version, commit_sha, package_sha256, package_dir, data_dir,
	       enabled, state, manifest_json, config_schema_version, data_schema_version,
	       installed_at, updated_at, last_error
	FROM plugin_installs`

func scanInstallation(row sourceScanner) (Installation, error) {
	var installation Installation
	var enabled int
	var manifestJSON string
	if err := row.Scan(
		&installation.PluginID, &installation.SourceID, &installation.Version, &installation.CommitSHA,
		&installation.PackageSHA256, &installation.PackageDir, &installation.DataDir, &enabled,
		&installation.State, &manifestJSON, &installation.ConfigSchemaVersion, &installation.DataSchemaVersion,
		&installation.InstalledAt, &installation.UpdatedAt, &installation.LastError,
	); err != nil {
		return Installation{}, err
	}
	if err := json.Unmarshal([]byte(manifestJSON), &installation.Manifest); err != nil {
		return Installation{}, fmt.Errorf("decode installed plugin manifest: %w", err)
	}
	installation.Enabled = enabled != 0
	return installation, nil
}

func (s *Store) getSourceByNormalizedURL(ctx context.Context, normalizedURL string) (Source, error) {
	return scanSource(s.db.QueryRowContext(ctx, sourceSelect+` WHERE normalized_url = ?`, normalizedURL))
}

func manifestConfigField(manifest PluginManifest, key string) (PluginConfigField, bool) {
	for _, field := range manifest.Config {
		if field.Key == key {
			return field, true
		}
	}
	return PluginConfigField{}, false
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
