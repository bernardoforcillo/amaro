package cache

import (
	"sync"
	"time"
)

// Cache is the storage contract shared by the cache and sessions addons.
//
// Get returns the value stored under key and true, or nil and false when the
// key is absent or its entry has expired. Set stores value under key,
// replacing any previous entry; a ttl of zero or less means the entry never
// expires. Delete removes key if present. Flush removes every entry.
//
// Implementations must be safe for concurrent use by multiple goroutines,
// since middleware calls them from concurrent requests. Values are stored as
// given: an in-process implementation keeps references, so callers that
// mutate a stored map or slice afterwards mutate the cached value too.
type Cache interface {
	Get(key string) (interface{}, bool)
	Set(key string, value interface{}, ttl time.Duration)
	Delete(key string)
	Flush()
}

// item represents a cached value with an expiration.
type item struct {
	value      interface{}
	expiration int64
}

func (i item) isExpired() bool {
	if i.expiration == 0 {
		return false
	}
	return time.Now().UnixNano() > i.expiration
}

// MemoryCache is an in-process implementation of [Cache] backed by a
// sync.Map. Get, Set and Delete are safe for concurrent use. Entries live in
// the process's memory only: they are lost on restart and not shared between
// replicas, and there is no size limit or eviction policy other than TTL
// expiry.
//
// Expired entries are removed lazily when Get finds them, and by a background
// sweep every five minutes. Create a MemoryCache with [NewMemoryCache] and
// stop the sweep with [MemoryCache.Close] when the cache is no longer needed;
// the zero value works for Get, Set, Delete and Flush but has no background
// sweep.
type MemoryCache struct {
	items sync.Map

	stop      chan struct{} // closed by Close; nil for the zero value
	done      chan struct{} // closed when the cleanup goroutine exits
	closeOnce sync.Once
}

// NewMemoryCache returns an empty [MemoryCache] and starts its background
// goroutine, which deletes expired entries every five minutes. The goroutine
// runs until [MemoryCache.Close] is called, so call Close when the cache is
// discarded (for example in tests, or when a store is replaced), and create
// one cache per store rather than one per request.
func NewMemoryCache() *MemoryCache {
	c := &MemoryCache{
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go c.cleanupLoop()
	return c
}

// Close stops the background sweep started by [NewMemoryCache]. It is
// idempotent and safe for concurrent use; on the zero value it does nothing.
// The cache stays usable after Close (Get still drops expired entries
// lazily), but expired entries that are never read again are no longer
// removed.
func (c *MemoryCache) Close() {
	c.closeOnce.Do(func() {
		if c.stop != nil {
			close(c.stop)
		}
	})
}

// Get returns the value stored under key and true. It returns nil and false
// when key is absent or its entry has expired, deleting the expired entry.
func (c *MemoryCache) Get(key string) (interface{}, bool) {
	val, ok := c.items.Load(key)
	if !ok {
		return nil, false
	}
	it := val.(item)
	if it.isExpired() {
		c.items.Delete(key)
		return nil, false
	}
	return it.value, true
}

// Set stores value under key, replacing any previous entry. The entry expires
// ttl after the call; a ttl of zero or less stores it without expiry. The
// value is stored by reference, not copied.
func (c *MemoryCache) Set(key string, value interface{}, ttl time.Duration) {
	var exp int64
	if ttl > 0 {
		exp = time.Now().Add(ttl).UnixNano()
	}

	c.items.Store(key, item{
		value:      value,
		expiration: exp,
	})
}

// Delete removes the entry stored under key. Deleting an absent key is a
// no-op.
func (c *MemoryCache) Delete(key string) {
	c.items.Delete(key)
}

// Flush removes every entry. It is safe to call concurrently with Get, Set
// and Delete; an entry set while Flush is running may or may not survive it.
func (c *MemoryCache) Flush() {
	c.items.Range(func(key, _ interface{}) bool {
		c.items.Delete(key)
		return true
	})
}

func (c *MemoryCache) cleanupLoop() {
	defer close(c.done)
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-ticker.C:
			c.items.Range(func(key, value interface{}) bool {
				it := value.(item)
				if it.isExpired() {
					c.items.Delete(key)
				}
				return true
			})
		}
	}
}
