package pluginstorage

import (
	"context"
	"flowpan/app/pluginapi"
	"flowpan/app/storage"
)

func (f *files) Changes(ctx context.Context, cursor string, limit int) (storage.ChangePage, error) {
	var p pluginapi.StorageChanges
	if err := f.call(ctx, "changes", pluginapi.StorageParams{Cursor: cursor, Limit: limit}, &p); err != nil {
		return storage.ChangePage{}, err
	}
	page := storage.ChangePage{Cursor: p.Cursor, HasMore: p.HasMore, Items: []storage.Change{}}
	for _, c := range p.Items {
		page.Items = append(page.Items, storage.Change{ID: c.ID, Kind: c.Kind, ParentIDs: c.ParentIDs, ObjectIDs: c.ObjectIDs})
	}
	return page, nil
}
