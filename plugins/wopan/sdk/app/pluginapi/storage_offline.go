package pluginapi

// StorageOfflineRequest describes a resource saved through a provider's
// cloud-collection or offline-download API.
type StorageOfflineRequest struct {
	URL           string `json:"url,omitempty"`
	TaskID        string `json:"task_id,omitempty"`
	TorrentFileID string `json:"torrent_file_id,omitempty"`
	FileIndexes   []int  `json:"file_indexes,omitempty"`
}

type StorageOfflineFile struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Size  int64  `json:"size,omitempty"`
}

type StorageOfflineInfo struct {
	ResType string               `json:"res_type,omitempty"`
	Name    string               `json:"name,omitempty"`
	Count   int                  `json:"count,omitempty"`
	Files   []StorageOfflineFile `json:"files,omitempty"`
}

type StorageOfflineReceipt struct {
	TaskID  string `json:"task_id,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Message string `json:"message,omitempty"`
	Name    string `json:"name,omitempty"`
}

// StorageOfflineQuota reports the number of remaining cloud-add tasks when a
// provider exposes that information.
type StorageOfflineQuota struct {
	RemainingTimes int `json:"remaining_times"`
}
