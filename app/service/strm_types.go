package service

import "flowpan/app/core"

type StrmConfigPayload struct {
	Enabled                    bool    `json:"enabled"`
	LocalPath                  string  `json:"local_path"`
	PanPath                    string  `json:"pan_path"`
	MediaExts                  string  `json:"media_exts"`
	DownloadSubtitles          bool    `json:"download_subtitles"`
	DownloadMetadata           bool    `json:"download_metadata"`
	DownloadImages             bool    `json:"download_images"`
	RequestInterval            float64 `json:"request_interval"`
	IncrementalIntervalMinutes int     `json:"incremental_interval_minutes"`
	EventNotifyToken           string  `json:"event_notify_token"`
	EventNotifyURL             string  `json:"event_notify_url,omitempty"`
	InternalBaseURL            string  `json:"internal_base_url"`
	URLFormat                  string  `json:"url_format"`
	URLEncode                  bool    `json:"url_encode"`
	CleanOnPanPathChange       bool    `json:"clean_on_pan_path_change"`
	URLPrefix                  string  `json:"url_prefix"`
}

type StrmGenerateResult struct {
	Total          int                  `json:"total"`
	Generated      int                  `json:"generated"`
	Reused         int                  `json:"reused"`
	Downloaded     int                  `json:"downloaded"`
	DownloadReused int                  `json:"download_reused"`
	Skipped        int                  `json:"skipped"`
	Failed         int                  `json:"failed"`
	Removed        int                  `json:"removed"`
	Partial        bool                 `json:"partial,omitempty"`
	Details        []StrmGenerateDetail `json:"details,omitempty"`
}

type StrmGenerateDetail struct {
	Status     string `json:"status"`
	Path       string `json:"path"`
	OutputPath string `json:"output_path,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type IncrementalSyncResult struct {
	Initialized    bool                 `json:"initialized"`
	Events         int                  `json:"events"`
	MergedEvents   int                  `json:"merged_events,omitempty"`
	Directories    int                  `json:"directories"`
	Generated      int                  `json:"generated"`
	Reused         int                  `json:"reused"`
	Downloaded     int                  `json:"downloaded"`
	DownloadReused int                  `json:"download_reused"`
	Removed        int                  `json:"removed"`
	Failed         int                  `json:"failed"`
	Details        []StrmGenerateDetail `json:"details,omitempty"`
	directoryCache map[string]incrementalDirectoryCacheEntry
}

type incrementalDirectoryCacheEntry struct {
	failed    bool
	recursive bool
}

type strmManifest struct {
	PanPath string            `json:"pan_path"`
	Files   []string          `json:"files"`
	Dirs    []strmManifestDir `json:"dirs,omitempty"`
}

type strmManifestDir struct {
	Path      string `json:"path"`
	ID        string `json:"id"`
	UpdatedAt string `json:"updated_at"`
	Signature string `json:"signature,omitempty"`
}

type managedOutputPlan struct {
	Mode string
	Path string
}

type pendingIncrementalEvent struct {
	Event    core.CloudIndexEvent
	EventIDs []int64
}

type parentBurst struct {
	ParentID int64
	EventIDs []int64
}

var subtitleExts = map[string]bool{
	".srt":  true,
	".ass":  true,
	".ssa":  true,
	".sub":  true,
	".idx":  true,
	".sup":  true,
	".vtt":  true,
	".lrc":  true,
	".smi":  true,
	".sami": true,
	".ttml": true,
	".dfxp": true,
	".stl":  true,
	".scc":  true,
	".mcc":  true,
	".cap":  true,
	".sbv":  true,
	".usf":  true,
	".rt":   true,
	".aqt":  true,
	".jss":  true,
	".mpl":  true,
	".mpl2": true,
	".pjs":  true,
	".psb":  true,
	".mks":  true,
}

var metadataExts = map[string]bool{
	".nfo":  true,
	".xml":  true,
	".json": true,
	".txt":  true,
}

var imageExts = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".webp": true,
	".gif":  true,
	".bmp":  true,
	".tif":  true,
	".tiff": true,
	".avif": true,
	".heic": true,
	".heif": true,
}

var sidecarExts = func() map[string]bool {
	all := map[string]bool{}
	for ext := range subtitleExts {
		all[ext] = true
	}
	for ext := range metadataExts {
		all[ext] = true
	}
	for ext := range imageExts {
		all[ext] = true
	}
	return all
}()

var incrementalCreateTypes = map[int]bool{1: true, 2: true, 14: true, 17: true, 18: true, 23: true}
var incrementalMoveTypes = map[int]bool{5: true, 6: true}
var incrementalRenameTypes = map[int]bool{20: true, 24: true}

const (
	incrementalRootBurstThreshold = 100
	incrementalDirBurstThreshold  = 5
)
