package pluginstorage

import (
	"errors"
	"flowpan/app/pluginapi"
	"net/http"
	"testing"
	"time"
)

func TestPluginNetworkStorageTransfers(t *testing.T) {
	d, a := testDriver(t, "files.example.com")
	f := &files{driver: d, account: a}
	base := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone(), Timeout: 20 * time.Second}
	selected := ""
	d.host.ClientFor = func(def pluginapi.Definition) (*http.Client, error) {
		selected = def.ProxyMode()
		return base, nil
	}
	for _, mode := range []string{pluginapi.ProxyDirect, pluginapi.ProxyProject} {
		d.installation.Manifest.Definition.Network = &pluginapi.NetworkPolicy{Proxy: mode}
		for _, write := range []bool{false, true} {
			client, err := f.client(write)
			if err != nil || selected != mode || client.Transport != base.Transport || client.Timeout != 0 || base.Timeout != 20*time.Second {
				t.Fatal("transfer did not retain declared transport or stream timeout", err)
			}
		}
	}
	d.host.ClientFor = func(pluginapi.Definition) (*http.Client, error) { return nil, errors.New("proxy not configured") }
	if client, err := f.client(true); client != nil || err == nil {
		t.Fatal("transfer ignored proxy error")
	}
	d.host.ClientFor = nil
	if client, err := f.client(false); client != nil || err == nil {
		t.Fatal("standalone bridge silently downgraded required proxy")
	}
	d.installation.Manifest.Definition.Network.Proxy = pluginapi.ProxyDirect
	if client, err := f.client(false); err != nil || client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("standalone direct bridge inherited system proxy", err)
	}
}
