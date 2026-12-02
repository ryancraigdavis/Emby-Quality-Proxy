package substitute

import (
	"sync"
	"time"
)

const (
	allowedTTL = 10 * time.Minute
	blockedTTL = 12 * time.Hour
	maxEntries = 512
)

// verdict is what was decided for one player and media source. An empty location means the
// file may be fetched; otherwise it is the transcode the player is redirected to.
type verdict struct {
	location string
	expires  time.Time
}

type cache struct {
	mu      sync.Mutex
	entries map[string]verdict
}

func (c *cache) get(key string, now time.Time) (verdict, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	return v, ok && now.Before(v.expires)
}

func (c *cache) put(key, location string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= maxEntries {
		c.entries = map[string]verdict{}
	}
	c.entries[key] = verdict{location: location, expires: now.Add(ttl(location))}
}

func ttl(location string) time.Duration {
	if location == "" {
		return allowedTTL
	}
	return blockedTTL
}
