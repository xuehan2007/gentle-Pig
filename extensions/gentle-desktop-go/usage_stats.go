package gentledesktopgo

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// collectUsageStats aggregates local session JSONL assistant usage records,
// mirroring /gentle:stats: totals, by model/day/provider (and project for all).
func collectUsageStats(cwd, scope, rng string) map[string]any {
	sessionsDir := filepath.Join(agentHome(), "sessions")
	type agg struct {
		messages int
		tokens   uint64
		cost     float64
	}
	models := map[string]*agg{}
	days := map[string]*agg{}
	providers := map[string]*agg{}
	projects := map[string]*agg{}
	projectSessions := map[string]map[string]bool{}
	var totalSessions, totalMessages uint64
	var inTok, outTok, cacheRead, cacheWrite, totalTok uint64
	var totalCost float64
	now := time.Now()
	cutoff := time.Time{}
	switch rng {
	case "7d":
		cutoff = now.AddDate(0, 0, -7)
	case "30d":
		cutoff = now.AddDate(0, 0, -30)
	}
	addAgg := func(m map[string]*agg, key string, tokens uint64, cost float64) {
		a := m[key]
		if a == nil {
			a = &agg{}
			m[key] = a
		}
		a.messages++
		a.tokens += tokens
		a.cost += cost
	}
	_ = filepath.Walk(sessionsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || !strings.HasSuffix(info.Name(), ".jsonl") {
			return nil
		}
		// Skip subagent child sessions? They are in the same tree but are
		// real usage; include them, their cwd matches.
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
		sessionCwd := ""
		sessionCounted := false
		provider := ""
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 {
				continue
			}
			var rec struct {
				Type      string `json:"type"`
				Cwd       string `json:"cwd"`
				Provider  string `json:"provider"`
				Timestamp string `json:"timestamp"`
				Message   *struct {
					Role     string `json:"role"`
					Model    string `json:"model"`
					Provider string `json:"provider"`
					Usage    *struct {
						Input      uint64 `json:"input"`
						Output     uint64 `json:"output"`
						CacheRead  uint64 `json:"cacheRead"`
						CacheWrite uint64 `json:"cacheWrite"`
						Total      uint64 `json:"totalTokens"`
						Cost       *struct {
							Total float64 `json:"total"`
						} `json:"cost"`
					} `json:"usage"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &rec) != nil {
				continue
			}
			if rec.Type == "session" && rec.Cwd != "" {
				sessionCwd = rec.Cwd
			}
			if rec.Provider != "" {
				provider = rec.Provider
			}
			if rec.Message == nil || rec.Message.Role != "assistant" || rec.Message.Usage == nil {
				continue
			}
			if scope != "all" && cwd != "" {
				if !samePath(sessionCwd, cwd) {
					continue
				}
			}
			ts := parseTimeAny(rec.Timestamp)
			if !cutoff.IsZero() && !ts.IsZero() && ts.Before(cutoff) {
				continue
			}
			u := rec.Message.Usage
			tok := u.Total
			if tok == 0 {
				tok = u.Input + u.Output + u.CacheRead + u.CacheWrite
			}
			cost := 0.0
			if u.Cost != nil {
				cost = u.Cost.Total
			}
			inTok += u.Input
			outTok += u.Output
			cacheRead += u.CacheRead
			cacheWrite += u.CacheWrite
			totalTok += tok
			totalCost += cost
			totalMessages++
			if !sessionCounted {
				totalSessions++
				sessionCounted = true
			}
			model := rec.Message.Model
			if model == "" {
				model = "unknown"
			}
			addAgg(models, model, tok, cost)
			day := ts.Format("2006-01-02")
			if ts.IsZero() {
				day = now.Format("2006-01-02")
			}
			addAgg(days, day, tok, cost)
			pv := rec.Message.Provider
			if pv == "" {
				pv = provider
			}
			if pv == "" {
				pv = "unknown"
			}
			addAgg(providers, pv, tok, cost)
			name := filepath.Base(strings.TrimRight(strings.ReplaceAll(sessionCwd, "\\", "/"), "/"))
			if name == "" || name == "." || name == "/" {
				name = "unknown"
			}
			addAgg(projects, name, tok, cost)
			if projectSessions[name] == nil {
				projectSessions[name] = map[string]bool{}
			}
			projectSessions[name][path] = true
		}
		return nil
	})
	share := func(tok uint64) float64 {
		if totalTok == 0 {
			return 0
		}
		return float64(tok) / float64(totalTok)
	}
	modelRows := []map[string]any{}
	for name, a := range models {
		modelRows = append(modelRows, map[string]any{"model": name, "messages": a.messages, "tokens": a.tokens, "cost": a.cost, "share": share(a.tokens)})
	}
	sort.SliceStable(modelRows, func(i, j int) bool { return modelRows[i]["tokens"].(uint64) > modelRows[j]["tokens"].(uint64) })
	if len(modelRows) > 50 {
		modelRows = modelRows[:50]
	}
	dayRows := []map[string]any{}
	for day, a := range days {
		dayRows = append(dayRows, map[string]any{"day": day, "tokens": a.tokens, "cost": a.cost})
	}
	sort.SliceStable(dayRows, func(i, j int) bool { return dayRows[i]["day"].(string) < dayRows[j]["day"].(string) })
	if len(dayRows) > 400 {
		dayRows = dayRows[len(dayRows)-400:]
	}
	provRows := []map[string]any{}
	for name, a := range providers {
		provRows = append(provRows, map[string]any{"provider": name, "messages": a.messages, "tokens": a.tokens, "cost": a.cost, "share": share(a.tokens)})
	}
	sort.SliceStable(provRows, func(i, j int) bool { return provRows[i]["tokens"].(uint64) > provRows[j]["tokens"].(uint64) })
	if len(provRows) > 50 {
		provRows = provRows[:50]
	}
	out := map[string]any{
		"range": rng, "scope": scope,
		"totals": map[string]any{
			"sessions": totalSessions, "messages": totalMessages,
			"inputTokens": inTok, "outputTokens": outTok,
			"cacheReadTokens": cacheRead, "cacheWriteTokens": cacheWrite,
			"totalTokens": totalTok, "cost": totalCost,
		},
		"byModel": modelRows, "byDay": dayRows, "byProvider": provRows,
		"truncated": map[string]any{"byModel": false, "byDay": false, "byProvider": false},
	}
	if scope == "all" {
		projRows := []map[string]any{}
		for name, a := range projects {
			projRows = append(projRows, map[string]any{
				"name": name, "sessions": len(projectSessions[name]), "messages": a.messages,
				"tokens": a.tokens, "cost": a.cost,
			})
		}
		sort.SliceStable(projRows, func(i, j int) bool { return projRows[i]["tokens"].(uint64) > projRows[j]["tokens"].(uint64) })
		if len(projRows) > 50 {
			projRows = projRows[:50]
		}
		out["byProject"] = projRows
		out["truncated"].(map[string]any)["byProject"] = false
	}
	return out
}

func samePath(a, b string) bool {
	clean := func(s string) string {
		s = strings.ReplaceAll(strings.TrimSpace(s), "\\", "/")
		s = strings.TrimRight(s, "/")
		return strings.ToLower(s)
	}
	return clean(a) == clean(b)
}

func parseTimeAny(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// profilesSection reads profiles.json into the GPUI session profiles section.
func profilesSection() map[string]any {
	path := filepath.Join(configHome(), "profiles.json")
	var doc struct {
		Active   string                    `json:"active"`
		Default  string                    `json:"default"`
		Profiles map[string]map[string]any `json:"profiles"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	items := []map[string]any{}
	names := make([]string, 0, len(doc.Profiles))
	for name := range doc.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cfg := doc.Profiles[name]
		roles := []map[string]any{}
		var orch any
		mode := "organic"
		for key, val := range cfg {
			if key == "mode" {
				if s, ok := val.(string); ok && s != "" {
					mode = s
				}
				continue
			}
			model, thinking := "", ""
			switch v := val.(type) {
			case string:
				model = v
			case map[string]any:
				model, _ = v["model"].(string)
				thinking, _ = v["thinking"].(string)
			}
			if model == "" {
				continue
			}
			if thinking == "" {
				thinking = "inherit"
			}
			if key == "orchestrator" || key == "main" {
				orch = map[string]any{"model": model, "thinking": thinking, "tier": nil}
			} else {
				roles = append(roles, map[string]any{"agent": key, "model": model, "thinking": thinking})
			}
		}
		sort.SliceStable(roles, func(i, j int) bool { return roles[i]["agent"].(string) < roles[j]["agent"].(string) })
		items = append(items, map[string]any{
			"name": name, "tier": nil, "mode": mode, "orchestrator": orch, "roles": roles, "truncated": false,
		})
	}
	active := doc.Active
	if active == "" {
		active = "current"
	}
	var def any
	if doc.Default != "" {
		def = doc.Default
	}
	return map[string]any{"active": active, "default": def, "items": items, "truncated": false}
}
