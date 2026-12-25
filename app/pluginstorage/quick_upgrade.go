package pluginstorage

import (
	"context"
	"strings"

	"flowpan/app/plugins"
)

const quickPluginV1 = "storage-wopan"

func quickInstallation(i plugins.Installation, version string) bool {
	m, def := i.Manifest, i.Manifest.Definition
	return i.PluginID == quickPluginV1 && i.Enabled && i.State == plugins.InstallStateInstalled &&
		i.SourceID > 0 && i.Version == version && i.UpdatedAt != "" &&
		len(i.PackageSHA256) == 64 && i.PackageSHA256 == m.Package.SHA256 &&
		i.ConfigSchemaVersion == 1 && i.DataSchemaVersion == 1 &&
		m.ID == i.PluginID && m.Version == version && m.Runtime.Kind == plugins.RuntimeKindWASM &&
		m.SchemaVersion == 1 && m.ConfigSchemaVersion == 1 && m.DataSchemaVersion == 1 &&
		def != nil && def.ID == i.PluginID && def.Version == version && def.Runtime == m.Runtime.Kind &&
		def.SchemaVersion == 2 && def.APIVersion == "1" && def.ConfigVersion == 1 &&
		def.Storage != nil && def.Storage.ID+":root" == quickRootV1 &&
		def.Storage.Has("list") && def.Storage.Has("stat") && def.Storage.Has("upload")
}

// CanRecheckQuickUpgrade recognizes only the quick-v1 recovery transition.
// This never changes a source revision or authorizes ordinary reads or writes.
// The caller must separately validate the checkpoint and recheck the destination.
func (h *Host) CanRecheckQuickUpgrade(ctx context.Context, sourceID, previousScope, currentScope string) bool {
	if h == nil || h.Store == nil || ctx.Err() != nil || sourceID == "" || previousScope == currentScope {
		return false
	}
	prefix, oldRevision, ok := strings.Cut(previousScope, ":")
	if !ok || prefix == "" || len(oldRevision) != 64 {
		return false
	}
	h.mu.Lock()
	d := h.bound[quickPluginV1]
	h.mu.Unlock()
	if d == nil || d.host != h || d.builtin != nil || d.definition.ID+":root" != quickRootV1 ||
		currentScope != prefix+":"+d.revision || !quickInstallation(d.installation, "0.2.11") {
		return false
	}
	old, err := h.Store.PreviousInstallation(ctx, quickPluginV1)
	if err != nil || old.SourceID != d.installation.SourceID ||
		!quickInstallation(old, "0.2.10") || oldRevision != fingerprint(old) {
		return false
	}

	h.dataMu.Lock()
	defer h.dataMu.Unlock()
	records, err := d.records(ctx)
	if err != nil {
		return false
	}
	for key, a := range records {
		if a.ID == "" || key != a.ID || !a.Enabled || a.Identity == "" || a.RootID != quickRootV1 || a.Revision != prefix {
			continue
		}
		src := d.source(a)
		if src.ID == sourceID && src.Revision == currentScope {
			// The normal driver fingerprint omits the package source and outer
			// manifest schema. Check both again on the live installation.
			live, err := h.Store.GetInstallation(ctx, quickPluginV1)
			return err == nil && ctx.Err() == nil && live.SourceID == old.SourceID &&
				quickInstallation(live, "0.2.11") && fingerprint(live) == d.revision
		}
	}
	return false
}
