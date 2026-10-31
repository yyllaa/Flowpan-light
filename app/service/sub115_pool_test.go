package service

import (
	"encoding/json"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func newSub115PoolTestFlowpan(t *testing.T) *Flowpan {
	t.Helper()
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	return &Flowpan{paths: paths, config: cfg}
}

func TestSub115PoolLegacyImportOnlyWhenPoolConfigUnset(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	f.config.Sub115CookieString = "UID=103442698; CID=test"
	f.config.Sub115PoolAccounts = ""

	if got := f.sub115PoolAccounts(); len(got) != 1 || got[0].ID != legacySub115PoolAccountID {
		t.Fatalf("legacy import=%+v", got)
	}

	f.config.Sub115PoolAccounts = "[]"
	if got := f.sub115PoolAccounts(); len(got) != 0 {
		t.Fatalf("explicit empty pool should stay empty, got=%+v", got)
	}
}

func TestSaveSub115PoolConfigKeepsOnlyBindableRules(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	seed := []Sub115PoolAccount{
		{ID: "logged", Name: "小号1", Enabled: true, Device: core.DefaultDevice, CookieString: "UID=1; CID=a", ReceivePath: "/Flowpan"},
		{ID: "nologin", Name: "小号2", Enabled: true, Device: core.DefaultDevice, ReceivePath: "/Flowpan"},
	}
	data, err := json.Marshal(seed)
	if err != nil {
		t.Fatal(err)
	}
	f.config.Sub115PoolAccounts = string(data)

	saved, err := f.SaveSub115PoolConfig(Sub115PoolConfigPayload{
		Accounts: []Sub115PoolAccountView{
			{ID: "logged", Name: "小号1", Enabled: true, Device: core.DefaultDevice, ReceivePath: "/Flowpan"},
			{ID: "nologin", Name: "小号2", Enabled: true, Device: core.DefaultDevice, ReceivePath: "/Flowpan"},
		},
		Rules: []Sub115PoolRule{
			{EmbyUserID: "u1", AccountID: "logged"},
			{EmbyUserID: "u2", AccountID: "nologin"},
			{EmbyUserID: "u3", AccountID: "missing"},
			{EmbyUserID: "u1", AccountID: "logged"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Rules) != 1 {
		t.Fatalf("rules=%+v", saved.Rules)
	}
	if saved.Rules[0].EmbyUserID != "u1" || saved.Rules[0].AccountID != "logged" || !saved.Rules[0].Enabled {
		t.Fatalf("rule=%+v", saved.Rules[0])
	}
	if !f.Sub115PoolRulesConfigured() {
		t.Fatal("expected effective rule mode")
	}
}

func TestSub115PoolRulesConfiguredIgnoresStaleRules(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	f.config.Sub115PoolAccounts = "[]"
	f.config.Sub115PoolRules = `[{"emby_user_id":"u1","account_id":"missing","enabled":true}]`

	if f.Sub115PoolRulesConfigured() {
		t.Fatal("stale rule should not enable pool rule mode")
	}
}

func TestSub115PoolAccountLookupIgnoresEmbyUserCase(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	accounts := []Sub115PoolAccount{{
		ID: "a1", Name: "小号1", Enabled: true, Device: core.DefaultDevice,
		CookieString: "UID=1; CID=a", ReceivePath: "/Flowpan",
	}}
	accountData, err := json.Marshal(accounts)
	if err != nil {
		t.Fatal(err)
	}
	f.config.Sub115PoolAccounts = string(accountData)
	f.config.Sub115PoolRules = `[{"emby_user_id":"ABC","account_id":"a1","enabled":true}]`

	if _, ok := f.Sub115PoolAccountForEmbyUser("abc"); !ok {
		t.Fatal("expected case-insensitive emby user lookup")
	}
}

func TestSub115PoolRuleForEmbyUserReportsUnavailableExplicitBinding(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	f.config.Sub115PoolAccounts = `[{"id":"a1","name":"小号1","enabled":false,"receive_path":"/Flowpan"}]`
	f.config.Sub115PoolRules = `[{"emby_user_id":"u1","account_id":"a1","enabled":true}]`
	rule, ok := f.Sub115PoolRuleForEmbyUser("U1")
	if !ok || rule.AccountID != "a1" {
		t.Fatalf("expected explicit unavailable binding, rule=%+v ok=%v", rule, ok)
	}
	if _, ok := f.Sub115PoolAccountForEmbyUser("u1"); ok {
		t.Fatal("disabled account must not be selected for playback")
	}
}

func TestApplySub115PoolLoginCookieClearsReceiveCIDOnUserChange(t *testing.T) {
	account := Sub115PoolAccount{
		ID: "a1", Name: "小号1", Enabled: true, Device: core.DefaultDevice,
		CookieString: "UID=1; CID=old", ReceivePath: "/Flowpan", ReceiveCID: 123, UserID: 1, UserName: "old",
	}

	account = applySub115PoolLoginCookie(account, "UID=2; CID=new")
	if account.UserID != 2 {
		t.Fatalf("user_id=%d", account.UserID)
	}
	if account.ReceiveCID != 0 {
		t.Fatalf("receive cid should clear on user change, got=%d", account.ReceiveCID)
	}
	if account.UserName != "" {
		t.Fatalf("user name should clear on user change, got=%q", account.UserName)
	}
}

func TestApplySub115PoolLoginCookieKeepsReceiveCIDForSameUser(t *testing.T) {
	account := Sub115PoolAccount{
		ID: "a1", Name: "小号1", Enabled: true, Device: core.DefaultDevice,
		CookieString: "UID=1; CID=old", ReceivePath: "/Flowpan", ReceiveCID: 123, UserID: 1, UserName: "same",
	}

	account = applySub115PoolLoginCookie(account, "UID=1; CID=new")
	if account.ReceiveCID != 123 {
		t.Fatalf("receive cid should stay for same user, got=%d", account.ReceiveCID)
	}
	if account.UserName != "same" {
		t.Fatalf("user name=%q", account.UserName)
	}
}

func TestDuplicateSub115PoolUserAccount(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	accounts := []Sub115PoolAccount{
		{ID: "a1", Name: "小号1", Enabled: true, Device: core.DefaultDevice, CookieString: "UID=1; CID=a", ReceivePath: "/Flowpan", UserID: 1},
		{ID: "a2", Name: "小号2", Enabled: true, Device: core.DefaultDevice, CookieString: "UID=2; CID=b", ReceivePath: "/Flowpan", UserID: 2},
	}
	data, err := json.Marshal(accounts)
	if err != nil {
		t.Fatal(err)
	}
	f.config.Sub115PoolAccounts = string(data)

	dup, ok := f.duplicateSub115PoolUserAccount("a2", 1)
	if !ok || dup.ID != "a1" {
		t.Fatalf("duplicate=%+v ok=%v", dup, ok)
	}
	if _, ok := f.duplicateSub115PoolUserAccount("a1", 1); ok {
		t.Fatal("same account should not be duplicate")
	}
}

func TestSign115TargetUsesLegacyPoolCookieForSub115(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	f.config.Sub115CookieString = "UID=1; CID=old; SEID=old"
	f.config.Sub115Device = "ios"
	accounts := []Sub115PoolAccount{{
		ID: legacySub115PoolAccountID, Name: "小号1", Enabled: true, Device: "ipad",
		CookieString: "UID=2; CID=pool; SEID=pool", ReceivePath: "/Flowpan", UserID: 2,
	}}
	data, err := json.Marshal(accounts)
	if err != nil {
		t.Fatal(err)
	}
	f.config.Sub115PoolAccounts = string(data)

	target, err := f.sign115Target("sub115")
	if err != nil {
		t.Fatal(err)
	}
	if target.Account != recycleAccountSub115 || target.Device != "ipad" {
		t.Fatalf("target=%+v", target)
	}
	if got := p115.UserIDFromCookieString(target.Client.SaveCookieString()); got != 2 {
		t.Fatalf("expected legacy pool cookie user id, got=%d", got)
	}
}

func TestPlugin115ClientUsesLegacyPoolCookieForSub115(t *testing.T) {
	f := newSub115PoolTestFlowpan(t)
	f.config.Sub115CookieString = "UID=1; CID=old; SEID=old"
	f.config.Sub115Device = "ios"
	accounts := []Sub115PoolAccount{{
		ID: legacySub115PoolAccountID, Name: "小号1", Enabled: true, Device: "ipad",
		CookieString: "UID=2; CID=pool; SEID=pool", ReceivePath: "/Flowpan", UserID: 2,
	}}
	data, err := json.Marshal(accounts)
	if err != nil {
		t.Fatal(err)
	}
	f.config.Sub115PoolAccounts = string(data)

	client, account, device, err := f.plugin115ClientWithDevice("sub115")
	if err != nil {
		t.Fatal(err)
	}
	if account != recycleAccountSub115 || device != "ipad" {
		t.Fatalf("account=%s device=%s", account, device)
	}
	if got := p115.UserIDFromCookieString(client.SaveCookieString()); got != 2 {
		t.Fatalf("expected legacy pool cookie user id, got=%d", got)
	}
}
