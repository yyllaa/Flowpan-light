package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type AudiobookConfigPayload struct {
	CloudEnabled        bool   `json:"cloud_enabled"`
	CloudPath           string `json:"cloud_path"`
	Enabled             bool   `json:"enabled"`
	Root                string `json:"root"`
	ScanIntervalMinutes int    `json:"scan_interval_minutes"`
	ShowAuthors         *bool  `json:"show_authors"`
}

func (f *Flowpan) AudiobookConfig() AudiobookConfigPayload {
	cfg := f.Config()
	return AudiobookConfigPayload{
		CloudEnabled: cfg.AudiobookCloudEnabled, CloudPath: cfg.AudiobookCloudPath,
		Enabled:             cfg.AudiobookEnabled,
		Root:                strings.TrimSpace(cfg.AudiobookRoot),
		ScanIntervalMinutes: core.NormalizeAudiobookScanInterval(cfg.AudiobookScanIntervalMinutes),
		ShowAuthors:         boolPtr(!cfg.AudiobookHideAuthors),
	}
}

func boolPtr(value bool) *bool {
	return &value
}

func (f *Flowpan) SaveAudiobookConfig(input AudiobookConfigPayload) (AudiobookConfigPayload, error) {
	root := strings.TrimSpace(input.Root)
	if input.Enabled && !input.CloudEnabled && root == "" {
		return AudiobookConfigPayload{}, errors.New("请选择本地书库或网盘目录")
	}
	if input.CloudEnabled && (!strings.HasPrefix(input.CloudPath, "/") || p115.CleanPath(input.CloudPath) == "/") {
		return AudiobookConfigPayload{}, errors.New("请选择具体的有声书网盘目录")
	}
	if root != "" {
		if root == "" {
			return AudiobookConfigPayload{}, errors.New("启用有声书服务前请选择书库目录")
		}
		absoluteRoot, err := filepath.Abs(root)
		if err != nil {
			return AudiobookConfigPayload{}, err
		}
		info, err := os.Stat(absoluteRoot)
		if err != nil {
			return AudiobookConfigPayload{}, err
		}
		if !info.IsDir() {
			return AudiobookConfigPayload{}, errors.New("有声书书库路径不是目录")
		}
		root = absoluteRoot
	}

	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.AudiobookCloudEnabled = input.CloudEnabled
		cfg.AudiobookCloudPath = p115.CleanPath(input.CloudPath)
		cfg.AudiobookEnabled = input.Enabled
		cfg.AudiobookRoot = root
		cfg.AudiobookScanIntervalMinutes = core.NormalizeAudiobookScanInterval(input.ScanIntervalMinutes)
		if input.ShowAuthors != nil {
			cfg.AudiobookHideAuthors = !*input.ShowAuthors
		}
	}); err != nil {
		return AudiobookConfigPayload{}, err
	}
	return f.AudiobookConfig(), nil
}
