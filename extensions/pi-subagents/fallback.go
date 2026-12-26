package pi_subagents

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Fallback models for subagents: explicit agent frontmatter `fallbackModels`
// plus the curated profile fallback chains in profile-fallbacks.json (the same
// file gentle-pi reads). Only user-chosen models are used; nothing is invented.

const maxFallbackModels = 8

func parseFallbackList(items []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, item := range items {
		for _, part := range strings.Split(item, ",") {
			model := strings.TrimSpace(strings.Trim(strings.TrimSpace(part), `"'`))
			if model == "" || seen[model] {
				continue
			}
			seen[model] = true
			out = append(out, model)
			if len(out) >= maxFallbackModels {
				return out
			}
		}
	}
	return out
}

func configHomeDir() string {
	if v := strings.TrimSpace(os.Getenv("GENTLE_PI_CONFIG_HOME")); v != "" {
		return v
	}
	if dir := agentDir(); dir != "" {
		return filepath.Join(filepath.Dir(dir), "config")
	}
	return ""
}

// activeProfileFromStore reads the active profile name from profiles.json
// (the same file gentle-pi's profile owner maintains).
func activeProfileFromStore(home string) string {
	raw, err := os.ReadFile(filepath.Join(home, "profiles.json"))
	if err != nil {
		return ""
	}
	var doc struct {
		Active   string         `json:"active"`
		Profiles map[string]any `json:"profiles"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	name := strings.TrimSpace(doc.Active)
	if name == "" {
		return ""
	}
	if _, ok := doc.Profiles[name]; !ok {
		return ""
	}
	return name
}

type profileFallbacksDoc struct {
	Profiles map[string]map[string][]struct {
		Model string `json:"model"`
	} `json:"profiles"`
}

func profileFallbackModels(agentName string) []string {
	home := configHomeDir()
	if home == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(home, "profile-fallbacks.json"))
	if err != nil {
		return nil
	}
	var doc profileFallbacksDoc
	if json.Unmarshal(raw, &doc) != nil || len(doc.Profiles) == 0 {
		return nil
	}
	profile := strings.TrimSpace(os.Getenv("GENTLE_PI_PROFILE"))
	if profile == "" {
		profile = strings.TrimSpace(os.Getenv("PIG_PROFILE"))
	}
	if profile == "" {
		profile = activeProfileFromStore(home)
	}
	if profile == "" {
		for _, candidate := range []string{"default", "current"} {
			if _, ok := doc.Profiles[candidate]; ok {
				profile = candidate
				break
			}
		}
	}
	if profile == "" && len(doc.Profiles) == 1 {
		for name := range doc.Profiles {
			profile = name
		}
	}
	if profile == "" {
		return nil
	}
	chains, ok := doc.Profiles[profile]
	if !ok {
		return nil
	}
	steps := chains[agentName]
	if len(steps) == 0 {
		steps = chains["*"]
	}
	var out []string
	for _, step := range steps {
		if model := strings.TrimSpace(step.Model); model != "" {
			out = append(out, model)
		}
	}
	return parseFallbackList(out)
}

// resolveFallbackCandidates is the ordered fallback list for one agent launch:
// agent frontmatter first, then the profile chain for the agent (or "*").
func resolveFallbackCandidates(a *AgentConfig, primary string) []string {
	var raw []string
	if a != nil {
		raw = append(raw, a.FallbackModels...)
		if a.Name != "" {
			raw = append(raw, profileFallbackModels(a.Name)...)
		}
	}
	primaryClean := strings.TrimSpace(primary)
	var out []string
	for _, candidate := range parseFallbackList(raw) {
		if candidate != "" && candidate != primaryClean {
			out = append(out, candidate)
		}
	}
	return out
}

// modelUsableIn reports whether a provider/model has some configured
// credential or local key. Unknown formats are left to the child (true) so a
// custom setup is not broken by this pre-flight check.
func modelUsableIn(dir, model string) bool {
	model = strings.TrimSpace(model)
	if model == "" || !strings.Contains(model, "/") {
		return true
	}
	provider := strings.TrimSpace(strings.SplitN(model, "/", 2)[0])
	if provider == "" {
		return true
	}
	// auth.json: any non-empty credential entry for the provider.
	if raw, err := os.ReadFile(filepath.Join(dir, "auth.json")); err == nil {
		var auth map[string]map[string]any
		if json.Unmarshal(raw, &auth) == nil {
			if entry, ok := auth[provider]; ok && len(entry) > 0 {
				if key, _ := entry["key"].(string); strings.TrimSpace(key) != "" {
					return true
				}
				if _, ok := entry["access"]; ok {
					return true
				}
				if _, ok := entry["refresh"]; ok {
					return true
				}
				if typ, _ := entry["type"].(string); typ == "oauth" {
					return true
				}
			}
		}
	}
	// models.json provider entry with an apiKey expression or literal.
	if raw, err := os.ReadFile(filepath.Join(dir, "models.json")); err == nil {
		var doc struct {
			Providers map[string]map[string]any `json:"providers"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			if entry, ok := doc.Providers[provider]; ok {
				if key, _ := entry["apiKey"].(string); strings.TrimSpace(key) != "" {
					return true
				}
			}
		}
	}
	envNames := []string{
		strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(provider)) + "_API_KEY",
		strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(provider)) + "_TOKEN",
	}
	for _, name := range envNames {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return true
		}
	}
	return false
}

// pickInitialModel keeps the primary model when it looks usable, else picks
// the first usable fallback. It returns the chosen model and the remaining
// fallback chain for early-failure retries.
func pickInitialModel(primary string, fallbacks []string, usable func(string) bool) (string, []string) {
	if primary == "" || usable(primary) {
		return primary, fallbacks
	}
	for i, fallback := range fallbacks {
		if usable(fallback) {
			remaining := append([]string{}, fallbacks[i+1:]...)
			return fallback, remaining
		}
	}
	return primary, fallbacks
}

var fallbackErrorPattern = regexp.MustCompile(`(?i)no api key|invalid api key|incorrect api key|unauthorized|not authenticated|authentication|login|401|403|quota|rate.?limit|too many requests|429|expired|insufficient|billing|credential`)

// fallbackWorthy reports whether an early failure should move to the next
// configured fallback model. Only failures before any output count: partial
// answers, server errors and cancellations/timeouts are not retried.
func fallbackWorthy(err error, out string) bool {
	if err == nil || strings.TrimSpace(out) != "" {
		return false
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "cancelled") || strings.Contains(lower, "timed out") || strings.Contains(lower, "loop guard") || errors.Is(err, errCancelled) {
		return false
	}
	return fallbackErrorPattern.MatchString(msg)
}
