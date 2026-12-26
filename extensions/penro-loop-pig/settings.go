// SPDX-License-Identifier: MIT
//
// Compaction settings alignment adapted from pi-live-compact v0.3.2
// (pi-compaction.js, pi-settings.ts; MIT) and Penro Loop v1.2.1
// (compaction.reserveTokens / modelOverrides alignment).

package penroloop

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const defaultReserveTokens = 16384

// CompactionConfig is the agent settings.json's compaction section, read so
// this plugin's thresholds stay ahead of PiG's native window compaction.
type CompactionConfig struct {
	Enabled       bool
	ReserveTokens int
	ModelReserves map[string]int
	Error         string
}

// DefaultCompactionConfig matches PiG's defaults: compaction on with a 16k
// reserve when settings.json says nothing.
func DefaultCompactionConfig() CompactionConfig {
	return CompactionConfig{
		Enabled:       true,
		ReserveTokens: defaultReserveTokens,
		ModelReserves: map[string]int{},
	}
}

// LoadCompactionConfig reads <agentDir>/settings.json. A missing or broken
// file falls back to PiG's defaults; the error text is kept for /penro status.
func LoadCompactionConfig(agentDir string) CompactionConfig {
	cfg := DefaultCompactionConfig()
	if agentDir == "" {
		return cfg
	}
	data, err := os.ReadFile(filepath.Join(agentDir, "settings.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			cfg.Error = err.Error()
		}
		return cfg
	}
	var root struct {
		Compaction *struct {
			Enabled        *bool                      `json:"enabled"`
			ReserveTokens  *int                       `json:"reserveTokens"`
			ModelOverrides map[string]json.RawMessage `json:"modelOverrides"`
		} `json:"compaction"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		cfg.Error = err.Error()
		return cfg
	}
	if root.Compaction == nil {
		return cfg
	}
	if root.Compaction.Enabled != nil {
		cfg.Enabled = *root.Compaction.Enabled
	}
	if root.Compaction.ReserveTokens != nil && *root.Compaction.ReserveTokens >= 0 {
		cfg.ReserveTokens = *root.Compaction.ReserveTokens
	}
	for key, raw := range root.Compaction.ModelOverrides {
		var override struct {
			ReserveTokens *int `json:"reserveTokens"`
		}
		if json.Unmarshal(raw, &override) == nil && override.ReserveTokens != nil && *override.ReserveTokens >= 0 {
			cfg.ModelReserves[key] = *override.ReserveTokens
		}
	}
	return cfg
}

// ReserveFor is the reserve of model "provider/id", with per-model overrides
// and the global reserve (default 16384) as fallbacks.
func (c CompactionConfig) ReserveFor(provider, id string) int {
	if reserve, ok := c.ModelReserves[provider+"/"+id]; ok {
		return reserve
	}
	if c.ReserveTokens >= 0 {
		return c.ReserveTokens
	}
	return defaultReserveTokens
}

// UsableWindow is the context budget before PiG's native compaction threshold.
func (c CompactionConfig) UsableWindow(window int, provider, id string) int {
	if window <= 0 {
		return window
	}
	usable := window - c.ReserveFor(provider, id)
	if usable < 1 {
		usable = 1
	}
	return usable
}
