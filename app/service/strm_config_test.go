package service

import (
	"fmt"
	"sync"
	"testing"

	"flowpan/app/core"
)

func TestStrmConfigEventNotifySettings(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			StrmMediaExts:        core.DefaultStrmExts,
			StrmRequestInterval:  1.5,
			StrmEventNotifyToken: "old-secret",
		},
	}
	payload := f.StrmConfig("https://flowpan.example/")
	if payload.EventNotifyURL != "https://flowpan.example/api/strm/events/notify" {
		t.Fatalf("event notify URL=%q", payload.EventNotifyURL)
	}
	if err := f.SaveStrmConfig(StrmConfigPayload{
		MediaExts:        core.DefaultStrmExts,
		RequestInterval:  1.5,
		EventNotifyToken: " new-secret ",
	}); err != nil {
		t.Fatal(err)
	}
	if token := f.Config().StrmEventNotifyToken; token != "new-secret" {
		t.Fatalf("event notify token=%q", token)
	}
}

func TestStrmConfigSnapshotRemainsStable(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			StrmEnabled:          true,
			StrmLocalPath:        "old-local",
			StrmPanPath:          "/old-pan",
			StrmMediaExts:        core.DefaultStrmExts,
			StrmRequestInterval:  1.5,
			StrmEventNotifyToken: "old-token",
		},
	}

	snapshot := f.Config()
	if !f.configMu.TryLock() {
		t.Fatal("taking a STRM config snapshot must not retain configMu")
	}
	f.configMu.Unlock()
	if err := f.SaveStrmConfig(StrmConfigPayload{
		Enabled:          true,
		LocalPath:        "new-local",
		PanPath:          "/new-pan",
		MediaExts:        core.DefaultStrmExts,
		RequestInterval:  2,
		EventNotifyToken: "new-token",
	}); err != nil {
		t.Fatal(err)
	}

	if snapshot.StrmLocalPath != "old-local" || snapshot.StrmPanPath != "/old-pan" || snapshot.StrmEventNotifyToken != "old-token" {
		t.Fatalf("task snapshot changed after save: %+v", snapshot)
	}
	current := f.Config()
	if current.StrmLocalPath != "new-local" || current.StrmPanPath != "/new-pan" || current.StrmEventNotifyToken != "new-token" {
		t.Fatalf("current config not updated: %+v", f.StrmConfig(""))
	}
}

func TestStrmConfigConcurrentSnapshotsAndSaves(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			StrmLocalPath:        "local-initial",
			StrmPanPath:          "/pan-initial",
			StrmMediaExts:        core.DefaultStrmExts,
			StrmRequestInterval:  1.5,
			StrmEventNotifyToken: "token-initial",
		},
	}

	start := make(chan struct{})
	errCh := make(chan error, 5)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 20; i++ {
			suffix := "a"
			if i%2 != 0 {
				suffix = "b"
			}
			if err := f.SaveStrmConfig(StrmConfigPayload{
				LocalPath:        "local-" + suffix,
				PanPath:          "/pan-" + suffix,
				MediaExts:        core.DefaultStrmExts,
				RequestInterval:  1.5,
				EventNotifyToken: "token-" + suffix,
			}); err != nil {
				errCh <- err
				return
			}
		}
	}()
	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 100; i++ {
				payload := f.StrmConfig("http://flowpan.local")
				_ = f.Config().StrmLocalPath
				suffix := "initial"
				switch payload.EventNotifyToken {
				case "token-a":
					suffix = "a"
				case "token-b":
					suffix = "b"
				case "token-initial":
				default:
					errCh <- fmt.Errorf("unexpected token %q", payload.EventNotifyToken)
					return
				}
				if payload.LocalPath != "local-"+suffix || payload.PanPath != "/pan-"+suffix {
					errCh <- fmt.Errorf("torn STRM config snapshot: %+v", payload)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}
