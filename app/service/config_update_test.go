package service

import (
	"fmt"
	"sync"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestUpdateConfigSerializesConcurrentMutations(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{paths: paths}

	const writers = 4
	const updatesPerWriter = 5
	start := make(chan struct{})
	done := make(chan struct{})
	errCh := make(chan error, writers+1)
	var writerWG sync.WaitGroup
	for range writers {
		writerWG.Add(1)
		go func() {
			defer writerWG.Done()
			<-start
			for range updatesPerWriter {
				if err := f.updateConfig(func(cfg *core.Config) {
					cfg.OpenAppID++
					cfg.OpenTokenUpdatedAt = cfg.OpenAppID
				}); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		<-start
		for {
			select {
			case <-done:
				return
			default:
				cfg := f.Config()
				if cfg.OpenTokenUpdatedAt != cfg.OpenAppID {
					errCh <- fmt.Errorf("torn config snapshot: app_id=%d updated_at=%d", cfg.OpenAppID, cfg.OpenTokenUpdatedAt)
					return
				}
			}
		}
	}()

	close(start)
	writerWG.Wait()
	close(done)
	readerWG.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	want := int64(writers * updatesPerWriter)
	if got := f.Config().OpenAppID; got != want {
		t.Fatalf("in-memory app id = %d, want %d", got, want)
	}
	persisted, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.OpenAppID != want || persisted.OpenTokenUpdatedAt != want {
		t.Fatalf("persisted config lost updates: app_id=%d updated_at=%d", persisted.OpenAppID, persisted.OpenTokenUpdatedAt)
	}
}

func TestUpdateConfigKeepsMemoryUnchangedWhenPersistenceFails(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	paths.ConfigFile = paths.ConfigDir
	f := &Flowpan{paths: paths, config: core.Config{OpenAppID: 7}}

	err = f.updateConfig(func(cfg *core.Config) {
		cfg.OpenAppID = 99
	})
	if err == nil {
		t.Fatal("updateConfig succeeded with a directory as config database")
	}
	if got := f.Config().OpenAppID; got != 7 {
		t.Fatalf("in-memory config changed after persistence failure: got %d, want 7", got)
	}
}

func TestPluginScheduleSettersKeepSavedSecrets(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			Plugin115RecycleSchedulePassword: "saved-legacy-password",
			Plugin115RecycleMainPassword:     "saved-main-password",
			Plugin115RecycleSubPassword:      "saved-sub-password",
		},
	}

	if _, err := f.SavePluginScheduleConfig(PluginScheduleConfig{
		Recycle: Plugin115RecycleScheduleConfig{Cron: defaultRecycleScheduleCron},
		Sign:    Plugin115SignScheduleConfig{Cron: defaultSignScheduleCron},
	}); err != nil {
		t.Fatal(err)
	}

	assertSecrets := func(label string, cfg core.Config) {
		t.Helper()
		if cfg.Plugin115RecycleSchedulePassword != "saved-legacy-password" || cfg.Plugin115RecycleMainPassword != "saved-main-password" || cfg.Plugin115RecycleSubPassword != "saved-sub-password" {
			t.Fatalf("%s recycle passwords were cleared", label)
		}
	}
	assertSecrets("in-memory", f.Config())
	persisted, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	assertSecrets("persisted", persisted)
}

func TestConfigSettersAndReadersAreConcurrentSafe(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.saveOpenToken(1001, p115.OpenToken{AppID: 1001, AccessToken: "access-token", RefreshToken: "refresh-token"}); err != nil {
		t.Fatal(err)
	}
	setters := []func() error{
		func() error {
			return f.SaveBasicConfig(BasicConfigPayload{
				DEVICETYPE:  core.DefaultDevice,
				APIWAITTIME: 0.25,
				USEOPENAPI:  true,
				M115APPID:   1001,
			})
		},
		func() error {
			return f.SaveEmbyConfig(EmbyConfigPayload{
				Enabled:            true,
				TargetURL:          "http://emby.example",
				APIKey:             "emby-key",
				PlaybackMode:       core.EmbyModeProxy,
				BypassLavfProbe:    true,
				Port:               8097,
				NotifyToken:        "notify-token",
				RecentWatchedLimit: 12,
				RecentlyAddedLimit: 13,
			})
		},
		func() error {
			return f.SaveStrmConfig(StrmConfigPayload{
				Enabled:                    true,
				LocalPath:                  "strm-local",
				PanPath:                    "/strm-pan",
				MediaExts:                  "mkv,mp4",
				RequestInterval:            0.5,
				IncrementalIntervalMinutes: 15,
				EventNotifyToken:           "strm-token",
				URLFormat:                  "query",
			})
		},
		func() error {
			_, err := f.SaveInteractionConfig(InteractionConfigPayload{
				Telegram: InteractionTelegramConfig{
					Enabled:     true,
					BotToken:    "telegram-token",
					PollEnabled: true,
					Allowed:     "42",
					NotifyChats: "42",
				},
				WeCom: InteractionWeComConfig{
					Enabled:        true,
					CorpID:         "corp",
					AgentID:        "agent",
					Secret:         "secret",
					Token:          "token",
					EncodingAESKey: "aes-key",
					Allowed:        "alice",
					NotifyTo:       "alice",
				},
				Notify: InteractionNotifyConfig{
					LinkTask: true,
					Plugin:   true,
				},
				Callback: InteractionCallbackInfo{BaseURL: "https://flowpan.example.com"},
			})
			return err
		},
	}

	start := make(chan struct{})
	done := make(chan struct{})
	errCh := make(chan error, len(setters)+3)
	var writerWG sync.WaitGroup
	for _, setter := range setters {
		writerWG.Add(1)
		go func(setter func() error) {
			defer writerWG.Done()
			<-start
			if err := setter(); err != nil {
				errCh <- err
			}
		}(setter)
	}
	var readerWG sync.WaitGroup
	for range 3 {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			<-start
			for {
				select {
				case <-done:
					return
				default:
					_ = f.BasicConfig()
					_ = f.EmbyConfig("http://flowpan.local")
					_ = f.StrmConfig("http://flowpan.local")
					_ = f.InteractionConfig("http://flowpan.local")
					_ = f.recyclePasswordForAccount(recycleAccountMain, "")
					_, _ = f.recycle115Target(recycleAccountMain)
				}
			}
		}()
	}

	close(start)
	writerWG.Wait()
	close(done)
	readerWG.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	assertConfig := func(label string, cfg core.Config) {
		t.Helper()
		if cfg.Device != core.DefaultDevice || cfg.APIWaitTime != 0.25 || !cfg.UseOpenAPI || cfg.OpenAppID != 1001 {
			t.Fatalf("%s basic config lost: %+v", label, cfg)
		}
		if !cfg.EmbyEnabled || cfg.EmbyTargetURL != "http://emby.example" || cfg.EmbyAPIKey != "emby-key" || cfg.EmbyNotifyToken != "notify-token" {
			t.Fatalf("%s emby config lost: %+v", label, cfg)
		}
		if !cfg.StrmEnabled || cfg.StrmLocalPath != "strm-local" || cfg.StrmPanPath != "/strm-pan" || cfg.StrmEventNotifyToken != "strm-token" {
			t.Fatalf("%s strm config lost: %+v", label, cfg)
		}
		if !cfg.InteractionTelegramEnabled || cfg.InteractionTelegramBotToken != "telegram-token" || !cfg.InteractionWeComEnabled || cfg.InteractionWeComSecret != "secret" || cfg.InteractionCallbackBaseURL != "https://flowpan.example.com" {
			t.Fatalf("%s interaction config lost: %+v", label, cfg)
		}
	}
	assertConfig("in-memory", f.Config())
	persisted, err := core.LoadConfig(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	assertConfig("persisted", persisted)
}

func TestSaveBasicConfigDoesNotEnableOpenAPIWithoutToken(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SaveBasicConfig(BasicConfigPayload{
		USEOPENAPI: true,
		M115APPID:  1001,
	}); err != nil {
		t.Fatal(err)
	}
	cfg := f.Config()
	if cfg.UseOpenAPI {
		t.Fatalf("OpenAPI should stay disabled until authorization succeeds: %+v", cfg)
	}
	if cfg.OpenAppID != 1001 {
		t.Fatalf("AppID should still be saved for bootstrap: %d", cfg.OpenAppID)
	}
}

func TestSaveBasicConfigPreservesExternalAPIWhenFieldsAreAbsent(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.ExternalAPIEnabled = true
		cfg.ExternalAPIToken = "external-secret"
		cfg.ExternalAPIScopes = "read,delete"
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveBasicConfig(BasicConfigPayload{
		DEVICETYPE:  f.Config().Device,
		APIWAITTIME: 1,
	}); err != nil {
		t.Fatal(err)
	}
	cfg := f.Config()
	if !cfg.ExternalAPIEnabled || cfg.ExternalAPIToken != "external-secret" || cfg.ExternalAPIScopes != "read,delete" {
		t.Fatalf("external api config was not preserved: %+v", cfg)
	}
}

func TestSaveBasicConfigClearsOpenTokenWhenAppIDChanges(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.saveOpenToken(1001, p115.OpenToken{AppID: 1001, AccessToken: "access-token", RefreshToken: "refresh-token"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveBasicConfig(BasicConfigPayload{
		USEOPENAPI: true,
		M115APPID:  1003,
	}); err != nil {
		t.Fatal(err)
	}
	cfg := f.Config()
	if cfg.UseOpenAPI || cfg.OpenAccessToken != "" || cfg.OpenRefreshToken != "" || cfg.OpenTokenUpdatedAt != 0 {
		t.Fatalf("AppID change should clear old OpenAPI authorization and disable OpenAPI: %+v", cfg)
	}
	if cfg.OpenAppID != 1003 {
		t.Fatalf("AppID mismatch: %d", cfg.OpenAppID)
	}
}

func TestSaveBasicConfigClearsOpenTokenWhenDisabled(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.saveOpenToken(1001, p115.OpenToken{AppID: 1001, AccessToken: "access-token", RefreshToken: "refresh-token"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveBasicConfig(BasicConfigPayload{
		USEOPENAPI: false,
		M115APPID:  1001,
	}); err != nil {
		t.Fatal(err)
	}
	cfg := f.Config()
	if cfg.UseOpenAPI || cfg.OpenAccessToken != "" || cfg.OpenRefreshToken != "" || cfg.OpenTokenUpdatedAt != 0 {
		t.Fatalf("disabling OpenAPI should clear old authorization: %+v", cfg)
	}
	if cfg.OpenAppID != 1001 {
		t.Fatalf("AppID should be preserved for future explicit auth: %d", cfg.OpenAppID)
	}
}
