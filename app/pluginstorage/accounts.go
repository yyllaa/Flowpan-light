package pluginstorage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
)

type account struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Enabled     bool              `json:"enabled"`
	Identity    string            `json:"identity"`
	RootID      string            `json:"root_id"`
	Revision    string            `json:"revision"`
	Settings    map[string]any    `json:"settings"`
	Credentials json.RawMessage   `json:"credentials,omitempty"`
	ExpiresAt   time.Time         `json:"expires_at,omitempty"`
	ExternalAPI *ExternalSettings `json:"external_api,omitempty"`
}

func (d *driver) records(ctx context.Context) (map[string]account, error) {
	data := map[string]account{}
	err := d.host.Store.StorageAccounts(ctx, d.fullDefinition().ID, &data)
	if data == nil {
		data = map[string]account{}
	}
	return data, err
}

func (d *driver) saveRecords(ctx context.Context, data map[string]account) error {
	if d.builtin != nil {
		return d.host.Store.SaveBuiltinStorageAccounts(ctx, d.builtin.ID, data)
	}
	return d.host.Store.SaveStorageAccounts(ctx, d.installation.PluginID, data, d.installation)
}
func (d *driver) load(ctx context.Context, id string) (account, error) {
	d.host.dataMu.Lock()
	defer d.host.dataMu.Unlock()
	data, err := d.records(ctx)
	if err != nil {
		return account{}, err
	}
	a, ok := data[id]
	if !ok {
		return a, accounts.ErrNotFound
	}
	return a, nil
}
func (d *driver) view(a account) accounts.Account {
	configured := a.Identity != "" && a.RootID != ""
	v := accounts.Account{Ref: accounts.Ref{Provider: d.definition.ID, ID: a.ID}, Name: a.Name, Group: d.definition.Name, Enabled: a.Enabled, Configured: configured, Mutable: true, Deletable: true}
	if configured {
		v.SourceID = d.source(a).ID
		v.RootID = a.RootID
	}
	return v
}
func (d *driver) List(ctx context.Context) ([]accounts.Account, error) {
	if err := d.active(ctx); err != nil {
		return nil, err
	}
	d.host.dataMu.Lock()
	defer d.host.dataMu.Unlock()
	data, err := d.records(ctx)
	if err != nil {
		return nil, err
	}
	out := []accounts.Account{}
	for _, a := range data {
		out = append(out, d.view(a))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func (d *driver) Create(ctx context.Context, o accounts.CreateOptions) (accounts.Account, error) {
	if err := d.active(ctx); err != nil {
		return accounts.Account{}, err
	}
	d.host.dataMu.Lock()
	defer d.host.dataMu.Unlock()
	data, err := d.records(ctx)
	if err != nil {
		return accounts.Account{}, err
	}
	name := strings.TrimSpace(o.Name)
	if name == "" {
		name = d.definition.Name
	}
	if len(name) > 256 {
		return accounts.Account{}, fmt.Errorf("账号名称过长")
	}
	a := account{ID: randomID(), Name: name, Enabled: true, Revision: randomID(), Settings: pluginapi.StorageDefaults(d.definition.Fields, nil)}
	data[a.ID] = a
	err = d.saveRecords(ctx, data)
	return d.view(a), err
}
func (d *driver) Update(ctx context.Context, ref accounts.Ref, p accounts.Patch) (accounts.Account, error) {
	d.host.dataMu.Lock()
	defer d.host.dataMu.Unlock()
	if err := d.active(ctx); err != nil {
		return accounts.Account{}, err
	}
	data, err := d.records(ctx)
	if err != nil {
		return accounts.Account{}, err
	}
	a, ok := data[ref.ID]
	if !ok {
		return accounts.Account{}, accounts.ErrNotFound
	}
	if p.Name != nil {
		a.Name = strings.TrimSpace(*p.Name)
		if a.Name == "" || len(a.Name) > 256 {
			return accounts.Account{}, fmt.Errorf("请填写账号名称")
		}
	}
	if p.Enabled != nil {
		a.Enabled = *p.Enabled
	}
	a.Revision = randomID()
	data[a.ID] = a
	err = d.saveRecords(ctx, data)
	return d.view(a), err
}
func (d *driver) Delete(ctx context.Context, ref accounts.Ref) error {
	d.host.dataMu.Lock()
	defer d.host.dataMu.Unlock()
	if err := d.active(ctx); err != nil {
		return err
	}
	data, err := d.records(ctx)
	if err != nil {
		return err
	}
	if _, ok := data[ref.ID]; !ok {
		return accounts.ErrNotFound
	}
	delete(data, ref.ID)
	return d.saveRecords(ctx, data)
}

// Settings returns a redacted per-account form. Blank secrets retain their
// value on save; an explicit null clears them.
func (d *driver) Settings(ctx context.Context, ref accounts.Ref) (accounts.Settings, error) {
	if err := d.active(ctx); err != nil {
		return accounts.Settings{}, err
	}
	a, err := d.load(ctx, ref.ID)
	if err != nil {
		return accounts.Settings{}, err
	}
	out := accounts.Settings{Values: map[string]any{}, Secrets: map[string]bool{}}
	for _, f := range d.definition.Fields {
		v := pluginapi.StorageDefaults(d.definition.Fields, a.Settings)[f.Key]
		if f.Type == "secret" {
			out.Secrets[f.Key] = v != nil && v != ""
		} else {
			out.Values[f.Key] = v
		}
	}
	return out, nil
}
func (d *driver) mergeSettings(a account, raw json.RawMessage) (account, error) {
	return d.decodeSettings(a, raw, true)
}

func (d *driver) decodeSettings(a account, raw json.RawMessage, required bool) (account, error) {
	values := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &values); err != nil {
			return a, err
		}
	}
	next, err := normalizeFields(d.definition.Fields, a.Settings, values, required)
	if err != nil {
		return a, err
	}
	a.Settings = next
	return a, nil
}
func (d *driver) commit(ctx context.Context, old, next account, auth pluginapi.StorageAuth) error {
	if auth.State != accounts.Confirmed || auth.Identity == "" || auth.RootID == "" {
		return fmt.Errorf("网盘授权尚未完成")
	}
	d.host.dataMu.Lock()
	defer d.host.dataMu.Unlock()
	if err := d.active(ctx); err != nil {
		return err
	}
	data, err := d.records(ctx)
	if err != nil {
		return err
	}
	now, ok := data[old.ID]
	if !ok || now.Revision != old.Revision {
		return accounts.ErrChanged
	}

	next.Settings, err = applyAuthValues(d.definition.Fields, next.Settings, auth.Values)
	if err != nil {
		return err
	}

	next.ExternalAPI = now.ExternalAPI
	next.Identity = auth.Identity
	next.RootID = auth.RootID
	if !auth.ExpiresAt.IsZero() || auth.Identity != old.Identity {
		next.ExpiresAt = auth.ExpiresAt
	}
	if auth.Credentials != nil {
		next.Credentials = auth.Credentials
	}
	next.Revision = randomID()
	data[next.ID] = next
	return d.saveRecords(ctx, data)
}
func (d *driver) Configure(ctx context.Context, ref accounts.Ref, raw json.RawMessage) error {
	old, err := d.load(ctx, ref.ID)
	if err != nil {
		return err
	}
	next, err := d.mergeSettings(old, raw)
	if err != nil {
		return err
	}
	if err = d.validateChoices(ctx, next, "account", d.definition.Fields, next.Settings); err != nil {
		return err
	}
	var auth pluginapi.StorageAuth
	if err = d.invoke(ctx, next, "configure", pluginapi.StorageParams{}, nil, &auth); err != nil {
		return err
	}
	return d.commit(ctx, old, next, auth)
}
func (d *driver) Verify(ctx context.Context, ref accounts.Ref, refresh bool) (accounts.Info, error) {
	a, err := d.load(ctx, ref.ID)
	if err != nil {
		return accounts.Info{}, err
	}
	var auth pluginapi.StorageAuth
	op := "verify"
	if refresh && d.definition.Has("refresh") {
		op = "refresh"
	}
	if err = d.invoke(ctx, a, op, pluginapi.StorageParams{Refresh: refresh}, nil, &auth); err != nil {
		return accounts.Info{}, err
	}
	if auth.State != accounts.Confirmed || auth.Identity != a.Identity || auth.RootID != a.RootID {
		return accounts.Info{}, accounts.ErrChanged
	}
	merged, err := applyAuthValues(d.definition.Fields, a.Settings, auth.Values)
	if err != nil {
		return accounts.Info{}, err
	}
	valuesChanged := !pluginapi.StorageEqual(merged, pluginapi.StorageDefaults(d.definition.Fields, a.Settings))
	if (auth.Credentials != nil && !bytes.Equal(auth.Credentials, a.Credentials)) || (!auth.ExpiresAt.IsZero() && !auth.ExpiresAt.Equal(a.ExpiresAt)) || valuesChanged {
		if err = d.commit(ctx, a, a, auth); err != nil {
			return accounts.Info{}, err
		}
	}
	return accounts.Info{Configured: true, Verified: true, UserID: auth.Identity, UserName: auth.Name, SizeUsed: auth.SizeUsed, SizeTotal: auth.SizeTotal}, nil
}

type attempt struct {
	mu        sync.Mutex
	driver    *driver
	old, next account
	auth      pluginapi.StorageAuth
}

func (d *driver) Begin(ctx context.Context, ref accounts.Ref, o accounts.LoginOptions) (accounts.Attempt, string, error) {
	allowed := false
	for _, v := range d.definition.LoginMethods {
		if v == o.Method {
			allowed = true
		}
	}
	if !allowed {
		return nil, "", accounts.ErrUnsupported
	}
	a, err := d.load(ctx, ref.ID)
	if err != nil {
		return nil, "", err
	}
	next := a
	if len(o.Settings) > 0 {
		// Login methods validate their own required inputs. A QR flow obtains
		// its token later, so account-form requirements cannot block it here.
		next, err = d.decodeSettings(a, o.Settings, false)
		if err != nil {
			return nil, "", err
		}
	}
	var auth pluginapi.StorageAuth
	if err = d.invoke(ctx, next, "login.begin", pluginapi.StorageParams{Method: o.Method}, nil, &auth); err != nil {
		return nil, "", err
	}
	return &attempt{driver: d, old: a, next: next, auth: auth}, auth.QRCode, nil
}
func (a *attempt) Poll(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.auth.State != accounts.Confirmed {
		var next pluginapi.StorageAuth
		if err := a.driver.invoke(ctx, a.next, "login.poll", pluginapi.StorageParams{}, a.auth.Session, &next); err != nil {
			return "", err
		}
		a.auth = next
	}
	switch a.auth.State {
	case accounts.Waiting, accounts.Scanned, accounts.Confirmed, accounts.Expired, accounts.Canceled:
		return a.auth.State, nil
	}
	return "", fmt.Errorf("网盘登录状态无效")
}
func (a *attempt) Commit(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.driver.commit(ctx, a.old, a.next, a.auth)
}
func (a *attempt) Progress() accounts.LoginProgress {
	a.mu.Lock()
	defer a.mu.Unlock()
	return accounts.LoginProgress{QRCode: a.auth.QRCode, Stage: a.auth.Stage, Message: a.auth.Message}
}

var _ accounts.Driver = (*driver)(nil)
var _ accounts.Authenticator = (*driver)(nil)

func applyAuthValues(fields []pluginapi.Field, settings, returned map[string]any) (map[string]any, error) {
	values := pluginapi.StorageDefaults(fields, settings)
	for key, value := range returned {
		found := false
		for _, field := range fields {
			if field.Key == key && field.ReadOnly {
				found = true
				if err := pluginapi.ValidateStorageValue(field, value); err != nil {
					return nil, err
				}
				values[key] = value
			}
		}
		if !found {
			return nil, fmt.Errorf("网盘只读返回字段无效：%s", key)
		}
	}
	return values, nil
}
