package p115

import (
	"strings"

	"flowpan/app/core"
)

type APIStats = core.APIStats

const defaultAPIStatsAccount = "115大号"

var apiStatsCounter = core.NewAPIStatsCounter()

func recordAPIRequest(account string, method string, rawURL string) {
	apiStatsCounter.Record(normalizeAPIStatsAccount(account), method, rawURL)
}

func normalizeAPIStatsAccount(account string) string {
	account = strings.TrimSpace(account)
	if account == "" {
		return defaultAPIStatsAccount
	}
	return account
}

func APIRequestStats() APIStats {
	return apiStatsCounter.Stats()
}
