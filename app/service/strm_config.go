package service

import (
	"strings"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func (f *Flowpan) StrmConfig(baseURL string) StrmConfigPayload {
	cfg := f.Config()
	internalBaseURL := strmInternalBaseURLForConfig(cfg.StrmInternalBaseURL, baseURL)
	urlPrefix := ""
	if internalBaseURL != "" {
		urlPrefix = internalBaseURL + "/d"
	}
	eventNotifyURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if eventNotifyURL != "" {
		eventNotifyURL += "/api/strm/events/notify"
	}
	return StrmConfigPayload{
		Enabled:                    cfg.StrmEnabled,
		LocalPath:                  cfg.StrmLocalPath,
		PanPath:                    cfg.StrmPanPath,
		MediaExts:                  cfg.StrmMediaExts,
		DownloadSubtitles:          cfg.StrmDownloadSubtitles,
		DownloadMetadata:           cfg.StrmDownloadMetadata,
		DownloadImages:             cfg.StrmDownloadImages,
		RequestInterval:            cfg.StrmRequestInterval,
		IncrementalIntervalMinutes: cfg.StrmIncrementalIntervalMinutes,
		EventNotifyToken:           cfg.StrmEventNotifyToken,
		EventNotifyURL:             eventNotifyURL,
		InternalBaseURL:            internalBaseURL,
		URLFormat:                  cfg.StrmURLFormat,
		URLEncode:                  false,
		CleanOnPanPathChange:       cfg.StrmCleanOnPanPathChange,
		URLPrefix:                  urlPrefix,
	}
}

func (f *Flowpan) SaveStrmConfig(payload StrmConfigPayload) error {
	internalBaseURL, err := normalizeStrmInternalBaseURL(payload.InternalBaseURL)
	if err != nil {
		return err
	}
	return f.updateConfig(func(cfg *core.Config) {
		cfg.StrmEnabled = payload.Enabled
		cfg.StrmLocalPath = strings.TrimSpace(payload.LocalPath)
		cfg.StrmPanPath = p115.CleanPath(payload.PanPath)
		cfg.StrmMediaExts = strings.TrimSpace(payload.MediaExts)
		if cfg.StrmMediaExts == "" {
			cfg.StrmMediaExts = core.DefaultStrmExts
		}
		cfg.StrmDownloadSubtitles = payload.DownloadSubtitles
		cfg.StrmDownloadMetadata = payload.DownloadMetadata
		cfg.StrmDownloadImages = payload.DownloadImages
		if payload.RequestInterval > 0 {
			cfg.StrmRequestInterval = payload.RequestInterval
		}
		cfg.StrmIncrementalIntervalMinutes = payload.IncrementalIntervalMinutes
		cfg.StrmEventNotifyToken = strings.TrimSpace(payload.EventNotifyToken)
		if internalBaseURL != "" {
			cfg.StrmInternalBaseURL = internalBaseURL
		}
		cfg.StrmURLFormat = strings.TrimSpace(payload.URLFormat)
		cfg.StrmURLEncode = false
		cfg.StrmCleanOnPanPathChange = payload.CleanOnPanPathChange
	})
}

func strmExtSet(raw string) map[string]bool {
	result := map[string]bool{}
	for _, item := range strings.Split(strings.ReplaceAll(raw, "，", ","), ",") {
		ext := strings.Trim(strings.ToLower(strings.TrimSpace(item)), ".")
		if ext != "" {
			result[ext] = true
		}
	}
	return result
}
