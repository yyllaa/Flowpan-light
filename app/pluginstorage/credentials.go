package pluginstorage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"flowpan/app/pluginapi"
	"flowpan/app/storage"
)

func (d *driver) rotate(ctx context.Context, old account, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var v pluginapi.StorageCredentials
	if err = json.Unmarshal(raw, &v); err != nil || len(v.Credentials) == 0 || len(v.Credentials) > 32768 || strings.TrimSpace(string(v.Credentials)) == "null" {
		return fmt.Errorf("网盘续期凭据无效")
	}
	d.host.dataMu.Lock()
	defer d.host.dataMu.Unlock()
	if err = d.active(ctx); err != nil {
		return err
	}
	records, err := d.records(ctx)
	if err != nil {
		return err
	}
	now, ok := records[old.ID]
	if !ok || now.Revision != old.Revision || now.Identity != old.Identity || now.RootID != old.RootID {
		return storage.ErrSourceChanged
	}
	now.Credentials = v.Credentials
	if !v.ExpiresAt.IsZero() {
		now.ExpiresAt = v.ExpiresAt
	}
	records[old.ID] = now
	return d.saveRecords(ctx, records)
}
