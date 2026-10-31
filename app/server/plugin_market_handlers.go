package server

import (
	"context"
	"net/http"

	"flowpan/app/plugins"
)

type pluginMarketInstallRequest struct {
	SourceID int64  `json:"source_id"`
	PluginID string `json:"plugin_id"`
}

type pluginMarketInstallationEnabledRequest struct {
	PluginID string `json:"plugin_id"`
	Enabled  bool   `json:"enabled"`
}

func (s *server) pluginMarketStore() (*plugins.Store, error) {
	s.pluginStoreMu.Lock()
	defer s.pluginStoreMu.Unlock()
	if s.pluginStore != nil {
		return s.pluginStore, nil
	}
	store, err := plugins.Open(s.paths.ConfigDir)
	if err != nil {
		return nil, err
	}
	if _, err := store.EnsureBuiltinSource(context.Background()); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err := store.InitExtensions(context.Background()); err != nil {
		store.Close()
		return nil, err
	}
	s.pluginStore = store
	return store, nil
}

func (s *server) handlePluginMarket(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	store, err := s.pluginMarketStore()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	builtin, err := store.EnsureBuiltinSource(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	payload, err := pluginMarketSnapshot(r.Context(), store, builtin)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeAPIOK(w, payload)
}

func (s *server) handlePluginMarketInstall(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload pluginMarketInstallRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	store, err := s.pluginMarketStore()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	builtin, err := store.EnsureBuiltinSource(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if payload.SourceID > 0 && payload.SourceID != builtin.ID {
		writeAPIBadRequest(w, "仅支持内置插件源")
		return
	}
	installation, err := store.InstallCatalogPlugin(r.Context(), builtin.ID, payload.PluginID)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, installation, "插件已安装")
}

func (s *server) handlePluginMarketInstallationEnabled(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload pluginMarketInstallationEnabledRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	store, err := s.pluginMarketStore()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := store.SetInstallationEnabled(r.Context(), payload.PluginID, payload.Enabled); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	installation, err := store.GetInstallation(r.Context(), payload.PluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeAPIOK(w, installation, "插件状态已更新")
}

func pluginMarketSnapshot(ctx context.Context, store *plugins.Store, builtin plugins.Source) (map[string]any, error) {
	catalog, err := store.ListCatalog(ctx, 0)
	if err != nil {
		return nil, err
	}
	installations, err := store.ListInstallations(ctx)
	if err != nil {
		return nil, err
	}
	sources, err := store.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"sources":       sources,
		"catalog":       catalog,
		"installations": installations,
	}, nil
}
