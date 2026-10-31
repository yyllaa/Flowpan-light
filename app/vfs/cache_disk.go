package vfs

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DiskCacheTTL = 15 * time.Minute
const DefaultDiskCacheBytes int64 = 8 << 30
const diskReserveBytes uint64 = 2 << 30
const diskHeaderSize = 48
const maxDiskEntries = 16384
const diskMagic = "FPCACHE1"

type diskEntry struct {
	size      int64
	at        time.Time
	persisted time.Time
	invalid   bool
	filename  string
	retained  bool
	offset    int64
	version   uint64
}
type diskJob struct {
	name, inode string
	generation  uint64
	data        []byte
	at          time.Time
	retain      bool
	offset      int64
}
type diskCache struct {
	mu                     sync.Mutex
	writeMu                sync.Mutex
	nextEntry              uint64
	dir                    string
	limit, used            int64
	entries                map[string]diskEntry
	generations            map[string]uint64
	serial, baseGeneration uint64
	queue                  chan diskJob
	stop                   chan struct{}
	done                   chan struct{}
	space                  func(string, uint64) bool
}

var diskCaches = struct {
	sync.Mutex
	stores map[string]*diskCache
}{stores: make(map[string]*diskCache)}

// UseDiskCache is called before the Reader is published. The root is shared by
// mounts in one config home; scope includes stable account identity and exact UA.
// URLs and credentials are never part of a disk record.
func (r *Reader) UseDiskCache(root, scope string, limit int64) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	diskCaches.Lock()
	defer diskCaches.Unlock()
	d := diskCaches.stores[root]
	if d == nil {
		d, err = newDiskCache(root, limit)
		if err != nil {
			return err
		}
		diskCaches.stores[root] = d
	} else {
		d.mu.Lock()
		if limit < d.limit {
			d.limit = limit
			d.pruneLocked(time.Now(), 0)
		}
		d.mu.Unlock()
	}
	sum := sha256.Sum256([]byte(scope))
	r.disk, r.diskScope = d, hex.EncodeToString(sum[:])
	return nil
}

func newDiskCache(dir string, limit int64) (*diskCache, error) {
	if limit <= diskHeaderSize {
		return nil, fmt.Errorf("disk cache capacity too small")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	d := &diskCache{dir: dir, limit: limit, entries: make(map[string]diskEntry), generations: make(map[string]uint64), queue: make(chan diskJob, 8), stop: make(chan struct{}), done: make(chan struct{}), space: cacheDiskHasSpace}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, file := range files {
		if !file.Type().IsRegular() {
			continue
		}
		info, err := file.Info()
		if err != nil {
			continue
		}
		if strings.HasPrefix(file.Name(), ".flowpan-cache-") {
			if now.Sub(info.ModTime()) >= DiskCacheTTL {
				_ = os.Remove(filepath.Join(dir, file.Name()))
			}
			continue
		}
		if !validDiskName(file.Name()) {
			continue
		}
		name, offset, retained := decodeDiskName(file.Name())
		if previous, exists := d.entries[name]; exists {
			if previous.retained || !retained {
				_ = os.Remove(filepath.Join(dir, file.Name()))
				continue
			}
			if !d.removeLocked(name) {
				continue
			}
		}
		d.nextEntry++
		d.entries[name] = diskEntry{size: info.Size(), at: info.ModTime(), persisted: info.ModTime(), filename: file.Name(), retained: retained, offset: offset, version: d.nextEntry}
		d.used += info.Size()
	}
	d.pruneLocked(now, 0)
	go d.run()
	return d, nil
}

func decodeDiskName(name string) (string, int64, bool) {
	retained := strings.HasSuffix(name, ".keep")
	if retained {
		parts := strings.Split(strings.TrimSuffix(name, ".keep"), "_")
		if len(parts) != 4 {
			return "", -1, false
		}
		offset, err := strconv.ParseInt(parts[3], 10, 64)
		if err != nil || offset < 0 {
			return "", -1, false
		}
		return strings.Join(parts[:3], "_") + ".chunk", offset, true
	}
	return name, -1, false
}

func validDiskName(name string) bool {
	canonical, _, _ := decodeDiskName(name)
	if !strings.HasSuffix(canonical, ".chunk") {
		return false
	}
	p := strings.Split(strings.TrimSuffix(canonical, ".chunk"), "_")
	if len(p) != 3 || len(p[0]) != 64 || len(p[2]) != 64 {
		return false
	}
	if _, err := hex.DecodeString(p[0] + p[2]); err != nil {
		return false
	}
	id, err := strconv.ParseInt(p[1], 10, 64)
	return err == nil && id > 0
}

func (r *Reader) diskIdentity(key chunkKey) (string, string) {
	// No URL/session generation: refreshed signatures do not change content.
	// Include block geometry and mtime when SHA1 is absent, including after restart.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%d\x00%d\x00%s\x00%s\x00%d", key.offset, key.size, r.chunkBytes, key.sha, key.pickcode, key.updated)))
	inode := r.diskScope + "_" + strconv.FormatInt(key.id, 10) + "_"
	return inode + hex.EncodeToString(sum[:]) + ".chunk", inode
}

func (d *diskCache) generation(inode string) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.generationLocked(inode)
}

func (d *diskCache) generationLocked(inode string) uint64 {
	if gen, ok := d.generations[inode]; ok {
		return gen
	}
	return d.baseGeneration
}

func (d *diskCache) removeLocked(name string) bool {
	e, ok := d.entries[name]
	if !ok {
		return true
	}
	if err := os.Remove(filepath.Join(d.dir, e.filename)); err != nil && !os.IsNotExist(err) {
		e.invalid = true
		d.entries[name] = e
		return false
	}
	delete(d.entries, name)
	d.used -= e.size
	return true
}

func (d *diskCache) pruneLocked(now time.Time, incoming int64) bool {
	for name, e := range d.entries {
		if e.invalid || (!e.retained && now.Sub(e.at) >= DiskCacheTTL) || e.size <= diskHeaderSize || e.size > (8<<20)+diskHeaderSize {
			d.removeLocked(name)
		}
	}
	for d.used+incoming > d.limit || len(d.entries) > maxDiskEntries || (incoming > 0 && len(d.entries) >= maxDiskEntries) {
		var oldest string
		var at time.Time
		retained := true
		for name, e := range d.entries {
			if oldest == "" || (retained && !e.retained) || (retained == e.retained && e.at.Before(at)) {
				retained = e.retained
				oldest, at = name, e.at
			}
		}
		if oldest == "" || !d.removeLocked(oldest) {
			return false
		}
	}
	return true
}

func (d *diskCache) touch(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e, ok := d.entries[name]; ok {
		if !e.retained && time.Since(e.at) >= DiskCacheTTL {
			d.removeLocked(name)
			return
		}
		d.touchLocked(name, e)
	}
}

func (d *diskCache) touchLocked(name string, e diskEntry) {
	e.at = time.Now()
	d.entries[name] = e
}

func (d *diskCache) get(name, inode string, generation uint64, expected int64) []byte {
	d.mu.Lock()
	e, ok := d.entries[name]
	if !ok || e.invalid || d.generationLocked(inode) != generation {
		d.mu.Unlock()
		return nil
	}
	if (!e.retained && time.Since(e.at) >= DiskCacheTTL) || e.size != expected+diskHeaderSize {
		d.removeLocked(name)
		d.mu.Unlock()
		return nil
	}
	// Open before releasing the index lock. Payload IO and SHA256 verification do
	// not hold it; writes to unrelated files cannot stall every cache reader.
	f, err := os.Open(filepath.Join(d.dir, e.filename))
	d.mu.Unlock()
	var raw []byte
	if err == nil {
		info, statErr := f.Stat()
		if statErr == nil && info.Mode().IsRegular() && info.Size() == expected+diskHeaderSize {
			raw, err = io.ReadAll(io.LimitReader(f, expected+diskHeaderSize+1))
		}
		_ = f.Close()
	}
	valid := err == nil && int64(len(raw)) == expected+diskHeaderSize
	if valid {
		sum := sha256.Sum256(raw[diskHeaderSize:])
		valid = string(raw[:8]) == diskMagic && binary.BigEndian.Uint64(raw[8:16]) == uint64(expected) && bytes.Equal(sum[:], raw[16:diskHeaderSize])
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	current, ok := d.entries[name]
	if !ok || current.invalid || current.version != e.version || d.generationLocked(inode) != generation {
		return nil
	}
	if !valid {
		d.removeLocked(name)
		return nil
	}
	d.touchLocked(name, current)
	return raw[diskHeaderSize:]
}

// Coalesce timestamp writes on the local worker instead of each FUSE read.
func (d *diskCache) persistTouches() {
	d.mu.Lock()
	pending := make(map[string]diskEntry)
	for name, e := range d.entries {
		if !e.invalid && e.at.Sub(e.persisted) >= 30*time.Second {
			pending[name] = e
		}
	}
	d.mu.Unlock()
	for name, e := range pending {
		if os.Chtimes(filepath.Join(d.dir, e.filename), e.at, e.at) != nil {
			continue
		}
		d.mu.Lock()
		current, ok := d.entries[name]
		if ok && current.version == e.version {
			current.persisted = e.at
			d.entries[name] = current
		}
		d.mu.Unlock()
	}
}

func (d *diskCache) invalidate(inode string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.serial++
	if len(d.generations) >= maxDiskEntries {
		// Bound invalidation metadata too. Detach all older pending jobs on reset;
		// never recycle a generation that could admit an old queued write.
		d.baseGeneration = d.serial
		clear(d.generations)
	}
	d.generations[inode] = d.serial
	for name := range d.entries {
		if strings.HasPrefix(name, inode) {
			d.removeLocked(name)
		}
	}
}

func (d *diskCache) enqueue(job diskJob) {
	// Bounded write-through: a slow/full disk must not accumulate video in RAM.
	select {
	case d.queue <- job:
	default:
	}
}

func (d *diskCache) write(job diskJob) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	n := int64(len(job.data)) + diskHeaderSize
	d.mu.Lock()
	if time.Since(job.at) >= DiskCacheTTL || d.generationLocked(job.inode) != job.generation || n > d.limit {
		d.mu.Unlock()
		return
	}
	if _, exists := d.entries[job.name]; exists {
		d.mu.Unlock()
		return
	}
	retained := job.retain
	if retained {
		var kept int64
		for name, e := range d.entries {
			if e.retained && strings.HasPrefix(name, job.inode) {
				kept += e.size - diskHeaderSize
			}
		}
		retained = kept+int64(len(job.data)) <= MediaCacheFileLimit
	}
	space := d.space
	d.mu.Unlock()
	if !space(d.dir, diskReserveBytes+uint64(n)) {
		return
	}
	// Write the payload without holding the shared cache index lock.
	f, err := os.CreateTemp(d.dir, ".flowpan-cache-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	header := make([]byte, diskHeaderSize)
	copy(header, diskMagic)
	binary.BigEndian.PutUint64(header[8:16], uint64(len(job.data)))
	sum := sha256.Sum256(job.data)
	copy(header[16:], sum[:])
	_, err = f.Write(header)
	if err == nil {
		_, err = f.Write(job.data)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return
	}
	if err = os.Chtimes(f.Name(), job.at, job.at); err != nil {
		return
	}
	filename := job.name
	if retained {
		filename = strings.TrimSuffix(job.name, ".chunk") + "_" + strconv.FormatInt(job.offset, 10) + ".keep"
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Invalidations during disk IO must prevent an old queued write from returning.
	if d.generationLocked(job.inode) != job.generation {
		return
	}
	if _, exists := d.entries[job.name]; exists {
		return
	}
	if !d.pruneLocked(time.Now(), n) {
		return
	}
	if err = os.Rename(f.Name(), filepath.Join(d.dir, filename)); err != nil {
		return
	}
	d.nextEntry++
	d.entries[job.name] = diskEntry{size: n, at: job.at, persisted: job.at, filename: filename, retained: retained, offset: job.offset, version: d.nextEntry}
	d.used += n
}

func (d *diskCache) run() {
	defer close(d.done)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-d.stop:
			return
		case job := <-d.queue:
			d.write(job)
		case now := <-ticker.C:
			d.persistTouches()
			d.mu.Lock()
			d.pruneLocked(now, 0)
			d.mu.Unlock()
		}
	}
}
