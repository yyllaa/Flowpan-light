package pluginstorage

import (
	"context"
	"flowpan/app/pluginapi"
	"flowpan/app/storage"
)

func (f *files) Share(ctx context.Context, op, parent string, input pluginapi.StorageShareRequest) (info pluginapi.StorageShareInfo, receipt pluginapi.StorageShareReceipt, err error) {
	if !f.driver.definition.Has("share") {
		return info, receipt, storage.ErrUnsupported
	}
	matched := false
	for _, rule := range f.driver.definition.ShareLinks {
		if normalized, ok := rule.Match(input.URL); ok && normalized == input.URL {
			matched = true
			break
		}
	}
	if !matched {
		return info, receipt, storage.ErrInvalidRef
	}
	p := pluginapi.StorageParams{ParentID: parent, Share: &input}
	if op == "resolve" {
		err = f.call(ctx, "share.resolve", p, &info)
	} else {
		err = f.call(ctx, "share."+op, p, &receipt)
	}
	return
}
