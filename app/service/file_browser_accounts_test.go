package service

import (
	"flowpan/app/core"
	"strings"
	"testing"
)

func TestFileAccountsAreLocalAndIsolated(t *testing.T) {
	f := &Flowpan{config: core.Config{CookieString: "UID=100_A1; CID=fixture", Sub115PoolAccounts: `[{"id":"sub-a","name":"小号","enabled":true,"cookie_string":"UID=200_A1; CID=fixture"}]`}}
	accounts := f.FileAccounts()
	if len(accounts) != 2 {
		t.Fatal(accounts)
	}
	a, e := f.FileAccount("sub-a")
	if e != nil {
		t.Fatal(e)
	}
	if a.Scope == f.FileBrowserScope() || !a.Current() {
		t.Fatal("account isolation")
	}
	f.config.Sub115PoolAccounts = strings.ReplaceAll(f.config.Sub115PoolAccounts, "200_A1", "200_A2")
	if !a.Current() {
		t.Fatal("same UID relogin")
	}
	f.config.Sub115PoolAccounts = strings.ReplaceAll(f.config.Sub115PoolAccounts, "200_A2", "300_A1")
	if a.Current() {
		t.Fatal("changed identity")
	}
	if _, e = f.FileAccount("missing"); e == nil {
		t.Fatal("unknown account fell back to main")
	}
	if f.Config().CookieString != "UID=100_A1; CID=fixture" {
		t.Fatal("main account mutated")
	}
	t.Log("FILE_ACCOUNTS_OK local_only=1 main_mutation=0 unknown_fallback=0 uid_isolation=1")
}
