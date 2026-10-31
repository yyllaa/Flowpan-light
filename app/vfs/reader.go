// Package vfs implements a metadata-backed filesystem with opt-in writes. It does not
// depend on STRM output, /d/ redirects, Emby routing or media probes.
package vfs

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"flowpan/app/core"
)

const UserAgent = "Flowpan-FUSE/1.0"

type Backend interface {
	Root() core.CloudIndexEntry
	Get(int64) (core.CloudIndexEntry, bool)
	Lookup(int64, string) (core.CloudIndexEntry, bool)
	List(int64) []core.CloudIndexEntry
	Read(context.Context, int64, []byte, int64) (int, error)
}

// WritableBackend is optional; mounts remain read-only unless explicitly enabled.
// File writes are create-once: existing content is never implicitly replaced.
type WritableBackend interface {
	Backend
	Writable() bool
	StageFile(context.Context, int64, string) (core.CloudIndexEntry, error)
	ResizeStage(int64, int64)
	CommitFile(context.Context, int64, string) error
	CopyFile(context.Context, int64, int64) error
	MakeDir(context.Context, int64, string) (core.CloudIndexEntry, error)
	RenameEntry(context.Context, int64, int64, string) error
	RemoveEntry(context.Context, int64, bool) error
}

type chunkKey struct {
	id, offset, size int64
	sha, pickcode    string
	generation       uint64
	updated          int64
	media            bool
}
type chunkRun struct {
	ctx            context.Context
	cancel         context.CancelFunc
	waiters        int
	done           chan struct{}
	data           []byte
	err            error
	diskGeneration uint64
	fromDisk       bool
}

type Reader struct {
	client               *http.Client
	resolve              func(context.Context, string, bool) (string, error)
	chunkBytes, capacity int64
	mu                   sync.Mutex
	memory               *memoryCache
	owner                uint64
	disk                 *diskCache
	diskScope            string
	runs                 map[chunkKey]*chunkRun
	generation           map[int64]uint64
	sem                  chan struct{}
	ctx                  context.Context
	cancel               context.CancelFunc
	guard                func() error
	changed              chan struct{}
	retryAfter           time.Time
	statsMu              sync.Mutex
	stats                CacheCounters
	fileStats            map[int64]CacheFile
	statsStarted         time.Time
	mediaCacheDisabled   bool
}

func NewReader(client *http.Client, resolve func(context.Context, string, bool) (string, error), chunkBytes, capacity int64, guards ...func() error) *Reader {
	ctx, cancel := context.WithCancel(context.Background())
	var guard func() error
	if len(guards) > 0 {
		guard = guards[0]
	}
	startMemoryCleaner()
	return &Reader{statsStarted: time.Now(), fileStats: make(map[int64]CacheFile), changed: make(chan struct{}), ctx: ctx, cancel: cancel, guard: guard, client: client, resolve: resolve, chunkBytes: chunkBytes, capacity: capacity, memory: processMemory, owner: readerSequence.Add(1), runs: map[chunkKey]*chunkRun{}, generation: map[int64]uint64{}, sem: make(chan struct{}, 2)}
}

func (r *Reader) Invalidate(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation[id]++
	r.memory.invalidate(r.owner, id, false)
	if r.disk != nil {
		_, inode := r.diskIdentity(chunkKey{id: id})
		r.disk.invalidate(inode)
	}
}

func (r *Reader) Read(ctx context.Context, entry core.CloudIndexEntry, dest []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.guard != nil {
		if err := r.guard(); err != nil {
			return 0, err
		}
	}
	if offset < 0 {
		return 0, fmt.Errorf("negative read offset")
	}
	if offset >= entry.Size || len(dest) == 0 {
		return 0, nil
	}
	if entry.Pickcode == "" {
		return 0, fmt.Errorf("file has no pickcode")
	}
	want := int64(len(dest))
	if want > entry.Size-offset {
		want = entry.Size - offset
	}
	r.noteFile(entry)
	n := 0
	for int64(n) < want {
		start := (offset + int64(n)) / r.chunkBytes * r.chunkBytes
		r.mu.Lock()
		gen := r.generation[entry.ID]
		r.mu.Unlock()
		key := chunkKey{id: entry.ID, offset: start, size: entry.Size, sha: entry.SHA1, pickcode: entry.Pickcode, generation: gen, media: mediaFile(entry.Name) && !r.mediaCacheDisabled}
		if entry.SHA1 == "" {
			key.updated = entry.UpdateTime
		}
		data, source, err := r.load(ctx, key)
		if err != nil {
			r.recordRead(entry, source, 0, true)
			return n, err
		}
		if r.guard != nil {
			if err := r.guard(); err != nil {
				return n, err
			}
		}
		within := offset + int64(n) - start
		take := int64(len(data)) - within
		if take > want-int64(n) {
			take = want - int64(n)
		}
		if take <= 0 {
			return n, io.ErrUnexpectedEOF
		}
		r.recordRead(entry, source, take, false)
		n += copy(dest[n:], data[within:within+take])
	}
	return n, nil
}

const maxPendingChunks = 32

func (r *Reader) load(ctx context.Context, key chunkKey) ([]byte, string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		if err := r.ctx.Err(); err != nil {
			return nil, "", err
		}
		r.mu.Lock()
		if data := r.memory.get(memoryKey{r.owner, key}); data != nil {
			if r.disk != nil {
				name, _ := r.diskIdentity(key)
				r.disk.touch(name)
			}
			r.mu.Unlock()
			return data, "memory", nil
		}
		run := r.runs[key]
		shared := run != nil
		if run == nil {
			if len(r.runs) >= maxPendingChunks {
				changed := r.changed
				r.mu.Unlock()
				select {
				case <-ctx.Done():
					return nil, "", ctx.Err()
				case <-r.ctx.Done():
					return nil, "", r.ctx.Err()
				case <-changed:
					continue
				}
			}
			shared, cancel := context.WithCancel(r.ctx)
			run = &chunkRun{done: make(chan struct{}), ctx: shared, cancel: cancel}
			if r.disk != nil {
				_, inode := r.diskIdentity(key)
				run.diskGeneration = r.disk.generation(inode)
			}
			r.runs[key] = run
			go r.fetch(key, run)
		}
		run.waiters++
		r.mu.Unlock()
		defer r.releaseWaiter(key, run)
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-run.done:
			source := "remote"
			if shared {
				source = "shared"
			} else if run.fromDisk {
				source = "disk"
			}
			return run.data, source, run.err
		}
	}
}

func (r *Reader) releaseWaiter(key chunkKey, run *chunkRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run.waiters--
	if run.waiters == 0 && r.runs[key] == run {
		delete(r.runs, key)
		run.cancel()
		r.signalChangeLocked()
	}
}
func (r *Reader) signalChangeLocked() { close(r.changed); r.changed = make(chan struct{}) }

// Wait outside the two HTTP slots. A shared failure cooldown prevents freeing
// a slot during backoff from turning a disconnected reader into a request burst.
func (r *Reader) acquireAttempt(ctx context.Context) error {
	for {
		r.mu.Lock()
		delay := time.Until(r.retryAfter)
		r.mu.Unlock()
		if delay > 0 {
			if err := waitNetworkRetry(ctx, delay); err != nil {
				return err
			}
		}
		select {
		case r.sem <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		r.mu.Lock()
		blocked := time.Now().Before(r.retryAfter)
		r.mu.Unlock()
		if !blocked {
			return nil
		}
		<-r.sem
	}
}

// Close cancels bounded recovery after unmount, without tying shared reads to
// any one kernel caller's cancellation.
func (r *Reader) Close() {
	r.cancel()
	r.mu.Lock()
	r.memory.invalidate(r.owner, 0, true)
	r.mu.Unlock()
}

func (r *Reader) fetch(key chunkKey, run *chunkRun) {
	ctx, cancel := context.WithTimeout(run.ctx, 45*time.Second*(NetworkRetries+1)+NetworkRetryInterval*NetworkRetries)
	defer cancel()
	// Content lookup precedes URL resolution. Expired URLs do not expire bytes.
	if r.disk != nil && ctx.Err() == nil {
		name, inode := r.diskIdentity(key)
		expected := r.chunkBytes
		if expected > key.size-key.offset {
			expected = key.size - key.offset
		}
		if data := r.disk.get(name, inode, run.diskGeneration, expected); data != nil {
			run.data, run.fromDisk = data, true
			r.finish(key, run)
			return
		}
	}
	// Share one retry budget for both URL resolution and the chunk's Range GET.
	// A transient CDN failure reuses its URL; only a 401/403 refreshes it once.
	raw, refreshed := "", false
	run.err = RetryNetwork(ctx, func() (attemptErr error) {
		if err := r.acquireAttempt(ctx); err != nil {
			return err
		}
		defer func() {
			if transientNetworkError(attemptErr) && ctx.Err() == nil {
				r.mu.Lock()
				r.retryAfter = time.Now().Add(NetworkRetryInterval)
				r.mu.Unlock()
			}
			<-r.sem
		}()
		if r.guard != nil {
			if err := r.guard(); err != nil {
				return err
			}
		}
		attemptCtx, stop := context.WithTimeout(ctx, 45*time.Second)
		defer stop()
		for {
			if raw == "" {
				var err error
				r.recordTransfer(key.id, "resolve", 0)
				raw, err = r.resolve(attemptCtx, key.pickcode, refreshed)
				if err != nil {
					raw = ""
					return err
				}
			}
			end := key.offset + r.chunkBytes - 1
			if end >= key.size {
				end = key.size - 1
			}
			req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, raw, nil)
			if err != nil {
				return err
			}
			req.Header.Set("User-Agent", UserAgent)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", key.offset, end))
			req.Header.Set("Accept-Encoding", "identity")
			r.recordTransfer(key.id, "cdn", 0)
			resp, err := r.client.Do(req)
			if err != nil {
				return err
			}
			if (resp.StatusCode == 401 || resp.StatusCode == 403) && !refreshed {
				resp.Body.Close()
				raw, refreshed = "", true
				continue
			}
			expected := end - key.offset + 1
			valid := false
			if resp.StatusCode == http.StatusPartialContent {
				var start, stop, total int64
				_, err = fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &stop, &total)
				valid = err == nil && start == key.offset && stop == end && total == key.size
			} else if resp.StatusCode == http.StatusOK {
				valid = key.offset == 0 && expected == key.size
			}
			if !valid {
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
					return networkHTTPError(resp.StatusCode)
				}
				return fmt.Errorf("invalid range response status=%d", resp.StatusCode)
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, expected+1))
			resp.Body.Close()
			if err != nil {
				return err
			}
			if int64(len(data)) != expected {
				return io.ErrUnexpectedEOF
			}
			r.recordTransfer(key.id, "bytes", int64(len(data)))
			run.data = data
			return nil
		}
	})
	r.finish(key, run)
}

func (r *Reader) finish(key chunkKey, run *chunkRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run.err == nil && run.ctx.Err() == nil && r.runs[key] == run && r.generation[key.id] == key.generation {
		r.memory.put(memoryKey{r.owner, key}, run.data, r.capacity)
		if r.disk != nil && !run.fromDisk {
			name, inode := r.diskIdentity(key)
			r.disk.enqueue(diskJob{name: name, inode: inode, generation: run.diskGeneration, data: run.data, at: time.Now(), retain: key.media, offset: key.offset})
		}
	}
	if r.runs[key] == run {
		delete(r.runs, key)
		r.signalChangeLocked()
	}
	run.cancel()
	close(run.done)
}
