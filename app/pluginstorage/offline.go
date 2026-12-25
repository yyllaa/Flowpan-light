package pluginstorage

import (
	"context"

	"flowpan/app/pluginapi"
	"flowpan/app/storage"
)

func (f *files) Offline(ctx context.Context, op, parent string, input pluginapi.StorageOfflineRequest) (info pluginapi.StorageOfflineInfo, receipt pluginapi.StorageOfflineReceipt, err error) {
	if !f.driver.definition.Has("offline") {
		return info, receipt, storage.ErrUnsupported
	}
	if op != "resolve" && op != "save" && op != "status" {
		return info, receipt, storage.ErrUnsupported
	}
	p := pluginapi.StorageParams{ParentID: parent, Offline: &input}
	if op == "resolve" {
		err = f.call(ctx, "offline.resolve", p, &info)
	} else {
		err = f.call(ctx, "offline."+op, p, &receipt)
	}
	return
}

func (f *files) OfflineQuota(ctx context.Context) (quota pluginapi.StorageOfflineQuota, err error) {
	if !f.driver.definition.Has("offline") {
		return quota, storage.ErrUnsupported
	}
	err = f.call(ctx, "offline.quota", pluginapi.StorageParams{}, &quota)
	return
}
