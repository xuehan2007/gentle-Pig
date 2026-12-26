package websearch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Per-domain fetch provider memory: remembers which provider last produced content for a host
// and tries it first next time. Small, best-effort file under the config directory.

type fetchRouteEntry struct {
	Provider  string `json:"provider"`
	UpdatedAt int64  `json:"updatedAt"`
}

var (
	routeCacheMu   sync.Mutex
	routeCacheData map[string]fetchRouteEntry
	routeCachePath string
)

const (
	routeCacheMaxEntries = 500
	routeCacheMaxAge     = 30 * 24 * time.Hour
)

func routeCacheFile() string {
	if routeCachePath == "" {
		routeCachePath = filepath.Join(ConfigDir(), ".web-search-routing-cache.json")
	}
	return routeCachePath
}

func loadRouteCache() map[string]fetchRouteEntry {
	if routeCacheData != nil {
		return routeCacheData
	}
	routeCacheData = map[string]fetchRouteEntry{}
	data, err := os.ReadFile(routeCacheFile())
	if err == nil {
		_ = json.Unmarshal(data, &routeCacheData)
	}
	return routeCacheData
}

func preferredFetchOrder(host string, order []string) []string {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || len(order) < 2 {
		return order
	}
	routeCacheMu.Lock()
	cache := loadRouteCache()
	entry, ok := cache[host]
	routeCacheMu.Unlock()
	if !ok || strings.TrimSpace(entry.Provider) == "" {
		return order
	}
	if time.Since(time.Unix(entry.UpdatedAt, 0)) > routeCacheMaxAge {
		return order
	}
	provider := entry.Provider
	if provider == order[0] || !sliceHas(order, provider) {
		return order
	}
	out := []string{provider}
	for _, p := range order {
		if p != provider {
			out = append(out, p)
		}
	}
	return out
}

func recordFetchProvider(host, provider string) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || provider == "" {
		return
	}
	now := time.Now()
	routeCacheMu.Lock()
	cache := loadRouteCache()
	old, existed := cache[host]
	if existed && old.Provider == provider && now.Sub(time.Unix(old.UpdatedAt, 0)) < time.Hour {
		routeCacheMu.Unlock()
		return
	}
	cache[host] = fetchRouteEntry{Provider: provider, UpdatedAt: now.Unix()}
	if len(cache) > routeCacheMaxEntries {
		// Drop expired entries, then oldest if still too large.
		for k, v := range cache {
			if now.Sub(time.Unix(v.UpdatedAt, 0)) > routeCacheMaxAge {
				delete(cache, k)
			}
		}
		for len(cache) > routeCacheMaxEntries {
			oldestKey := ""
			var oldest int64
			for k, v := range cache {
				if oldestKey == "" || v.UpdatedAt < oldest {
					oldestKey, oldest = k, v.UpdatedAt
				}
			}
			if oldestKey == "" {
				break
			}
			delete(cache, oldestKey)
		}
	}
	data, _ := json.MarshalIndent(cache, "", "  ")
	routeCacheMu.Unlock()
	_ = os.WriteFile(routeCacheFile(), data, 0o600)
}

func resetRouteCacheForTest() {
	routeCacheMu.Lock()
	routeCacheData = nil
	routeCachePath = ""
	routeCacheMu.Unlock()
}
