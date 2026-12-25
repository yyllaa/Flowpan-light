package pluginstorage

import (
	"context"
	"flowpan/app/pluginapi"
	"flowpan/app/storage"
	"flowpan/tests/wopanfixture"
	"testing"
)

func TestWopanRealWASMShareResolveAndSave(t *testing.T) {
	ctx := context.Background()
	srv := wopanfixture.New()
	defer srv.Close()
	d, _ := wopanTestDriver(t, srv)
	a := configureWopan(t, d, srv, wopanfixture.TokenA, "refresh-a")
	b := configureWopan(t, d, srv, wopanfixture.TokenB, "refresh-b")
	files, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	request := pluginapi.StorageShareRequest{URL: "https://panservice.mail.wo.cn/h5/wocloudshare/?clientId=1001000035&shareCode=kpIX&shareId=95e4732b5f9e41fcbd096decdf84371b"}
	info, _, err := files.Share(ctx, "resolve", files.Source().RootID, request)
	if err != nil || len(info.Entries) != 1 || info.Entries[0].Name != "sample.flac" {
		t.Fatal(info, err)
	}
	request.Info = &info
	_, receipt, err := files.Share(ctx, "save", files.Source().RootID, request)
	if err != nil || !receipt.Done || receipt.Count != 1 {
		t.Fatal(receipt, err)
	}
	other, err := d.open(ctx, d.source(b))
	if err != nil {
		t.Fatal(err)
	}
	page, err := other.List(ctx, other.Ref(other.Source().RootID), storage.ListOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range page.Items {
		if e.Name == "sample.flac" {
			t.Fatal("share saved to wrong account")
		}
	}
	if srv.Count("ShareFileDetail") != 1 || srv.Count("ReceiveShare") != 1 {
		t.Fatal("unexpected API repetition")
	}
	if err = srv.Check(); err != nil {
		t.Fatal(err)
	}
	request.URL = "https://undeclared.test/share/"
	if _, _, err = files.Share(ctx, "resolve", files.Source().RootID, request); err == nil || srv.Count("ShareFileDetail") != 1 {
		t.Fatal("unclaimed link executed")
	}
}
