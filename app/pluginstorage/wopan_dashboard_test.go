package pluginstorage

import (
	"encoding/json"
	"strings"
	"testing"

	"flowpan/app/p139"
	"flowpan/app/pluginruntime"
	"flowpan/tests/wopanfixture"
)

func TestWopanRealWASMDashboardStats(t *testing.T) {
	legacy := p139.APIRequestStats().Total
	peer := wopanfixture.New()
	defer peer.Close()
	driver, _ := wopanTestDriver(t, peer)
	account := configureWopan(t, driver, peer, wopanfixture.TokenA, "refresh-a")
	stats := pluginruntime.PluginAPIStats()["wopan"]
	if stats.Name != "联通云盘" || stats.ByAccount["wopan:"+account.ID] == 0 || len(stats.ByAccountPath["wopan:"+account.ID]) == 0 {
		t.Fatalf("real WASM requests missing from dashboard: %+v", stats)
	}
	if p139.APIRequestStats().Total != legacy {
		t.Fatal("Wopan HTTP requests counted as 139")
	}
	encoded, _ := json.Marshal(stats)
	if strings.Contains(string(encoded), wopanfixture.TokenA) || strings.Contains(string(encoded), "refresh-a") {
		t.Fatal("credentials in API statistics")
	}
	if pluginruntime.PluginAPIStats()["wopan"].Total != stats.Total {
		t.Fatal("reading dashboard counters dispatched a request")
	}
	t.Logf("REAL_WASM_DASHBOARD_OK provider=wopan account_requests=%d endpoints=%d legacy139_unchanged=true", stats.ByAccount["wopan:"+account.ID], len(stats.ByAccountPath["wopan:"+account.ID]))
}
