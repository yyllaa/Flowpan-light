package vfs

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/mediaformat"
)

// Retain only already requested media blocks. This is an admission limit, never
// a read limit: additional offsets use the ordinary short-lived cache.
const MediaCacheFileLimit int64 = 8 << 20
const maxFileStats = 4096

type CacheCounters struct {
	Reads          uint64 `json:"reads"`
	MemoryHits     uint64 `json:"memory_hits"`
	DiskHits       uint64 `json:"disk_hits"`
	SharedHits     uint64 `json:"shared_hits"`
	Errors         uint64 `json:"errors"`
	ReadBytes      int64  `json:"read_bytes"`
	ReusedBytes    int64  `json:"reused_bytes"`
	CDNRequests    uint64 `json:"cdn_requests"`
	URLResolutions uint64 `json:"url_resolutions"`
	Downloaded     int64  `json:"downloaded_bytes"`
}

type CacheFile struct {
	CacheCounters
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Path          string  `json:"path"`
	Size          int64   `json:"size"`
	CachedBytes   int64   `json:"cached_bytes"`
	RetainedBytes int64   `json:"retained_bytes"`
	Blocks        int     `json:"blocks"`
	Complete      bool    `json:"complete"`
	ReuseRate     float64 `json:"reuse_rate"`
	LastRead      int64   `json:"last_read,omitempty"`
}

type CacheReport struct {
	CacheCounters
	Running       bool        `json:"running"`
	DiskEnabled   bool        `json:"disk_enabled"`
	MediaEnabled  bool        `json:"media_enabled"`
	StartedAt     time.Time   `json:"started_at"`
	UsedBytes     int64       `json:"used_bytes"`
	LimitBytes    int64       `json:"limit_bytes"`
	RetainedBytes int64       `json:"retained_bytes"`
	FileLimit     int64       `json:"file_limit"`
	CachedFiles   int         `json:"cached_files"`
	ReuseRate     float64     `json:"reuse_rate"`
	TotalFiles    int         `json:"total_files"`
	Files         []CacheFile `json:"files"`
}

func mediaFile(name string) bool {
	if mediaformat.IsAudio(name) {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".ts", ".m2ts", ".mts", ".wmv", ".mpg", ".mpeg":
		return true
	}
	return false
}

// Set before publishing the Reader, just like UseDiskCache.
func (r *Reader) SetMediaCacheEnabled(enabled bool) { r.mediaCacheDisabled = !enabled }

func reuseRate(c CacheCounters) float64 {
	if c.ReadBytes == 0 {
		return 0
	}
	return 100 * float64(c.ReusedBytes) / float64(c.ReadBytes)
}

func (r *Reader) noteFile(e core.CloudIndexEntry) {
	r.statsMu.Lock()
	defer r.statsMu.Unlock()
	f := r.fileStats[e.ID]
	if f.ID == 0 && len(r.fileStats) >= maxFileStats {
		var oldest int64
		for id, item := range r.fileStats {
			if oldest == 0 || item.LastRead < r.fileStats[oldest].LastRead {
				oldest = id
			}
		}
		delete(r.fileStats, oldest)
	}
	f.ID, f.Name, f.Path, f.Size, f.LastRead = e.ID, e.Name, e.Path, e.Size, time.Now().UnixMilli()
	r.fileStats[e.ID] = f
}

func (r *Reader) recordRead(e core.CloudIndexEntry, source string, n int64, failed bool) {
	r.statsMu.Lock()
	defer r.statsMu.Unlock()
	f, tracked := r.fileStats[e.ID]
	for _, c := range []*CacheCounters{&r.stats, &f.CacheCounters} {
		c.Reads++
		if failed {
			c.Errors++
			continue
		}
		c.ReadBytes += n
		switch source {
		case "memory":
			c.MemoryHits++
			c.ReusedBytes += n
		case "disk":
			c.DiskHits++
			c.ReusedBytes += n
		case "shared":
			c.SharedHits++
			c.ReusedBytes += n
		}
	}
	if tracked {
		r.fileStats[e.ID] = f
	}
}

func (r *Reader) recordTransfer(id int64, kind string, n int64) {
	r.statsMu.Lock()
	defer r.statsMu.Unlock()
	f := r.fileStats[id]
	f.ID = id
	for _, c := range []*CacheCounters{&r.stats, &f.CacheCounters} {
		switch kind {
		case "resolve":
			c.URLResolutions++
		case "cdn":
			c.CDNRequests++
		case "bytes":
			c.Downloaded += n
		}
	}
	// New per-file rows are admitted by noteFile, keeping this map bounded.
	if _, ok := r.fileStats[id]; ok {
		r.fileStats[id] = f
	}
}

// CacheReport reads only local indexes. lookup supplies current snapshot metadata
// and lets us exclude removed files and old content versions after restart.
func (r *Reader) CacheReport(lookup func(int64) (core.CloudIndexEntry, bool)) CacheReport {
	out := CacheReport{Running: true, DiskEnabled: r.disk != nil, MediaEnabled: r.disk != nil && !r.mediaCacheDisabled, StartedAt: r.statsStarted, FileLimit: MediaCacheFileLimit, Files: []CacheFile{}}
	r.statsMu.Lock()
	out.CacheCounters = r.stats
	rows := make(map[int64]CacheFile, len(r.fileStats))
	for id, f := range r.fileStats {
		rows[id] = f
	}
	r.statsMu.Unlock()
	if r.disk != nil {
		r.disk.mu.Lock()
		out.UsedBytes, out.LimitBytes = r.disk.used, r.disk.limit
		blocks := make(map[string]diskEntry)
		for name, e := range r.disk.entries {
			if strings.HasPrefix(name, r.diskScope+"_") && !e.invalid && (e.retained || time.Since(e.at) < DiskCacheTTL) {
				blocks[name] = e
			}
		}
		r.disk.mu.Unlock()
		metadata := make(map[int64]core.CloudIndexEntry)
		missing := make(map[int64]bool)
		for name, block := range blocks {
			parts := strings.Split(name, "_")
			id, _ := strconv.ParseInt(parts[1], 10, 64)
			e, ok := metadata[id]
			if !ok && !missing[id] {
				e, ok = lookup(id)
				if ok {
					metadata[id] = e
				} else {
					missing[id] = true
				}
			}
			if !ok || block.offset < 0 {
				continue
			}
			key := chunkKey{id: id, offset: block.offset, size: e.Size, sha: e.SHA1, pickcode: e.Pickcode}
			if e.SHA1 == "" {
				key.updated = e.UpdateTime
			}
			current, _ := r.diskIdentity(key)
			if current != name {
				continue
			}
			f := rows[id]
			f.ID, f.Name, f.Path, f.Size = id, e.Name, e.Path, e.Size
			f.CachedBytes += block.size - diskHeaderSize
			f.Blocks++
			if block.retained {
				f.RetainedBytes += block.size - diskHeaderSize
				out.RetainedBytes += block.size - diskHeaderSize
			}
			rows[id] = f
		}
	}
	for id, f := range rows {
		e, ok := lookup(id)
		if !ok {
			continue
		}
		f.Name, f.Path, f.Size = e.Name, e.Path, e.Size
		f.Complete = f.Size > 0 && f.CachedBytes == f.Size
		f.ReuseRate = reuseRate(f.CacheCounters)
		if f.CachedBytes > 0 {
			out.CachedFiles++
		}
		out.Files = append(out.Files, f)
	}
	sort.Slice(out.Files, func(i, j int) bool {
		if out.Files[i].LastRead == out.Files[j].LastRead {
			return out.Files[i].ID < out.Files[j].ID
		}
		return out.Files[i].LastRead > out.Files[j].LastRead
	})
	out.TotalFiles = len(out.Files)
	if len(out.Files) > 100 {
		out.Files = out.Files[:100]
	}
	out.ReuseRate = reuseRate(out.CacheCounters)
	return out
}
