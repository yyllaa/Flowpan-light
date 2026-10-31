package server

import (
	"context"
	"sync"
	"time"
)

type dirCacheEntry[T any] struct {
	data    T
	expires time.Time
}

type dirCacheCall[T any] struct {
	done chan struct{}
	data T
	err  error
}

type dirCache[T any] struct {
	mu       sync.Mutex
	items    map[string]dirCacheEntry[T]
	inflight map[string]*dirCacheCall[T]
}

func newDirCache[T any]() *dirCache[T] {
	return &dirCache[T]{
		items:    map[string]dirCacheEntry[T]{},
		inflight: map[string]*dirCacheCall[T]{},
	}
}

func (c *dirCache[T]) load(ctx context.Context, key string, refresh bool, ttl time.Duration, clone func(T) T, fetch func(context.Context) (T, error)) (T, error) {
	now := time.Now()
	c.mu.Lock()
	if !refresh {
		if entry, ok := c.items[key]; ok && now.Before(entry.expires) {
			data := clone(entry.data)
			c.mu.Unlock()
			return data, nil
		}
	}
	if call := c.inflight[key]; call != nil {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		case <-call.done:
			if call.err != nil {
				var zero T
				return zero, call.err
			}
			return clone(call.data), nil
		}
	}
	call := &dirCacheCall[T]{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	data, err := fetch(ctx)

	c.mu.Lock()
	call.data = clone(data)
	call.err = err
	delete(c.inflight, key)
	if err == nil {
		c.items[key] = dirCacheEntry[T]{
			data:    clone(data),
			expires: time.Now().Add(ttl),
		}
	}
	close(call.done)
	c.mu.Unlock()
	return data, err
}

func (c *dirCache[T]) clear() {
	c.mu.Lock()
	c.items = map[string]dirCacheEntry[T]{}
	c.mu.Unlock()
}
