package market

import (
	"sync"
	"time"
)

type cacheEntry struct {
	value     any
	expiresAt time.Time
}

type ttlCache struct {
	mu      sync.Mutex
	maxSize int
	items   map[string]cacheEntry
	now     func() time.Time
}

func newTTLCache(maxSize int, now func() time.Time) *ttlCache {
	if maxSize <= 0 {
		maxSize = 512
	}
	if now == nil {
		now = time.Now
	}
	return &ttlCache{
		maxSize: maxSize,
		items:   make(map[string]cacheEntry, 64),
		now:     now,
	}
}

func (c *ttlCache) Get(key string) (any, bool) {
	if c == nil {
		return nil, false
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if !entry.expiresAt.After(now) {
		delete(c.items, key)
		return nil, false
	}
	return entry.value, true
}

func (c *ttlCache) Set(key string, value any, ttl time.Duration) {
	if c == nil || ttl <= 0 {
		return
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= c.maxSize {
		for k, v := range c.items {
			if !v.expiresAt.After(now) {
				delete(c.items, k)
			}
		}
		if len(c.items) >= c.maxSize {
			for k := range c.items {
				delete(c.items, k)
				break
			}
		}
	}
	c.items[key] = cacheEntry{
		value:     value,
		expiresAt: now.Add(ttl),
	}
}
