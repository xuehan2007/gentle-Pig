// SPDX-License-Identifier: MIT
//
// Per-session plan cache: card previews, token counts and failure flags for a
// tool result never change during a session, so recomputing them for every
// request (splitting large outputs and regex-scanning error lines each turn)
// is pure waste. Entries are bounded and keyed by the tool call id.

package penroloop

import "sync"

const maxCachedCards = 4096

type planCacheEntry struct {
	Tokens     int
	CardTokens int
	Card       string
	Failed     bool
	CardKnown  bool
}

type planCache struct {
	mu      sync.Mutex
	entries map[string]planCacheEntry
}

func newPlanCache() *planCache {
	return &planCache{entries: map[string]planCacheEntry{}}
}

func (c *planCache) get(id string) (planCacheEntry, bool) {
	if c == nil || id == "" {
		return planCacheEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	return entry, ok
}

func (c *planCache) put(id string, entry planCacheEntry) {
	if c == nil || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]planCacheEntry{}
	}
	if old, ok := c.entries[id]; ok && entry.Tokens == 0 {
		entry.Tokens = old.Tokens
	}
	if _, exists := c.entries[id]; !exists && len(c.entries) >= maxCachedCards {
		return
	}
	c.entries[id] = entry
}

// putTokens records just the token count for a tool result (used by
// TotalTokensCached) without claiming its card was computed.
func (c *planCache) putTokens(id string, tokens int) {
	if c == nil || id == "" || tokens <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]planCacheEntry{}
	}
	if old, ok := c.entries[id]; ok {
		if old.Tokens == 0 {
			old.Tokens = tokens
			c.entries[id] = old
		}
		return
	}
	if len(c.entries) >= maxCachedCards {
		return
	}
	c.entries[id] = planCacheEntry{Tokens: tokens}
}

// TotalTokensCached is TotalTokens with a per-tool-call token cache, so a long
// session pays for estimating a large tool result once instead of every turn.
func TotalTokensCached(messages []any, cache *planCache) int {
	total := 0
	for _, raw := range messages {
		m := asMap(raw)
		if m == nil {
			continue
		}
		content := m["content"]
		card := isCard(content)
		id, _ := m["toolCallId"].(string)
		if cache != nil && !card && id != "" {
			if entry, ok := cache.get(id); ok && entry.Tokens > 0 {
				total += entry.Tokens
				continue
			}
		}
		tokens := messageTokens(m)
		if cache != nil && !card && id != "" {
			cache.putTokens(id, tokens)
		}
		total += tokens
	}
	return total
}
