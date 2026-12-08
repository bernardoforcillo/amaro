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
// sweep every five minutes. Create a MemoryCache with [NewMemoryCache]; the
// zero value works for Get, Set and Delete but has no background sweep.
type MemoryCache struct {
	items sync.Map
}

// NewMemoryCache returns an empty [MemoryCache] and starts its background
// goroutine, which deletes expired entries every five minutes. The goroutine
// runs for the life of the process and cannot be stopped, so create one
// cache per store rather than one per request.
func NewMemoryCache() *MemoryCache {
	c := &MemoryCache{}
	go c.cleanupLoop()
	return c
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

// Flush removes every entry by replacing the underlying map. Unlike Get, Set
// and Delete, Flush is not synchronized with concurrent calls: call it only
// when no other goroutine is using the cache.
func (c *MemoryCache) Flush() {
	c.items = sync.Map{}
}

func (c *MemoryCache) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		c.items.Range(func(key, value interface{}) bool {
			it := value.(item)
			if it.isExpired() {
				c.items.Delete(key)
			}
			return true
		})
	}
}
