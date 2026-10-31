package p115

import "testing"

func resetAPIRequestStatsForTest() {
	apiStatsCounter.Reset()
}

func TestAPIRequestStatsSeparatesAccounts(t *testing.T) {
	resetAPIRequestStatsForTest()
	t.Cleanup(resetAPIRequestStatsForTest)

	recordAPIRequest("115大号", "get", "https://webapi.115.com/files?cid=1")
	recordAPIRequest("115小号", "post", "https://webapi.115.com/files/move")
	recordAPIRequest("115小号", "post", "https://webapi.115.com/files/move")

	stats := APIRequestStats()
	if stats.Total != 3 {
		t.Fatalf("Total = %d, want 3", stats.Total)
	}
	if stats.ByAccount["115大号"] != 1 || stats.ByAccount["115小号"] != 2 {
		t.Fatalf("ByAccount = %#v", stats.ByAccount)
	}
	key := "POST https://webapi.115.com/files/move"
	if stats.ByAccountPath["115小号"][key] != 2 {
		t.Fatalf("ByAccountPath[115小号][%q] = %d, want 2", key, stats.ByAccountPath["115小号"][key])
	}
}
