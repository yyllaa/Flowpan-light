// Package pluginstorage binds declared drive providers to native account and
// storage contracts.
package pluginstorage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"flowpan/app/accounts"
	"flowpan/app/core"
	"flowpan/app/guangyaprovider"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/service"
	"flowpan/app/storage"
)

type Execute func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error)
type Host struct {
	Store            *plugins.Store
	Execute          Execute
	Client           *http.Client
	ClientFor        func(pluginapi.Definition) (*http.Client, error)
	Notify           func(context.Context, storage.Source, []string, []string) error
	NotifyIndexWrite func(storage.Source, []string)
	mu               sync.Mutex
	dataMu           sync.Mutex
	refreshMu        sync.Mutex
	refreshAfter     map[string]time.Time
	refreshIssues    map[string]refreshAuthIssue
	calls            [64]sync.Mutex
	app              *service.Flowpan
	bound            map[string]*driver
	issues           []Issue
}
type Issue struct {
	PluginID string `json:"plugin_id"`
	Error    string `json:"error"`
}
type ProviderView struct {
	pluginapi.StorageDefinition
	PluginID string `json:"plugin_id"`
	Version  string `json:"version"`
	Enabled  bool   `json:"enabled"`
}
type Catalogue struct {
	Providers []ProviderView `json:"providers"`
	Errors    []Issue        `json:"errors"`
}
type driver struct {
	host            *Host
	installation    plugins.Installation
	builtin         *pluginapi.Definition
	legacyRevisions map[string]string
	definition      pluginapi.StorageDefinition
	revision        string
}

func (d *driver) fullDefinition() *pluginapi.Definition {
	if d.builtin != nil {
		return d.builtin
	}
	return d.installation.Manifest.Definition
}

func (d *driver) register(f *service.Flowpan) error {
	return f.RegisterStorageProvider(service.StorageProvider{
		ID: d.definition.ID, Name: d.definition.Name, Capabilities: append([]string(nil), d.definition.Capabilities...), Accounts: d, Sources: d.sources, Open: d.open, ShareLinks: d.definition.ShareLinks,
	})
}

func fingerprint(i plugins.Installation) string {
	b, _ := json.Marshal(struct {
		Version, Package, Updated, State string
		Definition                       *pluginapi.Definition
	}{i.Version, i.PackageSHA256, i.UpdatedAt, i.State, i.Manifest.Definition})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func randomID() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// Sync binds the compiled-in drive and reconciles the local plugin catalogue.
// Active handles for external providers recheck the installation revision.
func (h *Host) Sync(ctx context.Context, f *service.Flowpan) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	items, err := h.Store.ListInstallations(ctx)
	if err != nil {
		return err
	}
	if h.app != f {
		h.app = f
		h.bound = map[string]*driver{}
	}
	if h.bound[plugins.BuiltinStoragePluginID] == nil {
		def := guangyaprovider.Definition()
		d := &driver{host: h, builtin: &def, definition: *def.Storage, revision: "builtin"}
		if err := d.restoreSourceRevisions(ctx, f.Paths()); err != nil {
			return err
		}
		if err := d.register(f); err != nil {
			return err
		}
		h.bound[def.ID] = d
	}
	native := h.bound[plugins.BuiltinStoragePluginID].definition
	claims := []service.StorageShareClaim{{Provider: native.ID, Name: native.Name, Rules: native.ShareLinks}}
	for _, i := range items {
		if i.Manifest.Definition != nil && i.Manifest.Definition.Storage != nil {
			d := i.Manifest.Definition.Storage
			claims = append(claims, service.StorageShareClaim{Provider: d.ID, Name: d.Name, Rules: d.ShareLinks})
		}
	}
	f.SetStorageShareClaims(claims)
	wanted := map[string]plugins.Installation{}
	for _, i := range items {
		if i.Enabled && i.State == "installed" && i.Manifest.Definition != nil && i.Manifest.Definition.Storage != nil {
			wanted[i.PluginID] = i
		}
	}
	for id, d := range h.bound {
		if d.builtin != nil {
			continue
		}
		i, ok := wanted[id]
		if !ok || fingerprint(i) != d.revision {
			_ = f.UnregisterStorageProvider(d.definition.ID)
			delete(h.bound, id)
		}
	}
	h.issues = nil
	for _, i := range items {
		if _, ok := wanted[i.PluginID]; !ok {
			continue
		}
		if h.bound[i.PluginID] != nil {
			continue
		}
		d := &driver{host: h, installation: i, definition: *i.Manifest.Definition.Storage, revision: fingerprint(i)}
		if err := i.Manifest.Definition.Validate(); err != nil {
			h.issues = append(h.issues, Issue{i.PluginID, err.Error()})
			continue
		}
		if err := d.register(f); err != nil {
			h.issues = append(h.issues, Issue{i.PluginID, err.Error()})
			continue
		}
		h.bound[i.PluginID] = d
	}
	return nil
}
func (h *Host) Catalogue(ctx context.Context) (Catalogue, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	items, err := h.Store.ListInstallations(ctx)
	if err != nil {
		return Catalogue{}, err
	}
	out := Catalogue{Providers: []ProviderView{}, Errors: append([]Issue{}, h.issues...)}
	if d := h.bound[plugins.BuiltinStoragePluginID]; d != nil {
		out.Providers = append(out.Providers, ProviderView{d.definition, "", d.builtin.Version, true})
	}
	for _, i := range items {
		if i.Manifest.Definition != nil && i.Manifest.Definition.Storage != nil && i.State != "registered" {
			out.Providers = append(out.Providers, ProviderView{*i.Manifest.Definition.Storage, i.PluginID, i.Version, i.Enabled})
		}
	}
	return out, nil
}
func (d *driver) active(ctx context.Context) error {
	if d.builtin != nil {
		return ctx.Err()
	}
	i, err := d.host.Store.GetInstallation(ctx, d.installation.PluginID)
	if err != nil || !i.Enabled || i.State != "installed" || fingerprint(i) != d.revision {
		return storage.ErrSourceChanged
	}
	return ctx.Err()
}
func (d *driver) Provider() accounts.Provider {
	fields, _ := json.Marshal(d.definition.Fields)
	return accounts.Provider{ID: d.definition.ID, Name: d.definition.Name, LoginMethods: d.definition.LoginMethods, PluginID: d.installation.PluginID, ManagedStorage: d.builtin != nil, Icon: d.definition.Icon, Fields: fields}
}

func (d *driver) execute(ctx context.Context, call *pluginapi.StorageCall) (pluginapi.Result, error) {
	if d.builtin != nil {
		return d.executeBuiltin(ctx, call)
	}
	if d.host.Execute == nil {
		return pluginapi.Result{}, fmt.Errorf("网盘插件运行器未就绪")
	}
	req := pluginapi.Request{PluginID: d.installation.PluginID, Version: d.installation.Version, TaskID: "storage-" + randomID(), Confirmed: true, Storage: call}
	return d.host.Execute(ctx, d.installation, req)
}
func (d *driver) invoke(ctx context.Context, a account, operation string, params pluginapi.StorageParams, session json.RawMessage, out any) error {
	// Serialize bounded metadata calls, not file streams. A second caller must
	// receive a just-rotated refresh token rather than its captured old value.
	if params.IndexListReadOnly && (operation != "list" || d.definition.IndexListConcurrency <= 1) {
		return storage.ErrUnsupported
	}
	key := sha256.Sum256([]byte(d.fullDefinition().ID + ":" + a.ID))
	lock := &d.host.calls[int(key[0])%len(d.host.calls)]
	started := time.Now()
	lock.Lock()
	core.AddStorageLinkTiming(ctx, "plugin_lock", time.Since(started))
	started = time.Now()
	latest, err := d.loadUnchanged(ctx, a)
	core.AddStorageLinkTiming(ctx, "plugin_load", time.Since(started))
	if params.IndexListReadOnly {
		// This invocation cannot refresh credentials. Only reading the current
		// snapshot participates in the account's credential lock.
		lock.Unlock()
	} else {
		defer lock.Unlock()
	}
	if err != nil {
		return err
	}
	if operation != "configure" && operation != "login.begin" && operation != "login.poll" {
		a.Credentials, a.ExpiresAt = latest.Credentials, latest.ExpiresAt
	}

	settings := pluginapi.ActiveStorageValues(d.definition.Fields, pluginapi.StorageDefaults(d.definition.Fields, a.Settings))
	task := storage.TaskOptionsFrom(ctx, d.source(a).ID)
	var taskValues map[string]any
	if task.Scope != "" {
		fields, e := d.formFields(task.Scope)
		if e != nil {
			return e
		}
		taskValues, e = normalizeFields(fields, nil, task.Values, true)
		if e != nil {
			return e
		}
		taskValues = pluginapi.ActiveStorageValues(fields, taskValues)
	}
	if draft, ok := ctx.Value(formDraftKey{}).(formDraft); ok {
		task.Scope = draft.scope
		if draft.scope != "account" {
			taskValues = draft.values
		}
	}
	call := &pluginapi.StorageCall{Operation: operation, Account: a.ID, SourceID: d.source(a).ID, Settings: settings, Credentials: a.Credentials, Session: session, Params: params, Context: task.Scope, TaskSettings: taskValues}
	started = time.Now()
	result, err := d.execute(ctx, call)
	core.AddStorageLinkTiming(ctx, "plugin_execute", time.Since(started))
	if err != nil {
		return err
	}
	// Preserve a submitted cloud task even when a later authorization or
	// credential update fails. The caller still receives the error.
	if operation == "offline.save" || operation == "offline.status" {
		if receipt, ok := out.(*pluginapi.StorageOfflineReceipt); ok {
			if value, exists := result.Data["storage"]; exists {
				raw, marshalErr := json.Marshal(value)
				var submitted pluginapi.StorageOfflineReceipt
				if marshalErr == nil && json.Unmarshal(raw, &submitted) == nil {
					*receipt = submitted
				}
			}
		}
	}
	started = time.Now()
	err = d.unchanged(ctx, a)
	core.AddStorageLinkTiming(ctx, "plugin_final_auth", time.Since(started))
	if err != nil {
		return err
	}
	if v, ok := result.Data["storage_credentials"]; ok {
		if params.IndexListReadOnly {
			return fmt.Errorf("索引只读请求返回了网盘续期凭据")
		}
		if (d.definition.Has(operation) || strings.HasPrefix(operation, "share.") && d.definition.Has("share") || strings.HasPrefix(operation, "offline.") && d.definition.Has("offline")) && a.Identity != "" {
			started = time.Now()
			err = d.rotate(ctx, a, v)
			core.AddStorageLinkTiming(ctx, "plugin_auth_update", time.Since(started))
			if err != nil {
				return err
			}
		}
	}
	if result.Failed {
		if value, ok := result.Data["storage_error"]; ok {
			raw, e := json.Marshal(value)
			var failure pluginapi.StorageError
			if e == nil && json.Unmarshal(raw, &failure) == nil && failure.Validate() == nil {
				return &failure
			}
		}
		return fmt.Errorf("%s", result.Message)
	}
	value, ok := result.Data["storage"]
	if !ok {
		return fmt.Errorf("网盘插件返回格式无效")
	}
	if out == nil {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Authentication may start on an unconfigured or disabled account, but never
// on a deleted/replaced snapshot. Check on both sides of every provider call.
func (d *driver) unchanged(ctx context.Context, a account) error {
	_, err := d.loadUnchanged(ctx, a)
	return err
}

func (d *driver) loadUnchanged(ctx context.Context, a account) (account, error) {
	if err := d.active(ctx); err != nil {
		return account{}, err
	}
	now, err := d.load(ctx, a.ID)
	if err != nil || now.Revision != a.Revision || now.Identity != a.Identity || now.RootID != a.RootID {
		return account{}, storage.ErrSourceChanged
	}
	return now, nil
}
func (d *driver) source(a account) storage.Source {
	id := core.StorageSourceID(d.definition.ID, a.ID, a.Identity)
	revision := d.revision
	if legacy := d.legacyRevisions[id]; legacy != "" {
		revision = legacy
	}
	return storage.Source{ID: id, Provider: d.definition.ID, Account: a.ID, Name: a.Name, RootID: a.RootID, Revision: a.Revision + ":" + revision}
}
func (d *driver) sources(ctx context.Context) ([]storage.Source, error) {
	items, err := d.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []storage.Source{}
	for _, a := range items {
		if a.Enabled && a.Configured {
			record, err := d.load(ctx, a.ID)
			if err != nil {
				return nil, err
			}
			out = append(out, d.source(record))
		}
	}
	return out, nil
}
func (d *driver) current(ctx context.Context, a account) error {
	if err := d.active(ctx); err != nil {
		return err
	}
	now, err := d.load(ctx, a.ID)
	if err != nil || !now.Enabled || now.Revision != a.Revision || now.Identity != a.Identity || now.RootID != a.RootID {
		return storage.ErrSourceChanged
	}
	return nil
}
func (d *driver) capabilities() storage.Capabilities {
	has := d.definition.Has
	return storage.Capabilities{List: has("list"), Stat: has("stat"), Read: has("read"), Link: has("link"), Upload: has("upload"), Mkdir: has("mkdir"), Rename: has("rename"), Delete: has("delete"), Copy: has("copy"), Move: has("move"), Changes: has("changes")}
}
func (d *driver) open(ctx context.Context, source storage.Source) (*storage.Files, error) {
	a, err := d.load(ctx, source.Account)
	if err != nil {
		return nil, err
	}
	if err = d.current(ctx, a); err != nil {
		return nil, err
	}
	if d.source(a) != source {
		return nil, storage.ErrSourceChanged
	}
	task := storage.TaskOptionsFrom(ctx, source.ID)
	if task.Scope != "" {
		fields, e := d.formFields(task.Scope)
		if e != nil {
			return nil, e
		}
		values, e := normalizeFields(fields, nil, task.Values, true)
		if e != nil {
			return nil, e
		}
		task.Values = pluginapi.ActiveStorageValues(fields, values)
	}
	f := &files{driver: d, account: a, source: source, task: task}
	// Keep the caller's deadline through the final account check after a
	// provider call. The old bool callback used context.Background, so a slow
	// credential read could outlive the playback request and look like a stuck
	// link resolution.
	return storage.NewFilesWithCurrentCheck(source, f, func(checkCtx context.Context) error {
		return d.current(checkCtx, a)
	}).WithCapabilities(d.capabilities()), nil
}
