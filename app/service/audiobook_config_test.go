package service

import (
	"path/filepath"
	"testing"
)

func TestSaveAudiobookConfig(t *testing.T) {
	home := t.TempDir()
	flowpan, err := New(home)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	showAuthors := false
	saved, err := flowpan.SaveAudiobookConfig(AudiobookConfigPayload{
		Enabled:             true,
		Root:                root,
		ScanIntervalMinutes: 30,
		ShowAuthors:         &showAuthors,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Enabled || saved.Root != filepath.Clean(root) || saved.ScanIntervalMinutes != 30 || saved.ShowAuthors == nil || *saved.ShowAuthors {
		t.Fatalf("unexpected config: %+v", saved)
	}
	reloaded, err := New(home)
	if err != nil {
		t.Fatal(err)
	}
	reloadedConfig := reloaded.AudiobookConfig()
	if reloadedConfig.ShowAuthors == nil || *reloadedConfig.ShowAuthors {
		t.Fatalf("expected hidden authors setting to persist: %+v", reloadedConfig)
	}
}

func TestAudiobookConfigShowsAuthorsByDefaultAndPreservesOmittedField(t *testing.T) {
	home := t.TempDir()
	flowpan, err := New(home)
	if err != nil {
		t.Fatal(err)
	}
	initial := flowpan.AudiobookConfig()
	if initial.ShowAuthors == nil || !*initial.ShowAuthors {
		t.Fatalf("expected authors to be shown by default: %+v", initial)
	}
	if _, err := flowpan.SaveAudiobookConfig(AudiobookConfigPayload{ScanIntervalMinutes: 30}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(home)
	if err != nil {
		t.Fatal(err)
	}
	reloadedConfig := reloaded.AudiobookConfig()
	if reloadedConfig.ShowAuthors == nil || !*reloadedConfig.ShowAuthors {
		t.Fatalf("omitted show_authors must preserve the existing setting: %+v", reloadedConfig)
	}
}

func TestSaveAudiobookConfigRequiresDirectoryWhenEnabled(t *testing.T) {
	flowpan, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flowpan.SaveAudiobookConfig(AudiobookConfigPayload{Enabled: true}); err == nil {
		t.Fatal("expected missing directory error")
	}
}
