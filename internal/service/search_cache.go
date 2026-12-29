package service

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	defaultSearchCacheMaxEntries  = 512
	defaultSearchCacheMaxResults  = 20
	searchCacheFreshTTLRealtime   = 5 * time.Minute
	searchCacheStaleGraceRealtime = 30 * time.Minute
	searchCacheFreshTTLGeneral    = 6 * time.Hour
	searchCacheStaleGraceGeneral  = 24 * time.Hour
	searchSingleflightTimeout     = 20 * time.Second
)

// SearchCacheEntry 表示一条可复用的搜索结果缓存记录。
// 私有源缓存绝不写入 CreditsRemaining，仅保存可安全复用的条目载荷。
type SearchCacheEntry struct {
	Results     []agentWebSearchResult
	SourceURL   string
	StatusCode  int
	ContentType string
	Engine      string
	CachedAt    time.Time
	FreshUntil  time.Time
	StaleUntil  time.Time
}

// SearchCacheStore 定义搜索结果缓存抽象，单机使用进程内 LRU，多副本可平滑替换为共享存储实现。
type SearchCacheStore interface {
	Get(key string, now time.Time) (entry SearchCacheEntry, fresh bool, stale bool)
	Set(key string, entry SearchCacheEntry)
}

type lruCacheNode struct {
	key   string
	entry SearchCacheEntry
}

// InMemorySearchCache 是线程安全的有界 LRU 内存缓存，配合 singleflight.DoChan 合并并发同飞查询。
type InMemorySearchCache struct {
	mu         sync.Mutex
	maxEntries int
	entries    map[string]*list.Element
	order      *list.List
	flight     singleflight.Group
}

func NewInMemorySearchCache(maxEntries int) *InMemorySearchCache {
	if maxEntries <= 0 {
		maxEntries = defaultSearchCacheMaxEntries
	}
	return &InMemorySearchCache{
		maxEntries: maxEntries,
		entries:    make(map[string]*list.Element, maxEntries),
		order:      list.New(),
	}
}

func (c *InMemorySearchCache) Get(key string, now time.Time) (SearchCacheEntry, bool, bool) {
	if c == nil || key == "" {
		return SearchCacheEntry{}, false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.entries[key]
	if !ok {
		return SearchCacheEntry{}, false, false
	}
	node := elem.Value.(*lruCacheNode)
	entry := cloneSearchCacheEntry(node.entry)
	if !entry.FreshUntil.IsZero() && now.Before(entry.FreshUntil) {
		c.order.MoveToFront(elem)
		return entry, true, false
	}
	if !entry.StaleUntil.IsZero() && now.Before(entry.StaleUntil) {
		c.order.MoveToFront(elem)
		return entry, false, true
	}
	c.order.Remove(elem)
	delete(c.entries, key)
	return SearchCacheEntry{}, false, false
}

func (c *InMemorySearchCache) Set(key string, entry SearchCacheEntry) {
	if c == nil || key == "" {
		return
	}
	cloned := cloneSearchCacheEntry(entry)
	if len(cloned.Results) > defaultSearchCacheMaxResults {
		cloned.Results = cloned.Results[:defaultSearchCacheMaxResults]
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		elem.Value.(*lruCacheNode).entry = cloned
		c.order.MoveToFront(elem)
		return
	}
	elem := c.order.PushFront(&lruCacheNode{key: key, entry: cloned})
	c.entries[key] = elem
	for c.order.Len() > c.maxEntries {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		oldNode := oldest.Value.(*lruCacheNode)
		c.order.Remove(oldest)
		delete(c.entries, oldNode.key)
	}
}

// DoSingleflight 使用脱离首个调用者取消信号的 context 合并并发相同查询，避免短超时取消拖垮共享抓取。
func (c *InMemorySearchCache) DoSingleflight(ctx context.Context, key string, fn func(context.Context) (SearchCacheEntry, error)) (SearchCacheEntry, error) {
	if c == nil || key == "" {
		return fn(ctx)
	}
	ch := c.flight.DoChan(key, func() (any, error) {
		base := context.WithoutCancel(ctx)
		flightCtx, cancel := context.WithTimeout(base, searchSingleflightTimeout)
		defer cancel()
		return fn(flightCtx)
	})
	select {
	case <-ctx.Done():
		return SearchCacheEntry{}, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return SearchCacheEntry{}, res.Err
		}
		entry, ok := res.Val.(SearchCacheEntry)
		if !ok {
			return SearchCacheEntry{}, nil
		}
		return cloneSearchCacheEntry(entry), nil
	}
}

func cloneSearchCacheEntry(entry SearchCacheEntry) SearchCacheEntry {
	if len(entry.Results) > 0 {
		copied := make([]agentWebSearchResult, len(entry.Results))
		copy(copied, entry.Results)
		entry.Results = copied
	}
	return entry
}

func searchCacheTTLs(realtime bool) (time.Duration, time.Duration) {
	if realtime {
		return searchCacheFreshTTLRealtime, searchCacheStaleGraceRealtime
	}
	return searchCacheFreshTTLGeneral, searchCacheStaleGraceGeneral
}

func normalizeSearchCacheKeyQuery(query string) string {
	return strings.ToLower(cleanWhitespace(query))
}

func hashSearchCacheParts(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func buildPublicSearchCacheKey(engine string, query string, lang string, recency string) string {
	return "pub:" + strings.ToLower(strings.TrimSpace(engine)) + ":" + hashSearchCacheParts(
		normalizeSearchCacheKeyQuery(query),
		strings.ToLower(strings.TrimSpace(lang)),
		strings.ToLower(strings.TrimSpace(recency)),
	)
}

func buildUserSearchCacheKey(userID int64, provider string, query string, mode string, publishedAfter string) string {
	return "u:" + strconv.FormatInt(userID, 10) + ":" + strings.ToLower(strings.TrimSpace(provider)) + ":" + hashSearchCacheParts(
		normalizeSearchCacheKeyQuery(query),
		strings.ToLower(strings.TrimSpace(mode)),
		strings.ToLower(strings.TrimSpace(publishedAfter)),
	)
}

func doSearchSingleflight(ctx context.Context, cache SearchCacheStore, key string, fn func(context.Context) (SearchCacheEntry, error)) (SearchCacheEntry, error) {
	if sf, ok := cache.(*InMemorySearchCache); ok && sf != nil {
		return sf.DoSingleflight(ctx, key, fn)
	}
	return fn(ctx)
}
