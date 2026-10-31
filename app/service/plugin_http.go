package service

import (
	"flowpan/app/core"
	"net/http"
	"time"
)

// PluginHTTPClient shares the configured core proxy policy and bounded transport.
func (f *Flowpan) PluginHTTPClient() (*http.Client, error) {
	proxy := core.NormalizeHTTPProxy(f.Config().HTTPProxy)
	f.pluginHTTPMu.Lock()
	defer f.pluginHTTPMu.Unlock()
	if f.pluginHTTP != nil && f.pluginHTTPProxy == proxy {
		return f.pluginHTTP, nil
	}
	c, _, e := newHTTPClientWithOptionalProxy(proxy, 20*time.Second)
	if e != nil {
		return nil, e
	}
	if f.pluginHTTP != nil {
		f.pluginHTTP.CloseIdleConnections()
	}
	f.pluginHTTP, f.pluginHTTPProxy = c, proxy
	return c, nil
}
