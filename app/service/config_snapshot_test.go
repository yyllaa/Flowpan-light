package service

import (
	"bytes"
	"os"
	"sync"
	"testing"

	"flowpan/app/core"
)

func TestConfigSnapshotReaderDoesNotTear(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	setPair := func(path, cid string) error {
		return f.updateConfig(func(cfg *core.Config) {
			cfg.TransferTargetPath = path
			cfg.TransferTargetCID = cid
		})
	}
	if err := setPair("/snapshot-a", "cid-a"); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	done := make(chan struct{})
	errCh := make(chan string, 4)
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			<-start
			for {
				select {
				case <-done:
					return
				default:
					cfg := f.LinkTransferConfig()
					if (cfg.TargetPath == "/snapshot-a" && cfg.TargetCID == "cid-a") ||
						(cfg.TargetPath == "/snapshot-b" && cfg.TargetCID == "cid-b") {
						continue
					}
					errCh <- cfg.TargetPath + "\x00" + cfg.TargetCID
					return
				}
			}
		}()
	}
	close(start)
	for i := range 24 {
		if i%2 == 0 {
			err = setPair("/snapshot-b", "cid-b")
		} else {
			err = setPair("/snapshot-a", "cid-a")
		}
		if err != nil {
			break
		}
	}
	close(done)
	readers.Wait()
	close(errCh)
	if err != nil {
		t.Fatal(err)
	}
	for pair := range errCh {
		t.Fatalf("torn config snapshot: %q", pair)
	}
}

func TestScopedServiceFilesDoNotReadConfigDirectly(t *testing.T) {
	files := []string{
		"ai.go",
		"http_proxy.go",
		"interaction_commands.go",
		"interaction_notify_telegram.go",
		"interaction_wecom.go",
		"link_transfer.go",
		"organize.go",
		"plugin_schedule.go",
		"plugin_tools.go",
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("f.config.")) {
			t.Errorf("%s reads f.config directly", name)
		}
	}
}
