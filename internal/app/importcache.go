package app

import (
	"sync"
	"time"
)

// pendingImport is one INI import preview that can be committed by a later
// POST /api/routings request. Import previews are short-lived temp state; the
// committed routing itself is persisted by store.
type pendingImport struct {
	routingYAML string
	importMeta  string
	name        string
	createdAt   time.Time
}

// importCache stores pending import previews bounded by TTL and count so an
// abandoned wizard cannot grow memory without limit.
type importCache struct {
	mu      sync.Mutex
	entries map[string]pendingImport
	ttl     time.Duration
	max     int
}

func newImportCache(ttl time.Duration, max int) *importCache {
	return &importCache{entries: map[string]pendingImport{}, ttl: ttl, max: max}
}

// put stores one pending import, evicting expired and oldest entries first.
func (c *importCache) put(id string, entry pendingImport) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := entry.createdAt
	for key, existing := range c.entries {
		if now.Sub(existing.createdAt) > c.ttl {
			delete(c.entries, key)
		}
	}
	for len(c.entries) >= c.max {
		oldestKey := ""
		var oldest time.Time
		for key, existing := range c.entries {
			if oldestKey == "" || existing.createdAt.Before(oldest) {
				oldestKey, oldest = key, existing.createdAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(c.entries, oldestKey)
	}
	c.entries[id] = entry
}

// take returns and removes one pending import when it has not expired.
func (c *importCache) take(id string, now time.Time) (pendingImport, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	if !ok {
		return pendingImport{}, false
	}
	delete(c.entries, id)
	if now.Sub(entry.createdAt) > c.ttl {
		return pendingImport{}, false
	}
	return entry, true
}
