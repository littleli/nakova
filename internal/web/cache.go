package web

import (
	"bytes"
	"container/list"
	"context"
	"encoding/gob"
	"errors"
	"sync"
)

const DefaultCacheBytes int64 = 16 << 20
const DefaultCacheEntries = 256
const maxCacheEntryBytes = 1 << 20
const cacheEntryOverhead = 256

type cacheEntry struct {
	key  string
	data []byte
	cost int64
}
type cacheFlight struct {
	done chan struct{}
	data []byte
	err  error
}
type cacheStats struct {
	Bytes                                           int64
	Entries, Flights                                int
	Hits, Misses, Waits, Loads, Evictions, Rejected uint64
}

// resultCache owns only immutable encoded bytes. It has no goroutines, native
// handles, templates, cookies, file descriptors or configuration-global state.
type resultCache struct {
	mu                               sync.Mutex
	maxBytes                         int64
	maxEntries, maxEntry, maxFlights int
	used                             int64
	lru                              list.List
	entries                          map[string]*list.Element
	flights                          map[string]*cacheFlight
	stats                            cacheStats
}

func newResultCache(bytes int64, entries, flights int) *resultCache {
	if bytes <= 0 || entries <= 0 {
		return nil
	}
	return &resultCache{maxBytes: bytes, maxEntries: entries, maxEntry: int(min(int64(maxCacheEntryBytes), bytes/4)), maxFlights: flights, entries: make(map[string]*list.Element), flights: make(map[string]*cacheFlight)}
}
func (c *resultCache) snapshot() cacheStats {
	if c == nil {
		return cacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats
	s.Bytes = c.used
	s.Entries = len(c.entries)
	s.Flights = len(c.flights)
	return s
}

// A waiting client's cancellation never cancels the synchronous owner. If that
// owner's context expires, live waiters may take ownership and retry. Work
// always retains the requesting handler's admission slot until it returns.
func (c *resultCache) load(ctx context.Context, key string, loader func() ([]byte, error)) ([]byte, error) {
	if c == nil {
		return loader()
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		if e := c.entries[key]; e != nil {
			c.lru.MoveToFront(e)
			c.stats.Hits++
			data := e.Value.(*cacheEntry).data
			c.mu.Unlock()
			return data, nil
		}
		c.stats.Misses++
		if f := c.flights[key]; f != nil {
			c.stats.Waits++
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-f.done:
			}
			if (errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded)) && ctx.Err() == nil {
				continue
			}
			return f.data, f.err
		}
		if len(key)+cacheEntryOverhead > c.maxEntry || len(c.flights) >= c.maxFlights {
			c.stats.Rejected++
			c.mu.Unlock()
			return loader()
		}
		f := &cacheFlight{done: make(chan struct{})}
		c.flights[key] = f
		c.stats.Loads++
		c.mu.Unlock()
		return c.produce(ctx, key, f, loader)
	}
}

func (c *resultCache) produce(ctx context.Context, key string, f *cacheFlight, loader func() ([]byte, error)) (data []byte, err error) {
	finished := false
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !finished {
			err = errors.New("cache loader panicked")
		}
		if err == nil {
			err = ctx.Err()
		}
		cost := int64(len(key) + len(data) + cacheEntryOverhead)
		if err == nil && len(data) > 0 && cost <= int64(c.maxEntry) && cost <= c.maxBytes {
			// Compact the backing allocation; retained bytes cannot alias a
			// producer buffer, oversized object string or native memory.
			owned := make([]byte, len(data))
			copy(owned, data)
			data = owned
			for c.used+cost > c.maxBytes || len(c.entries) >= c.maxEntries {
				c.evict()
			}
			entry := &cacheEntry{key, owned, cost}
			c.entries[key] = c.lru.PushFront(entry)
			c.used += cost
		} else if err == nil {
			c.stats.Rejected++
		}
		if err != nil {
			data = nil
		}
		f.data, f.err = data, err
		delete(c.flights, key)
		close(f.done)
	}()
	data, err = loader()
	finished = true
	return
}
func (c *resultCache) evict() {
	e := c.lru.Back()
	if e == nil {
		return
	}
	entry := e.Value.(*cacheEntry)
	delete(c.entries, entry.key)
	c.used -= entry.cost
	c.lru.Remove(e)
	c.stats.Evictions++
}

var errCacheTooLarge = errors.New("cache entry too large")

type cacheBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cacheBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errCacheTooLarge
	}
	return b.Buffer.Write(p)
}

// Each hit decodes into request-owned values. Callers may sort or alter slices
// without poisoning a future response. Only complete successes are retained.
func memoized[T any](ctx context.Context, c *resultCache, key string, loader func() (T, error)) (T, error) {
	if c == nil {
		return loader()
	}
	var fresh T
	owner := false
	data, err := c.load(ctx, key, func() ([]byte, error) {
		owner = true
		var err error
		fresh, err = loader()
		if err != nil {
			return nil, err
		}
		buffer := &cacheBuffer{limit: c.maxEntry - len(key) - cacheEntryOverhead}
		err = gob.NewEncoder(buffer).Encode(fresh)
		if errors.Is(err, errCacheTooLarge) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return buffer.Bytes(), nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	if owner {
		return fresh, ctx.Err()
	}
	if data == nil {
		return loader()
	} // Oversized results use the normal path.
	var result T
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&result); err != nil {
		return result, err
	}
	return result, ctx.Err()
}
