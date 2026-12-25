package pluginstorage

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"strings"
	"unicode"

	"flowpan/app/accounts"
	"flowpan/app/core"
	"flowpan/app/plugins"
	"flowpan/app/service"
	"flowpan/app/storage"
)

// External API credentials belong to the host's encrypted account record, not
// the plugin's settings, credentials, public catalogue or key/value namespace.
type ExternalSettings = service.External139Settings

var (
	ErrExternalToken = errors.New("外部 API Token 无效或该账号未启用")
	ErrExternalScope = errors.New("外部 API Token 缺少此操作权限")
)

func (h *Host) externalDriver(provider string) (*driver, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range h.bound {
		if d.definition.ID == provider {
			return d, nil
		}
	}
	return nil, accounts.ErrUnsupported
}

func externalSettings(a account) ExternalSettings {
	if a.ExternalAPI == nil {
		return ExternalSettings{Scopes: core.DefaultExternalAPIScopes}
	}
	return *a.ExternalAPI
}

func (h *Host) ExternalSettings(ctx context.Context, provider, id string) (ExternalSettings, error) {
	d, err := h.externalDriver(provider)
	if err != nil {
		return ExternalSettings{}, err
	}
	if err = d.active(ctx); err != nil {
		return ExternalSettings{}, err
	}
	a, err := d.load(ctx, id)
	return externalSettings(a), err
}

func sameExternalToken(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return a != "" && b != "" && subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func (h *Host) SaveExternalSettings(ctx context.Context, provider, id string, in ExternalSettings, reserved ...string) (ExternalSettings, error) {
	in.Token = strings.TrimSpace(in.Token)
	in.Scopes = core.NormalizeExternalAPIScopes(in.Scopes)
	if (in.Token != "" && (len(in.Token) < 24 || len(in.Token) > 512 || strings.IndexFunc(in.Token, unicode.IsSpace) >= 0 || strings.IndexFunc(in.Token, unicode.IsControl) >= 0)) || (in.Enabled && (in.Token == "" || in.Scopes == "")) {
		return ExternalSettings{}, errors.New("请设置至少24位 Token 并选择操作权限")
	}
	d, err := h.externalDriver(provider)
	if err != nil {
		return ExternalSettings{}, err
	}
	h.dataMu.Lock()
	defer h.dataMu.Unlock()
	if err = d.active(ctx); err != nil {
		return ExternalSettings{}, err
	}
	data, err := d.records(ctx)
	if err != nil {
		return ExternalSettings{}, err
	}
	a, ok := data[id]
	if !ok {
		return ExternalSettings{}, accounts.ErrNotFound
	}
	for _, token := range reserved {
		if sameExternalToken(in.Token, token) {
			return ExternalSettings{}, errors.New("每个网盘账号必须使用独立 Token")
		}
	}
	items, err := h.Store.ListInstallations(ctx)
	if err != nil {
		return ExternalSettings{}, err
	}
	owners := []string{plugins.BuiltinStoragePluginID}
	for _, item := range items {
		if item.Manifest.Definition != nil && item.Manifest.Definition.Storage != nil {
			owners = append(owners, item.PluginID)
		}
	}
	for _, owner := range owners {
		other := map[string]account{}
		if err = h.Store.StorageAccounts(ctx, owner, &other); err != nil {
			return ExternalSettings{}, err
		}
		for key, record := range other {
			if owner == d.fullDefinition().ID && key == id {
				continue
			}
			if sameExternalToken(in.Token, externalSettings(record).Token) {
				return ExternalSettings{}, errors.New("每个网盘账号必须使用独立 Token")
			}
		}
	}
	// Changing an external key must not invalidate native indexing or transfer work.
	// External handles separately check the latest settings on every operation.
	a.ExternalAPI = &in
	data[id] = a
	if err = d.saveRecords(ctx, data); err != nil {
		return ExternalSettings{}, err
	}
	return in, nil
}

func (h *Host) AuthorizeExternal(ctx context.Context, provider, id, token, scope string) (*storage.Files, error) {
	d, err := h.externalDriver(provider)
	if err != nil {
		return nil, ErrExternalToken
	}
	a, err := d.load(ctx, id)
	settings := externalSettings(a)
	if err != nil || !a.Enabled || a.Identity == "" || a.RootID == "" || !settings.Enabled || !sameExternalToken(settings.Token, token) {
		return nil, ErrExternalToken
	}
	allowed := false
	for _, value := range strings.Split(core.NormalizeExternalAPIScopes(settings.Scopes), ",") {
		allowed = allowed || value == scope || value == "admin"
	}
	if !allowed {
		return nil, ErrExternalScope
	}
	check := func(ctx context.Context) error {
		if err := d.current(ctx, a); err != nil {
			return err
		}
		now, err := d.load(ctx, id)
		if err != nil || externalSettings(now) != settings {
			return ErrExternalToken
		}
		return nil
	}
	if err = check(ctx); err != nil {
		return nil, err
	}
	source := d.source(a)
	ops := &files{driver: d, account: a, source: source, authorize: check}
	return storage.NewFiles(source, ops, func() bool { return check(context.Background()) == nil }).WithCapabilities(d.capabilities()), nil
}
