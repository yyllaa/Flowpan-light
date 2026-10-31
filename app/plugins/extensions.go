package plugins

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flowpan/app/pluginapi"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *Store) InitExtensions(ctx context.Context) error {
	_, e := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS plugin_secrets(plugin_id TEXT NOT NULL,key TEXT NOT NULL,ciphertext TEXT NOT NULL,PRIMARY KEY(plugin_id,key));
 CREATE TABLE IF NOT EXISTS plugin_grants(plugin_id TEXT PRIMARY KEY,scope TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS plugin_revisions(plugin_id TEXT PRIMARY KEY,snapshot TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS plugin_lifecycle(plugin_id TEXT PRIMARY KEY,snapshot TEXT NOT NULL);`)
	if e != nil {
		return e
	}
	rows, e := s.db.QueryContext(ctx, `SELECT snapshot FROM plugin_lifecycle`)
	if e != nil {
		return e
	}
	var pending []pluginBackup
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			rows.Close()
			return e
		}
		var b pluginBackup
		if e = json.Unmarshal([]byte(raw), &b); e != nil {
			rows.Close()
			return e
		}
		pending = append(pending, b)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, b := range pending {
		if e = s.restore(ctx, b); e != nil {
			return e
		}
		if _, e = s.db.ExecContext(ctx, `DELETE FROM plugin_lifecycle WHERE plugin_id=?`, b.ID); e != nil {
			return e
		}
	}
	return nil
}
func (s *Store) Definition(ctx context.Context, id string) (pluginapi.Definition, error) {
	i, e := s.GetInstallation(ctx, id)
	if e != nil {
		return pluginapi.Definition{}, e
	}
	if i.Manifest.Definition == nil {
		return pluginapi.Definition{}, fmt.Errorf("插件缺少运行合同")
	}
	return *i.Manifest.Definition, nil
}
func (s *Store) ConfigValues(ctx context.Context, id string) (map[string]any, map[string]bool, error) {
	raw, e := s.PluginConfig(ctx, id)
	if e != nil {
		return nil, nil, e
	}
	d, e := s.Definition(ctx, id)
	if e != nil {
		return nil, nil, e
	}
	out := map[string]any{}
	secrets := map[string]bool{}
	for _, f := range d.Fields {
		if f.Type == "secret" {
			out[f.Key] = ""
			var n int
			e = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM plugin_secrets WHERE plugin_id=? AND key=?`, id, f.Key).Scan(&n)
			if e != nil {
				return nil, nil, e
			}
			secrets[f.Key] = n > 0
			continue
		}
		if v, ok := raw[f.Key]; ok {
			var value any
			if e = json.Unmarshal(v, &value); e != nil {
				return nil, nil, e
			}
			out[f.Key] = value
		} else {
			switch f.Type {
			case "boolean":
				out[f.Key] = false
			case "number":
				out[f.Key] = float64(0)
			case "account-list", "directory-list":
				out[f.Key] = []string{}
			default:
				out[f.Key] = ""
			}
		}
	}
	return out, secrets, nil
}
func (s *Store) SaveValues(ctx context.Context, id string, values map[string]any) error {
	d, e := s.Definition(ctx, id)
	if e != nil {
		return e
	}
	for _, field := range d.Fields {
		if field.Type != "secret" || !field.Required {
			continue
		}
		value, provided := values[field.Key]
		if provided && value == nil {
			return fmt.Errorf("请填写%s", field.Label)
		}
		text, _ := value.(string)
		if text == "" {
			var count int
			if e = s.db.QueryRowContext(ctx, `SELECT count(*) FROM plugin_secrets WHERE plugin_id=? AND key=?`, id, field.Key).Scan(&count); e != nil {
				return e
			}
			if count == 0 {
				return fmt.Errorf("请填写%s", field.Label)
			}
		}
	}
	key, e := s.secretKey()
	if e != nil {
		return e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, f := range d.Fields {
		if f.ReadOnly {
			continue
		}
		v, ok := values[f.Key]
		if !ok {
			continue
		}
		if f.Type == "secret" {
			if v == nil {
				if _, e = tx.ExecContext(ctx, `DELETE FROM plugin_secrets WHERE plugin_id=? AND key=?`, id, f.Key); e != nil {
					return e
				}
				continue
			}
			text, ok := v.(string)
			if !ok || len(text) > 8192 {
				return fmt.Errorf("密钥格式错误")
			}
			if text == "" {
				continue
			}
			block, _ := aes.NewCipher(key)
			gcm, _ := cipher.NewGCM(block)
			nonce := make([]byte, gcm.NonceSize())
			if _, e = rand.Read(nonce); e != nil {
				return e
			}
			sealed := gcm.Seal(nonce, nonce, []byte(text), []byte(id+":"+f.Key))
			if _, e = tx.ExecContext(ctx, `INSERT INTO plugin_secrets VALUES(?,?,?) ON CONFLICT(plugin_id,key) DO UPDATE SET ciphertext=excluded.ciphertext`, id, f.Key, base64.StdEncoding.EncodeToString(sealed)); e != nil {
				return e
			}
			continue
		}
		b, e := json.Marshal(v)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO plugin_config VALUES(?,?,?,?) ON CONFLICT(plugin_id,key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, id, f.Key, string(b), s.timestamp()); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Store) secretKey() ([]byte, error) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	filename := filepath.Join(s.rootDir, "host-secrets.key")
	b, e := os.ReadFile(filename)
	if e == nil {
		if len(b) != 32 {
			return nil, fmt.Errorf("invalid host secret key")
		}
		return b, nil
	}
	if !os.IsNotExist(e) {
		return nil, e
	}
	b = make([]byte, 32)
	if _, e = rand.Read(b); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(e) {
		return os.ReadFile(filename)
	}
	if e != nil {
		return nil, e
	}
	_, e = f.Write(b)
	ce := f.Close()
	if e != nil {
		return nil, e
	}
	return b, ce
}

// Secret is host-only. The WASM ABI never returns raw secret values.
func (s *Store) Secret(ctx context.Context, id, key string) (string, error) {
	var sealed string
	if e := s.db.QueryRowContext(ctx, `SELECT ciphertext FROM plugin_secrets WHERE plugin_id=? AND key=?`, id, key).Scan(&sealed); e != nil {
		return "", fmt.Errorf("密钥尚未设置")
	}
	k, e := s.secretKey()
	if e != nil {
		return "", e
	}
	b, e := base64.StdEncoding.DecodeString(sealed)
	if e != nil {
		return "", e
	}
	block, _ := aes.NewCipher(k)
	gcm, _ := cipher.NewGCM(block)
	if len(b) < gcm.NonceSize() {
		return "", fmt.Errorf("invalid ciphertext")
	}
	plain, e := gcm.Open(nil, b[:gcm.NonceSize()], b[gcm.NonceSize():], []byte(id+":"+key))
	return string(plain), e
}
func (s *Store) Grants(ctx context.Context, id string) (pluginapi.Scope, error) {
	var raw string
	e := s.db.QueryRowContext(ctx, `SELECT scope FROM plugin_grants WHERE plugin_id=?`, id).Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		return pluginapi.Scope{}, nil
	}
	if e != nil {
		return pluginapi.Scope{}, e
	}
	var scope pluginapi.Scope
	e = json.Unmarshal([]byte(raw), &scope)
	return scope, e
}
func (s *Store) SaveGrants(ctx context.Context, id string, scope pluginapi.Scope) error {
	if _, e := s.GetInstallation(ctx, id); e != nil {
		return e
	}
	if len(scope.Accounts) > 50 || len(scope.Directories) > 50 {
		return fmt.Errorf("授权范围过多")
	}
	for _, p := range scope.Directories {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("目录范围不能为空")
		}
	}
	b, _ := json.Marshal(scope)
	_, e := s.db.ExecContext(ctx, `INSERT INTO plugin_grants VALUES(?,?) ON CONFLICT(plugin_id) DO UPDATE SET scope=excluded.scope`, id, string(b))
	return e
}
func (s *Store) RefreshSource(ctx context.Context, id int64, client *http.Client) error {
	source, e := s.GetSource(ctx, id)
	if e != nil {
		return e
	}
	if source.Kind == SourceKindBuiltin {
		_, e = s.EnsureBuiltinSource(ctx)
		return e
	}
	if !source.Enabled {
		return fmt.Errorf("插件源已停用")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", source.IndexURL, nil)
	if e != nil {
		return e
	}
	req.Header.Set("If-None-Match", source.ETag)
	req.Header.Set("If-Modified-Since", source.LastModified)
	res, e := safeGitHubHTTPClient(client).Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode == 304 {
		_, e = s.db.ExecContext(ctx, `UPDATE plugin_sources SET last_synced_at=?,last_error='' WHERE id=?`, s.timestamp(), id)
		return e
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("插件源返回 HTTP %d", res.StatusCode)
	}
	b, e := readBounded(res.Body, 2<<20)
	if e != nil {
		return e
	}
	var index PluginIndex
	if e = json.Unmarshal(b, &index); e != nil {
		return e
	}
	if e = s.ReplaceCatalog(ctx, id, index); e != nil {
		return e
	}
	_, e = s.db.ExecContext(ctx, `UPDATE plugin_sources SET etag=?,last_modified=?,last_synced_at=?,last_error='' WHERE id=?`, res.Header.Get("ETag"), res.Header.Get("Last-Modified"), s.timestamp(), id)
	return e
}

type pluginBackup struct {
	ID           string             `json:"id"`
	Installation *Installation      `json:"installation,omitempty"`
	Tables       map[string][][]any `json:"tables"`
	DataDir      string             `json:"data_dir,omitempty"`
}

var backupColumns = map[string]string{"plugin_config": "key,value_json,updated_at", "plugin_state": "key,value_json,expires_at,updated_at", "plugin_secrets": "key,ciphertext", "plugin_grants": "scope", "plugin_migrations": "migration_id,checksum,applied_at"}

func (s *Store) backup(ctx context.Context, id string) (pluginBackup, error) {
	b := pluginBackup{ID: id, Tables: map[string][][]any{}}
	i, e := s.GetInstallation(ctx, id)
	if e != nil && !errors.Is(e, ErrPluginNotInstalled) {
		return b, e
	}
	if e == nil {
		b.Installation = &i
	}
	for table, cols := range backupColumns {
		rows, e := s.db.QueryContext(ctx, `SELECT `+cols+` FROM `+table+` WHERE plugin_id=?`, id)
		if e != nil {
			return b, e
		}
		names, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(names))
			ptr := make([]any, len(names))
			for j := range ptr {
				ptr[j] = &values[j]
			}
			if e = rows.Scan(ptr...); e != nil {
				rows.Close()
				return b, e
			}
			for j, v := range values {
				if by, ok := v.([]byte); ok {
					values[j] = string(by)
				}
			}
			b.Tables[table] = append(b.Tables[table], values)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return b, e
		}
	}
	if b.Installation != nil {
		b.DataDir = filepath.Join(s.rootDir, "snapshots", id, fmt.Sprint(time.Now().UnixNano()))
		if e = copyPrivateTree(i.DataDir, b.DataDir); e != nil {
			return b, e
		}
	}
	return b, nil
}
func copyPrivateTree(from, to string) error {
	if e := os.MkdirAll(to, 0700); e != nil {
		return e
	}
	return filepath.Walk(from, func(p string, i os.FileInfo, e error) error {
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(from, p)
		if e != nil {
			return e
		}
		if i.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("plugin private data contains symlink")
		}
		dest := filepath.Join(to, rel)
		if i.IsDir() {
			return os.MkdirAll(dest, 0700)
		}
		if !i.Mode().IsRegular() {
			return fmt.Errorf("plugin private data contains special file")
		}
		src, e := os.Open(p)
		if e != nil {
			return e
		}
		defer src.Close()
		dst, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
		if e != nil {
			return e
		}
		_, e = io.Copy(dst, src)
		ce := dst.Close()
		if e != nil {
			return e
		}
		return ce
	})
}
func (s *Store) restore(ctx context.Context, b pluginBackup) error {
	if b.Installation != nil {
		i := b.Installation
		raw, _ := json.Marshal(i.Manifest)
		if _, e := s.upsertInstallation(ctx, i.SourceID, i.Manifest, string(raw), i.PackageDir, i.DataDir, i.State); e != nil {
			return e
		}
		if e := s.SetInstallationEnabled(ctx, b.ID, i.Enabled); e != nil {
			return e
		}
		if b.DataDir != "" {
			archive := i.DataDir + ".replaced-" + fmt.Sprint(time.Now().UnixNano())
			if e := os.Rename(i.DataDir, archive); e != nil && !os.IsNotExist(e) {
				return e
			}
			if e := copyPrivateTree(b.DataDir, i.DataDir); e != nil {
				return e
			}
		}
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for table, cols := range backupColumns {
		if _, e = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE plugin_id=?`, b.ID); e != nil {
			return e
		}
		for _, values := range b.Tables[table] {
			args := append([]any{b.ID}, values...)
			place := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
			if _, e = tx.ExecContext(ctx, `INSERT INTO `+table+`(plugin_id,`+cols+`) VALUES(`+place+`)`, args...); e != nil {
				return e
			}
		}
	}
	if b.Installation == nil {
		if _, e = tx.ExecContext(ctx, `DELETE FROM plugin_installs WHERE plugin_id=?`, b.ID); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Activate restores only this plugin's code/data/config on failed migration or health.
// The server holds the plugin queue pause for the entire operation.
func (s *Store) Activate(ctx context.Context, sourceID int64, id string, fetcher PackageFetcher, health func(Installation, string) error) (Installation, error) {
	b, e := s.backup(ctx, id)
	if e != nil {
		return Installation{}, e
	}
	if b.Installation != nil && b.Installation.SourceID != sourceID {
		return Installation{}, fmt.Errorf("插件更新需使用已安装来源")
	}
	if b.Installation != nil {
		candidate, _, err := s.catalogManifest(ctx, sourceID, id)
		if err != nil {
			return Installation{}, err
		}
		if candidate.Version == b.Installation.Version && candidate.Package.SHA256 != b.Installation.PackageSHA256 {
			return Installation{}, fmt.Errorf("相同版本的安装包已变更，请使用新版本号")
		}
	}
	raw, _ := json.Marshal(b)
	if _, e = s.db.ExecContext(ctx, `INSERT INTO plugin_lifecycle VALUES(?,?) ON CONFLICT(plugin_id) DO UPDATE SET snapshot=excluded.snapshot`, id, string(raw)); e != nil {
		return Installation{}, e
	}
	i, e := s.InstallRemoteCatalogPluginWithFetcher(ctx, sourceID, id, fetcher)
	if e == nil {
		old := ""
		if b.Installation != nil {
			old = b.Installation.Version
		}
		e = health(i, old)
	}
	if e != nil {
		if restoreErr := s.restore(context.WithoutCancel(ctx), b); restoreErr != nil {
			return Installation{}, fmt.Errorf("activation failed: %v; restore: %w", e, restoreErr)
		}
		_, _ = s.db.Exec(`DELETE FROM plugin_lifecycle WHERE plugin_id=?`, id)
		return Installation{}, e
	}
	enabled := false
	if b.Installation != nil {
		enabled = b.Installation.Enabled
	}
	if e = s.SetInstallationEnabled(ctx, id, enabled); e != nil {
		return Installation{}, e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return Installation{}, e
	}
	defer tx.Rollback()
	if b.Installation != nil {
		if _, e = tx.ExecContext(ctx, `INSERT INTO plugin_revisions VALUES(?,?) ON CONFLICT(plugin_id) DO UPDATE SET snapshot=excluded.snapshot`, id, string(raw)); e != nil {
			return Installation{}, e
		}
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM plugin_lifecycle WHERE plugin_id=?`, id); e != nil {
		return Installation{}, e
	}
	if e = tx.Commit(); e != nil {
		return Installation{}, e
	}
	return s.GetInstallation(ctx, id)
}
func (s *Store) Rollback(ctx context.Context, id string, health func(Installation, string) error) error {
	var raw string
	if e := s.db.QueryRowContext(ctx, `SELECT snapshot FROM plugin_revisions WHERE plugin_id=?`, id).Scan(&raw); e != nil {
		return fmt.Errorf("没有可回退版本")
	}
	var previous pluginBackup
	if e := json.Unmarshal([]byte(raw), &previous); e != nil {
		return e
	}
	current, e := s.backup(ctx, id)
	if e != nil {
		return e
	}
	journal, _ := json.Marshal(current)
	if _, e = s.db.ExecContext(ctx, `INSERT INTO plugin_lifecycle VALUES(?,?)`, id, string(journal)); e != nil {
		return e
	}
	e = s.restore(ctx, previous)
	if e == nil {
		e = health(*previous.Installation, previous.Installation.Version)
	}
	if e != nil {
		if r := s.restore(context.WithoutCancel(ctx), current); r != nil {
			return r
		}
		_, _ = s.db.Exec(`DELETE FROM plugin_lifecycle WHERE plugin_id=?`, id)
		return e
	}
	_, e = s.db.ExecContext(ctx, `DELETE FROM plugin_revisions WHERE plugin_id=?;DELETE FROM plugin_lifecycle WHERE plugin_id=?`, id, id)
	return e
}
func (s *Store) Uninstall(ctx context.Context, id string, erase bool) error {
	i, e := s.GetInstallation(ctx, id)
	if e != nil {
		return e
	}
	if i.Manifest.Runtime.Kind != RuntimeKindWASM {
		return fmt.Errorf("内置插件请停用")
	}
	// Keep the inactive installation and private data for reinstall by default.
	if !erase {
		_, e = s.db.ExecContext(ctx, `UPDATE plugin_installs SET enabled=0,state='registered' WHERE plugin_id=?`, id)
		return e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for table := range backupColumns {
		if _, e = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE plugin_id=?`, id); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM plugin_installs WHERE plugin_id=?`, id); e != nil {
		return e
	}
	return tx.Commit()
}
