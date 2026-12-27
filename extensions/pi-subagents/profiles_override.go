package pi_subagents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// applyProfileOverride applies the active/session profile from
// <config home>/profiles.json (and <config home>/session-profiles.json) to a
// resolved agent before launch: profile entries are agent -> {model, thinking}
// or a model string.
func applyProfileOverride(a AgentConfig) AgentConfig {
	home := configHomeDir()
	profile := ""
	if sid := parentSessionIDFor(); sid != "" {
		if raw, err := os.ReadFile(filepath.Join(home, "session-profiles.json")); err == nil {
			var bind map[string]string
			if json.Unmarshal(raw, &bind) == nil {
				profile = strings.TrimSpace(bind[sid])
			}
		}
	}
	var doc struct {
		Active   string                    `json:"active"`
		Profiles map[string]map[string]any `json:"profiles"`
	}
	if raw, err := os.ReadFile(filepath.Join(home, "profiles.json")); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	if profile == "" {
		profile = strings.TrimSpace(doc.Active)
	}
	if profile == "" {
		return a
	}
	cfg, ok := doc.Profiles[profile]
	if !ok {
		return a
	}
	var val any
	for _, key := range []string{a.Name, a.LocalName} {
		if v, ok := cfg[key]; ok {
			val = v
			break
		}
	}
	if val == nil {
		return a
	}
	model, thinking := "", ""
	switch v := val.(type) {
	case string:
		model = strings.TrimSpace(v)
	case map[string]any:
		model, _ = v["model"].(string)
		model = strings.TrimSpace(model)
		if t, ok := v["thinking"].(string); ok {
			thinking = strings.TrimSpace(t)
		}
		if b, ok := v["thinking"].(bool); ok && !b {
			a.Thinking = false
		}
	}
	if model != "" && model != "inherit" {
		a.Model = model
	}
	if thinking != "" {
		a.Thinking = thinking
	}
	return a
}
