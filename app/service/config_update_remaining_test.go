package service

import (
	"encoding/json"
	"sync"
	"testing"

	"flowpan/app/core"
)

func TestRemainingConfigSettersSerializeMutations(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	setters := []func() error{
		func() error {
			_, err := f.SaveSub115Config(Sub115ConfigPayload{
				Enabled: true, Device: core.DefaultDevice, ReceivePath: "/sub115-receive",
			})
			return err
		},
		func() error {
			_, err := f.SaveSub115PoolConfig(Sub115PoolConfigPayload{
				Accounts: []Sub115PoolAccountView{{
					ID: "pool-account", Name: "pool", Enabled: true,
					Device: core.DefaultDevice, ReceivePath: "/pool-receive",
				}},
			})
			return err
		},
	}

	start := make(chan struct{})
	errCh := make(chan error, len(setters))
	var wg sync.WaitGroup
	for _, setter := range setters {
		wg.Add(1)
		go func(setter func() error) {
			defer wg.Done()
			<-start
			if err := setter(); err != nil {
				errCh <- err
			}
		}(setter)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	assertConfig := func(label string, cfg core.Config) {
		t.Helper()
		if !cfg.Sub115Enabled || cfg.Sub115Device != core.DefaultDevice || cfg.Sub115ReceivePath != "/sub115-receive" {
			t.Fatalf("%s sub115 config lost: %+v", label, cfg)
		}
		var accounts []Sub115PoolAccount
		if err := json.Unmarshal([]byte(cfg.Sub115PoolAccounts), &accounts); err != nil || len(accounts) != 1 || accounts[0].ID != "pool-account" || accounts[0].ReceivePath != "/pool-receive" {
			t.Fatalf("%s sub115 pool config lost: raw=%q accounts=%+v err=%v", label, cfg.Sub115PoolAccounts, accounts, err)
		}
	}
	assertConfig("in-memory", f.Config())
	persisted, err := core.LoadConfig(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	assertConfig("persisted", persisted)
}
