package service

import "testing"

func TestPluginHTTPClientReusesTransportAndReloadsProxy(t *testing.T) {
	f, e := New(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	first, e := f.PluginHTTPClient()
	if e != nil {
		t.Fatal(e)
	}
	next, e := f.PluginHTTPClient()
	if e != nil || first != next {
		t.Fatal("connection pool not reused", e)
	}
	f.configMu.Lock()
	f.config.HTTPProxy = "http://127.0.0.1:19999"
	f.configMu.Unlock()
	changed, e := f.PluginHTTPClient()
	if e != nil || changed == first {
		t.Fatal("proxy reload ignored", e)
	}
	if changed.Timeout.Seconds() != 20 {
		t.Fatal("missing HTTP timeout")
	}
	changed.CloseIdleConnections()
}
