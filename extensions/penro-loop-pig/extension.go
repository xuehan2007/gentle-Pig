// SPDX-License-Identifier: MIT
//
// penro-loop-pig: a small Go piglet for PiG that condenses old tool results in
// the outgoing model context into checkpoint cards without a model call, keeps
// the originals in a per-session archive, and gives the agent a tool to read
// or search them again. Logic adapted from pi-live-compact v0.3.2 (MIT) and
// Penro Loop v1.2.0/v1.2.1 (Apache-2.0); see NOTICE, LICENSE and LICENSE-PENRO.

package penroloop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

const (
	extensionID  = "penro-loop-pig"
	statusKey    = "penro-loop-pig"
	toolName     = "penro_context"
	commandName  = "penro"
	commandAlias = "live-compact"
)

var excludedTools = map[string]bool{
	"penro_context": true,
	"edit":          true,
	"write":         true,
	"todo_write":    true,
	"subagent_run":  true,
	"job_kill":      true,
	"job_list":      true,
}

var readTools = map[string]bool{
	"read":      true,
	"read_file": true,
	"view":      true,
	"fs_read":   true,
}

type sessionState struct {
	id      string
	archive *Archive
	cache   *planCache
	enabled bool
	frozen  bool
	lean    bool
	cutIDs  map[string]bool
	l2SavedTotal int
	cardsTotal   int

	requests       int
	cardsLast      int
	savedLast      int
	totalLast      int
	afterLast      int
	windowLast     int
	reserveLast    int
	rawWindow      int
	startLast      int
	pressureLast   int
	guardLast      int
	growthBase     int
	economySkipped int
	economyLast    bool
	showStatus        bool
	showStatusDefault bool

	ingressCount int
	ingressLast  int
	ingressSaved int

	boundaryCuts  int
	boundarySaved int
	activeCards   int

	guard string

	deferredCompactions int
	nativeCompactions   int
	compactFailed       int
	compactionEnabled   bool
	compactionConfigErr string

	status string
}

type plugin struct {
	mu       sync.Mutex
	settings Settings
	root     string
	agentDir string
	sessions map[string]*sessionState
}

// Extension is the factory PiG loads.
func Extension() *sdk.Extension {
	p := &plugin{
		settings: settingsFromEnv(),
		sessions: map[string]*sessionState{},
	}
	p.agentDir = resolveAgentDir()
	p.root = archiveRootFor(p.agentDir)
	ext := sdk.New(extensionID)
	leanDefault := p.settings.Lean

	ext.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		st := p.state(ctx)
		p.onSessionStart(ctx, st)
		return nil, nil
	})
	if !leanDefault {
		ext.OnEvent(sdk.EventModelSelect, func(ctx sdk.Context, _ map[string]any) (any, error) {
			st := p.state(ctx)
			p.mu.Lock()
			st.guard = ""
			st.status = ""
			p.mu.Unlock()
			p.setStatus(ctx, st)
			return nil, nil
		})
		ext.OnEvent(sdk.EventContext, p.onContext)
		ext.OnEvent(sdk.EventSessionBeforeCompact, p.onBeforeCompact)
		ext.OnEvent(sdk.EventSessionCompact, p.onCompact)
		ext.OnEvent(sdk.EventSessionCompactFailed, p.onCompactFailed)
		ext.OnEvent(sdk.EventTurnEnd, p.onTurnEnd)
	}
	ext.OnToolResult(p.onToolResult)
	ext.OnEvent(sdk.EventSessionShutdown, func(ctx sdk.Context, _ map[string]any) (any, error) {
		ctx.ClearStatus(statusKey)
		return nil, nil
	})

	ext.RegisterTool(sdk.ToolDefinition{
		Name:  toolName,
		Label: "Penro Loop Context",
		Description: "Read or search the original tool outputs that penro-loop-pig condensed into cards in the model context. " +
			"action \"read\" takes target (the toolCallId shown on a card) and optional offset/limit lines; " +
			"action \"find\" searches this session's archived outputs for a literal query; " +
			"action \"list\" lists archived outputs.",
		PromptSnippet: "When a tool result was condensed into a penro-pig-checkpoint card, use penro_context to read or search its original instead of rerunning the tool.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":     map[string]any{"type": "string", "enum": []string{"read", "find", "list"}},
				"target":     map[string]any{"type": "string", "description": "toolCallId shown on a penro-pig-checkpoint card (for action read)."},
				"query":      map[string]any{"type": "string", "description": "Text or regular expression to search in archived outputs (for action find)."},
				"offset":     map[string]any{"type": "integer", "description": "First line to return, 1-based (action read, default 1)."},
				"limit":      map[string]any{"type": "integer", "description": "Lines to return for read (default 200) or matches for find (default 20)."},
				"ignoreCase": map[string]any{"type": "boolean", "description": "Case-insensitive find (action find)."},
				"regex":      map[string]any{"type": "boolean", "description": "Treat query as a Go regular expression (action find)."},
			},
			"required": []string{"action"},
		},
		Execute: func(ctx sdk.Context, params map[string]any) (any, error) {
			return p.toolExecute(ctx, params)
		},
	})

	ext.Command(commandName, "Penro Loop (penro-loop-pig): /penro status | lean on|off | statusbar on|off | freeze | unfreeze | enable | disable | help (alias /live-compact)", p.command)
	ext.Command(commandAlias, "Alias of /penro (penro-loop-pig)", p.command)
	return ext
}

func settingsFromEnv() Settings {
	st := DefaultSettings()
	if v, ok := os.LookupEnv("PENRO_PIG_ENABLED"); ok && isOff(v) {
		st.Enabled = false
	}
	if v, ok := os.LookupEnv("PENRO_PIG_LEAN"); ok && !isOff(v) && strings.TrimSpace(v) != "" {
		st.Lean = true
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("PENRO_PIG_MODE"))); v == "lean" || v == "l1" {
		st.Lean = true
	}
	if v, ok := os.LookupEnv("PENRO_PIG_INGRESS"); ok && isOff(v) {
		st.Ingress = false
	}
	if n := envInt("PENRO_PIG_INGRESS_MIN_TOKENS", 0); n > 0 {
		st.IngressMinTokens = n
		st.IngressMinExplicit = true
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("PENRO_PIG_APPEND_ONLY_GUARD"))); v == guardOn || v == guardOff || v == guardAuto {
		st.AppendOnlyGuard = v
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("PENRO_PIG_ECONOMIC_GUARD"))); v == guardOn || v == guardOff || v == guardAuto {
		st.EconomicGuard = v
	}
	if v := strings.TrimSpace(os.Getenv("PENRO_PIG_ECONOMIC_HORIZON")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			st.EconomicHorizon = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("PENRO_PIG_RECUT_GROWTH")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			st.RecutGrowth = n
		}
	}
	if v, ok := os.LookupEnv("PENRO_PIG_DEBUG"); ok && !isOff(v) && strings.TrimSpace(v) != "" {
		st.Debug = true
	}
	if v := strings.TrimSpace(os.Getenv("PENRO_PIG_SHADOW_MAX_MB")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			st.ShadowMaxMB = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("PENRO_PIG_SHADOW_TTL_DAYS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			st.ShadowTTLDays = n
		}
	}
	if n := envInt("PENRO_PIG_START_TOKENS", 0); n > 0 {
		st.StartTokens = n
	}
	if n := envInt("PENRO_PIG_PRESSURE_TOKENS", 0); n > 0 {
		st.PressureTokens = n
	}
	if v := strings.TrimSpace(os.Getenv("PENRO_PIG_GUARD_USER_SPANS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			st.GuardUserSpans = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("PENRO_PIG_KEEP_ROUNDS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			st.KeepRounds = n
			st.ExplicitKeep = true
		}
	}
	if n := envInt("PENRO_PIG_KEEP_TOKENS", 0); n > 0 {
		st.KeepTokens = n
		st.ExplicitKeep = true
	}
	if n := envInt("PENRO_PIG_MIN_TOKENS", 0); n > 0 {
		st.ChunkMin = n
	}
	if n := envInt("PENRO_PIG_FAILED_MIN", 0); n > 0 {
		st.FailedMin = n
	}
	if v, ok := os.LookupEnv("PENRO_PIG_CUT_FAILED"); ok && !isOff(v) && strings.TrimSpace(v) != "" {
		st.CutFailed = true
	}
	return st
}

func isOff(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "off", "no", "disabled":
		return true
	}
	return false
}

func envInt(name string, def int) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func resolveAgentDir() string {
	if dir, err := sdk.AgentDir(); err == nil && strings.TrimSpace(dir) != "" {
		return dir
	}
	if v := strings.TrimSpace(os.Getenv("PIG_CODING_AGENT_DIR")); v != "" {
		return v
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".pig", "agent")
	}
	return os.TempDir()
}

func archiveRootFor(agentDir string) string {
	if v := strings.TrimSpace(os.Getenv("PENRO_PIG_SHADOW")); v != "" {
		return v
	}
	return filepath.Join(agentDir, "live-compact")
}

func (p *plugin) state(ctx sdk.Context) *sessionState {
	sid, err := ctx.GetSessionID()
	if err != nil || strings.TrimSpace(sid) == "" {
		if file, ferr := ctx.GetSessionFile(); ferr == nil && file != nil {
			sid = *file
		}
	}
	if strings.TrimSpace(sid) == "" {
		sid = "default"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if st := p.sessions[sid]; st != nil {
		return st
	}
	envStatus := strings.ToLower(strings.TrimSpace(os.Getenv("PENRO_PIG_STATUS")))
	showDefault := false
	if strings.TrimSpace(os.Getenv("PENRO_PIG_STATUS")) != "" {
		showDefault = !isOff(envStatus)
	} else {
		showDefault = p.settings.StatusBar
	}
	st := &sessionState{
		id:                 sid,
		archive:            NewArchive(p.root, sid),
		cache:              newPlanCache(),
		enabled:            true,
		lean:               p.settings.Lean,
		showStatus:         showDefault,
		showStatusDefault:  showDefault,
		cutIDs:             map[string]bool{},
	}
	restoreSession(st)
	p.sessions[sid] = st
	return st
}

func (p *plugin) onSessionStart(ctx sdk.Context, st *sessionState) {
	p.mu.Lock()
	settings := p.settings
	root := p.root
	archive := st.archive
	p.mu.Unlock()
	if settings.ShadowTTLDays > 0 {
		PruneOldSessions(root, time.Duration(settings.ShadowTTLDays)*24*time.Hour, archive.Dir())
	}
	if settings.ShadowMaxMB > 0 {
		archive.Prune(int64(settings.ShadowMaxMB) * 1024 * 1024)
	}
	p.setStatus(ctx, st)
}

func (p *plugin) onContext(ctx sdk.Context, data map[string]any) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			// A bug must never stop the agent: leave the context untouched.
			result, err = nil, nil
		}
	}()
	rawMessages, ok := data["messages"].([]any)
	if !ok || len(rawMessages) == 0 {
		return nil, nil
	}
	st := p.state(ctx)
	p.mu.Lock()
	settings := p.settings
	enabled := settings.Enabled && st.enabled && !st.frozen
	lean := settings.Lean || st.lean
	archive := st.archive
	cache := st.cache
	savedPrev := st.savedLast
	p.mu.Unlock()
	if !enabled || lean {
		return nil, nil
	}

	window := 0
	reported := 0
	if usage, uerr := ctx.GetContextUsage(); uerr == nil && usage != nil {
		if usage.ContextWindow > 0 {
			window = usage.ContextWindow
		}
		if usage.Tokens != nil && *usage.Tokens > 0 {
			reported = *usage.Tokens
		}
	}
	provider, modelID := "", ""
	pricing := ModelPricing{}
	if info, ierr := ctx.GetModelInfo(); ierr == nil && info != nil {
		if window <= 0 && info.ContextWindow > 0 {
			window = info.ContextWindow
		}
		provider, modelID = info.Provider, info.ID
		pricing = ModelPricing{InputPerM: info.InputCostPer1M, CacheReadPerM: info.CacheReadCostPer1M}
	}
	if window <= 0 {
		window = defaultWindow
	}
	compaction := LoadCompactionConfig(p.agentDir)
	reserve := compaction.ReserveFor(provider, modelID)
	usable := compaction.UsableWindow(window, provider, modelID)

	// Protected replay (signed/encrypted reasoning, Responses reasoning models)
	// keeps old messages append-only; the card cutting layer steps aside and
	// only the entry offload (which never edits earlier messages) continues.
	guard := AppendOnlyReason(settings.AppendOnlyGuard, rawMessages)

	// The host's context usage follows the last request, which this plugin
	// already cut. Add back what the last request saved to get the size of
	// the raw projection we are about to cut again; the local estimate is a
	// floor. Without this, a cut could drop the reading below the start line
	// and the next request would bounce back to the uncut context.
	total := 0
	if reported > 0 {
		total = reported + savedPrev
	}
	if estimate := TotalTokensCached(rawMessages, cache); estimate > total {
		total = estimate
	}

	p.mu.Lock()
	st.compactionEnabled = compaction.Enabled
	st.compactionConfigErr = compaction.Error
	growthBase := st.growthBase
	p.mu.Unlock()

	var cuts []Cut
	economySkipped := false
	freshAdded := false
	if guard == "" {
		all := PlanCutsCached(rawMessages, total, usable, settings, archive.Path, cache, archive.Has)
		var existing, fresh []Cut
		p.mu.Lock()
		for _, c := range all {
			if st.cutIDs[c.ToolCallID] {
				existing = append(existing, c)
			} else {
				fresh = append(fresh, c)
			}
		}
		p.mu.Unlock()
		cuts = existing
		if len(fresh) > 0 {
			existingSaved := 0
			for _, c := range existing {
				existingSaved += c.Tokens - c.CardTokens
			}
			projected := total - existingSaved
			if projected < 0 {
				projected = 0
			}
			start := ResolveStart(usable, settings)
			pressure := ResolvePressure(usable, start, settings)
			allow := HysteresisReady(len(existing) > 0, projected, growthBase, settings.RecutGrowth, pressure)
			if allow && settings.EconomicGuard != guardOff && total < pressure {
				savedFresh := 0
				earliest := len(rawMessages)
				for _, c := range fresh {
					savedFresh += c.Tokens - c.CardTokens
					if c.Index < earliest {
						earliest = c.Index
					}
				}
				suffix := 0
				if earliest < len(rawMessages) {
					suffix = TotalTokens(rawMessages[earliest:])
				}
				if !EconomicallyWorth(pricing, savedFresh, suffix, settings.EconomicHorizon) {
					allow = false
					economySkipped = true
				}
			}
			if allow {
				cuts = append(cuts, fresh...)
				freshAdded = true
			}
		}
	}
	if economySkipped {
		p.mu.Lock()
		st.economySkipped++
		p.mu.Unlock()
	}
	if len(cuts) == 0 {
		p.debugf(settings, "context total=%d usable=%d guard=%q cuts=0 economy_skipped=%v", total, usable, guard, economySkipped)
		p.record(ctx, st, usable, window, reserve, total, total, nil, settings, guard, economySkipped)
		p.mu.Lock()
		st.activeCards = countCardMessages(rawMessages)
		p.mu.Unlock()
		return nil, nil
	}
	accepted := make([]Cut, 0, len(cuts))
	for _, cut := range cuts {
		// Fail closed: only replace a result when its original was archived.
		if serr := archive.Store(cut); serr != nil {
			continue
		}
		accepted = append(accepted, cut)
	}
	if len(accepted) == 0 {
		p.debugf(settings, "context total=%d usable=%d cuts archive-failed", total, usable)
		p.record(ctx, st, usable, window, reserve, total, total, nil, settings, guard, economySkipped)
		return nil, nil
	}
	out := ApplyCuts(rawMessages, accepted)
	saved := 0
	for _, cut := range accepted {
		saved += cut.Tokens - cut.CardTokens
	}
	after := total - saved
	if after < 0 {
		after = 0
	}
	p.debugf(settings, "context total=%d usable=%d guard=%q cuts=%d fresh=%v saved=%d after=%d economy_skipped=%v",
		total, usable, guard, len(accepted), freshAdded, saved, after, economySkipped)
	p.record(ctx, st, usable, window, reserve, total, after, accepted, settings, guard, economySkipped)
	p.mu.Lock()
	st.activeCards = countCardMessages(rawMessages) + len(accepted)
	p.mu.Unlock()
	if freshAdded {
		p.mu.Lock()
		st.growthBase = after
		p.mu.Unlock()
	}
	p.mu.Lock()
	if settings.ShadowMaxMB > 0 && (st.requests%16 == 0) {
		_ = archive.Prune(int64(settings.ShadowMaxMB) * 1024 * 1024)
	}
	p.mu.Unlock()
	return map[string]any{"messages": out}, nil
}

func touchesArchive(input any, dir string) bool {
	if dir == "" || input == nil {
		return false
	}
	data, err := json.Marshal(input)
	if err != nil {
		return false
	}
	text := strings.ToLower(strings.ReplaceAll(string(data), `\\`, "/"))
	if strings.Contains(text, strings.ToLower(strings.ReplaceAll(dir, `\\`, "/"))) {
		return true
	}
	return strings.Contains(text, "live-compact/shadow") || strings.Contains(text, "live-compact\\")
}

func argumentText(input any) string {
	if input == nil {
		return ""
	}
	data, err := json.Marshal(input)
	if err != nil {
		return ""
	}
	return string(data)
}

// allowStructuredContent mirrors pi-live-compact v0.3.3: Pi 1.11+ builtin
// read/bash/powershell may attach a text-only structuredContent, which may
// still be offloaded; any other structured payload stays untouched.
func allowStructuredContent(toolName string, has bool, value any) bool {
	if !has {
		return true
	}
	switch toolName {
	case "read":
		_, ok := value.(string)
		return ok
	case "bash", "powershell":
		object, ok := value.(map[string]any)
		if !ok {
			return false
		}
		_, ok = object["output"].(string)
		return ok
	default:
		return false
	}
}

func (p *plugin) onToolResult(ctx sdk.Context, data map[string]any) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			result, err = nil, nil
		}
	}()
	st := p.state(ctx)
	p.mu.Lock()
	settings := p.settings
	enabled := settings.Enabled && st.enabled && !st.frozen && settings.Ingress
	archive := st.archive
	p.mu.Unlock()
	if !enabled {
		return nil, nil
	}
	if _, nested := data["parentToolCallId"]; nested {
		return nil, nil
	}
	toolNameValue, _ := data["toolName"].(string)
	if excludedTools[toolNameValue] {
		return nil, nil
	}
	callID, _ := data["toolCallId"].(string)
	if strings.TrimSpace(callID) == "" {
		return nil, nil
	}
	if sc, has := data["structuredContent"]; has && !allowStructuredContent(toolNameValue, has, sc) {
		return nil, nil
	}
	blocks, ok := data["content"].([]any)
	if !ok || len(blocks) == 0 {
		return nil, nil
	}
	texts := make([]string, 0, len(blocks))
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		if block == nil {
			return nil, nil
		}
		if kind, _ := block["type"].(string); kind != "text" {
			return nil, nil
		}
		text, ok := block["text"].(string)
		if !ok {
			return nil, nil
		}
		texts = append(texts, text)
	}
	text := strings.Join(texts, "\n")
	if text == "" {
		return nil, nil
	}
	if touchesArchive(data["input"], archive.Dir()) {
		return nil, nil
	}
	isError, _ := data["isError"].(bool)
	tokens := EstimateTokens(text)
	threshold := p.ingressThreshold(ctx, settings)
	if readTools[toolNameValue] {
		if doubled := threshold * 2; doubled > threshold {
			threshold = doubled
		}
		if threshold < 12000 {
			threshold = 12000
		}
	}
	large := len(text) > 200000
	if !large && tokens <= threshold {
		return nil, nil
	}
	backup := archive.Path(callID)
	preview := IngressText(CardInput{
		ToolName:      toolNameValue,
		ToolCallID:    callID,
		Text:          text,
		CallArguments: argumentText(data["input"]),
		IsError:       isError,
		BackupPath:    backup,
	})
	if preview == "" {
		return nil, nil
	}
	previewTokens := EstimateTokens(preview)
	if previewTokens >= tokens {
		return nil, nil
	}
	// Archive first; when storage fails leave the tool result untouched.
	if err := archive.Store(Cut{
		ToolCallID: callID,
		ToolName:   toolNameValue,
		Tokens:     tokens,
		CardTokens: previewTokens,
		CardText:   preview,
		Text:       text,
	}); err != nil {
		return nil, nil
	}
	p.mu.Lock()
	st.ingressCount++
	st.ingressLast = tokens - previewTokens
	st.ingressSaved += tokens - previewTokens
	maxMB := settings.ShadowMaxMB
	count := st.ingressCount
	p.mu.Unlock()
	p.saveCounters(st)
	p.debugf(settings, "ingress %s %s tokens=%d preview=%d threshold=%d", toolNameValue, callID, tokens, previewTokens, threshold)
	if maxMB > 0 && count%16 == 1 {
		archive.Prune(int64(maxMB) * 1024 * 1024)
	}
	p.setStatus(ctx, st)
	content := []any{map[string]any{"type": "text", "text": preview}}
	reply := map[string]any{"content": content, "isError": isError}
	if details, ok := data["details"]; ok {
		reply["details"] = details
	}
	if sc, ok := data["structuredContent"]; ok {
		reply["structuredContent"] = sc
	}
	return reply, nil
}

func (p *plugin) record(ctx sdk.Context, st *sessionState, usable, rawWindow, reserve, total, after int, cuts []Cut, settings Settings, guard string, economySkipped bool) {
	start := ResolveStart(usable, settings)
	pressure := ResolvePressure(usable, start, settings)
	guardSpans := settings.GuardUserSpans
	if guardSpans < 0 {
		if total < pressure {
			guardSpans = 1
		} else {
			guardSpans = 0
		}
	}
	saved := 0
	for _, cut := range cuts {
		saved += cut.Tokens - cut.CardTokens
	}
	p.mu.Lock()
	st.requests++
	st.cardsLast = len(cuts)
	st.savedLast = saved
	st.totalLast = total
	st.afterLast = after
	st.windowLast = usable
	st.rawWindow = rawWindow
	st.reserveLast = reserve
	st.startLast = start
	st.pressureLast = pressure
	st.guardLast = guardSpans
	st.guard = guard
	st.economyLast = economySkipped
	st.compactionEnabled = LoadCompactionConfig(p.agentDir).Enabled
	freshCards := 0
	freshSaved := 0
	for _, cut := range cuts {
		if !st.cutIDs[cut.ToolCallID] {
			freshCards++
			freshSaved += cut.Tokens - cut.CardTokens
		}
		st.cutIDs[cut.ToolCallID] = true
	}
	st.cardsTotal += freshCards
	st.l2SavedTotal += freshSaved
	p.mu.Unlock()
	p.saveCounters(st)
	p.setStatus(ctx, st)
}

func (p *plugin) onBeforeCompact(ctx sdk.Context, data map[string]any) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			result, err = nil, nil
		}
	}()
	reason, _ := data["reason"].(string)
	if reason != "threshold" {
		return nil, nil
	}
	st := p.state(ctx)
	p.mu.Lock()
	enabled := p.settings.Enabled && st.enabled && !st.frozen && !p.settings.Lean && !st.lean
	p.mu.Unlock()
	if !enabled {
		return nil, nil
	}
	usage, uerr := ctx.GetContextUsage()
	if uerr != nil || usage == nil || usage.ContextWindow <= 0 || usage.Tokens == nil {
		return nil, nil
	}
	provider, modelID := "", ""
	if info, ierr := ctx.GetModelInfo(); ierr == nil && info != nil {
		provider, modelID = info.Provider, info.ID
	}
	compaction := LoadCompactionConfig(p.agentDir)
	usable := compaction.UsableWindow(usage.ContextWindow, provider, modelID)
	p.mu.Lock()
	st.compactionEnabled = compaction.Enabled
	st.compactionConfigErr = compaction.Error
	p.mu.Unlock()

	var last map[string]any
	entries, _ := data["branchEntries"].([]any)
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		message, _ := entry["message"].(map[string]any)
		if message == nil {
			continue
		}
		if role, _ := message["role"].(string); role == "assistant" {
			last = message
		}
	}
	if last == nil {
		return nil, nil
	}
	if stop, _ := last["stopReason"].(string); stop != "length" {
		return nil, nil
	}
	var textParts, thinkingParts []string
	if blocks, ok := last["content"].([]any); ok {
		for _, raw := range blocks {
			block, _ := raw.(map[string]any)
			if block == nil {
				continue
			}
			switch kind, _ := block["type"].(string); kind {
			case "text":
				if text, ok := block["text"].(string); ok {
					textParts = append(textParts, text)
				}
			case "thinking":
				if text, ok := block["thinking"].(string); ok {
					thinkingParts = append(thinkingParts, text)
				}
			}
		}
	}
	thinkingLen := 0
	for _, part := range thinkingParts {
		thinkingLen += utf8.RuneCountInString(part)
	}
	if thinkingLen >= 1000 || utf8.RuneCountInString(strings.TrimSpace(strings.Join(textParts, ""))) >= 64 {
		return nil, nil
	}
	// A length stop with almost nothing written is often a spurious context
	// reading: if the real projection still has room, do not summarize now.
	projection, perr := ctx.SessionManager().BuildSessionProjection()
	if perr != nil {
		return nil, nil
	}
	estimated := TotalTokens(projectionMessages(projection))
	overhead := usable * 8 / 100
	if overhead > 8000 {
		overhead = 8000
	}
	if estimated+overhead >= usable*85/100 {
		return nil, nil
	}
	p.mu.Lock()
	st.deferredCompactions++
	p.mu.Unlock()
	p.saveCounters(st)
	p.debugf(p.settings, "session_before_compact deferred: phantom length stop, estimated=%d usable=%d", estimated, usable)
	p.setStatus(ctx, st)
	return map[string]any{"cancel": true}, nil
}

func projectionMessages(projection sdk.SessionProjection) []any {
	var out []any
	for _, entry := range projection.Entries {
		for _, message := range entry.Messages {
			out = append(out, message)
		}
	}
	if len(out) == 0 {
		for _, message := range projection.Messages {
			out = append(out, message)
		}
	}
	return out
}

func (p *plugin) onCompact(ctx sdk.Context, _ map[string]any) (any, error) {
	st := p.state(ctx)
	p.mu.Lock()
	if p.settings.Lean || st.lean {
		p.mu.Unlock()
		return nil, nil
	}
	st.nativeCompactions++
	st.savedLast = 0
	st.guard = ""
	st.activeCards = 0
	p.mu.Unlock()
	p.saveCounters(st)
	p.setStatus(ctx, st)
	return nil, nil
}

func (p *plugin) onCompactFailed(ctx sdk.Context, _ map[string]any) (any, error) {
	st := p.state(ctx)
	p.mu.Lock()
	if p.settings.Lean || st.lean {
		p.mu.Unlock()
		return nil, nil
	}
	st.compactFailed++
	p.mu.Unlock()
	p.saveCounters(st)
	return nil, nil
}

func (p *plugin) setStatus(ctx sdk.Context, st *sessionState) {
	p.mu.Lock()
	if !st.showStatus {
		changed := st.status != ""
		st.status = ""
		p.mu.Unlock()
		if changed {
			ctx.ClearStatus(statusKey)
		}
		return
	}
	text := p.statusTextLocked(st)
	changed := text != st.status
	st.status = text
	p.mu.Unlock()
	if changed {
		ctx.SetStatus(statusKey, text)
	}
}

func (p *plugin) statusTextLocked(st *sessionState) string {
	if !p.settings.Enabled {
		return "penro-loop-pig: disabled (env)"
	}
	if !st.enabled {
		return "penro-loop-pig: disabled"
	}
	if st.frozen {
		return fmt.Sprintf("penro-loop-pig: frozen · %d archived", len(st.cutIDs))
	}
	if p.settings.Lean || st.lean {
		if st.ingressCount == 0 {
			return "penro-loop-pig: lean (L1 only)"
		}
		return fmt.Sprintf("penro-loop-pig: lean (L1 only) · L1 %d offloads · saved ~%d tok", st.ingressCount, st.ingressSaved)
	}
	if st.windowLast <= 0 {
		if st.ingressCount == 0 && st.cardsTotal == 0 {
			return "penro-loop-pig: ready"
		}
		return fmt.Sprintf("penro-loop-pig: L1 %d · L2 %d cuts · saved ~%d tok (restored)",
			st.ingressCount, st.cardsTotal, st.ingressSaved+st.l2SavedTotal)
	}
	active := st.cardsLast
	if active == 0 {
		active = st.activeCards
	}
	text := fmt.Sprintf("penro-loop-pig: L1 %d · L2 %d cuts · saved ~%d tok · ctx %d/%d",
		st.ingressCount, active, st.ingressSaved+st.savedLast, st.totalLast, st.windowLast)
	if st.guard != "" {
		text += " · append-only:" + st.guard
	}
	if st.economyLast {
		text += " · econ skip"
	}
	return text
}

func (p *plugin) statusReportLocked(st *sessionState) string {
	var b strings.Builder
	b.WriteString("penro-loop-pig: ")
	switch {
	case !p.settings.Enabled:
		b.WriteString("disabled by PENRO_PIG_ENABLED")
	case !st.enabled:
		b.WriteString("disabled in this session")
	case st.frozen:
		b.WriteString("frozen (no new offloads or cuts; archived outputs stay readable)")
	default:
		b.WriteString("enabled")
	}
	fmt.Fprintf(&b, " · ingress %v · append-only guard %s · economic guard %s\n", p.settings.Ingress, p.settings.AppendOnlyGuard, p.settings.EconomicGuard)
	if p.settings.Lean || st.lean {
		fmt.Fprintf(&b, "mode: lean (L1 only; L2 planning and compaction hooks skipped)\n")
	}
	fmt.Fprintf(&b, "session: %s\narchive: %s (%d archived ids, %d bytes)\n", st.id, st.archive.Dir(), len(st.cutIDs), st.archive.Bytes())
	fmt.Fprintf(&b, "totals: L1 %d offloads ~%d tokens · L2 %d cards ~%d tokens (persisted; boundary edits %d, ~%d tokens)\n",
		st.ingressCount, st.ingressSaved, st.cardsTotal, st.l2SavedTotal, st.boundaryCuts, st.boundarySaved)
	if st.requests > 0 {
		fmt.Fprintf(&b, "last request: L2 %d cuts, saved ~%d tokens, ctx %d -> %d / %d usable (raw window %d, reserve %d)\n",
			st.cardsLast, st.savedLast, st.totalLast, st.afterLast, st.windowLast, st.rawWindow, st.reserveLast)
		fmt.Fprintf(&b, "L1 ingress: %d offloads, saved ~%d tokens (last %d)\n", st.ingressCount, st.ingressSaved, st.ingressLast)
		fmt.Fprintf(&b, "thresholds: start %d, pressure %d, guard user spans %d, keep rounds %d, min cut %d tokens, ingress min %d tokens\n",
			st.startLast, st.pressureLast, st.guardLast, p.settings.KeepRounds, p.settings.ChunkMin, p.settings.IngressMinTokens)
		fmt.Fprintf(&b, "L2 tuning: recut growth %d tokens, growth base %d, economic horizon %d, economics skipped %d (last request: %v)\n",
			p.settings.RecutGrowth, st.growthBase, p.settings.EconomicHorizon, st.economySkipped, st.economyLast)
	}
	fmt.Fprintf(&b, "native compaction: enabled=%v (deferred %d, ran %d, failed %d)%s\n",
		st.compactionEnabled, st.deferredCompactions, st.nativeCompactions, st.compactFailed, errSuffix(st.compactionConfigErr))
	if st.guard != "" {
		fmt.Fprintf(&b, "append-only guard active: %s (old messages left untouched)\n", st.guard)
	}
	fmt.Fprintf(&b, "requests seen: %d\n", st.requests)
	return b.String()
}

func errSuffix(err string) string {
	if err == "" {
		return ""
	}
	return " · settings error: " + err
}

func (p *plugin) command(ctx sdk.Context, args string) error {
	st := p.state(ctx)
	cmd := strings.ToLower(strings.Join(strings.Fields(args), " "))
	compaction := LoadCompactionConfig(p.agentDir)
	p.mu.Lock()
	st.compactionEnabled = compaction.Enabled
	st.compactionConfigErr = compaction.Error
	p.mu.Unlock()
	switch cmd {
	case "", "status":
		p.mu.Lock()
		msg := p.statusReportLocked(st)
		p.mu.Unlock()
		ctx.Notify(msg, "info")
	case "lean":
		p.mu.Lock()
		on := st.lean
		p.mu.Unlock()
		state := "off"
		if on {
			state = "on"
		}
		ctx.Notify("penro-loop-pig lean mode: "+state+" (/penro lean on|off; env PENRO_PIG_LEAN=1 skips registering L2 hooks entirely)", "info")
	case "lean on":
		p.mu.Lock()
		st.lean = true
		st.status = ""
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig lean mode on: L1 ingress only; L2 cuts and compaction hooks are skipped.", "info")
	case "lean off":
		if p.settings.Lean {
			ctx.Notify("penro-loop-pig lean mode is forced by PENRO_PIG_LEAN/PENRO_PIG_MODE at startup; remove the env and restart to enable L2.", "warning")
			break
		}
		p.mu.Lock()
		st.lean = false
		st.status = ""
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig lean mode off: L1 + L2 enabled.", "info")
	case "freeze":
		p.mu.Lock()
		st.frozen = true
		st.status = ""
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig frozen: no new offloads or cuts; archived outputs stay readable. /penro unfreeze to resume.", "info")
	case "unfreeze":
		p.mu.Lock()
		st.frozen = false
		st.status = ""
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig unfrozen.", "info")
	case "enable":
		p.mu.Lock()
		st.enabled = true
		st.status = ""
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig enabled for this session.", "info")
	case "disable":
		p.mu.Lock()
		st.enabled = false
		st.status = ""
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig disabled for this session; existing archives stay readable.", "info")
	case "statusbar", "status-bar":
		p.mu.Lock()
		visible := st.showStatus
		p.mu.Unlock()
		state := "off"
		if visible {
			state = "on"
		}
		ctx.Notify("penro-loop-pig status bar: "+state+" (/penro statusbar on|off)", "info")
	case "statusbar on", "status-bar on":
		p.mu.Lock()
		st.showStatus = true
		st.status = ""
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig status bar shown for this session.", "info")
	case "statusbar off", "status-bar off":
		p.mu.Lock()
		st.showStatus = false
		p.mu.Unlock()
		ctx.Notify("penro-loop-pig status bar hidden for this session.", "info")
	case "help":
		ctx.Notify("Usage: /penro status | lean on|off | statusbar on|off | freeze | unfreeze | enable | disable | help (/live-compact is an alias)\n"+
			"penro-loop-pig offloads long tool results into penro-pig-checkpoint cards before they reach the model (L1) "+
			"and condenses old completed tool results in the outgoing context (L2). Originals are archived and readable "+
			"with the penro_context tool (read/find/list). Native compaction stays as the fallback.", "info")
	default:
		ctx.Notify("Unknown /penro command: "+cmd+" (try /penro help)", "warning")
	}
	p.setStatus(ctx, st)
	return nil
}

func intParam(params map[string]any, name string, def int) int {
	value, ok := params[name]
	if !ok || value == nil {
		return def
	}
	switch v := value.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func (p *plugin) toolExecute(ctx sdk.Context, params map[string]any) (any, error) {
	st := p.state(ctx)
	action, _ := params["action"].(string)
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case "read":
		target, _ := params["target"].(string)
		if strings.TrimSpace(target) == "" {
			target, _ = params["toolCallId"].(string)
		}
		target = strings.TrimSpace(target)
		if target == "" {
			return nil, sdk.NewToolError("penro_context read needs target: the toolCallId shown on a penro-pig-checkpoint card")
		}
		offset := intParam(params, "offset", 1)
		limit := intParam(params, "limit", 200)
		text, totalLines, path, err := st.archive.Read(target, offset, limit)
		if err != nil {
			return nil, sdk.NewToolError(fmt.Sprintf("penro_context: %v (archive %s)", err, st.archive.Dir()))
		}
		if offset < 1 {
			offset = 1
		}
		header := fmt.Sprintf("toolCallId %s · %d lines total · from line %d (%s)\n", target, totalLines, offset, path)
		return sdk.ToolResult{
			Content: header + text,
			Details: map[string]any{"toolCallId": target, "lines": totalLines, "path": path},
		}, nil
	case "find":
		query, _ := params["query"].(string)
		if query == "" {
			return nil, sdk.NewToolError("penro_context find needs query: text to search in this session's archived outputs")
		}
		limit := intParam(params, "limit", findDefaultMax)
		ignoreCase, _ := params["ignoreCase"].(bool)
		useRegex, _ := params["regex"].(bool)
		hits, ferr := st.archive.FindQuery(query, limit, ignoreCase, useRegex)
		if ferr != nil {
			return nil, sdk.NewToolError("penro_context find: " + ferr.Error())
		}
		if len(hits) == 0 {
			return sdk.ToolResult{
				Content: "No archived output matched " + strconv.Quote(query) + ". Archive: " + st.archive.Dir(),
				Details: map[string]any{"hits": 0},
			}, nil
		}
		var b strings.Builder
		for _, hit := range hits {
			name := hit.ToolName
			if name == "" {
				name = "tool"
			}
			fmt.Fprintf(&b, "%s (%s) L%d: %s\n", hit.ToolCallID, name, hit.Line, hit.Preview)
		}
		return sdk.ToolResult{
			Content: b.String(),
			Details: map[string]any{"hits": len(hits)},
		}, nil
	case "list":
		metas := st.archive.List()
		if len(metas) == 0 {
			return sdk.ToolResult{Content: "No archived outputs in this session yet. Archive: " + st.archive.Dir()}, nil
		}
		var b strings.Builder
		for _, meta := range metas {
			name := meta.ToolName
			if name == "" {
				name = "tool"
			}
			fmt.Fprintf(&b, "%s · %s · %d lines · ~%d tokens\n", meta.ToolCallID, name, meta.Lines, meta.Tokens)
		}
		return sdk.ToolResult{Content: b.String(), Details: map[string]any{"archived": len(metas)}}, nil
	default:
		return nil, sdk.NewToolError("penro_context action must be read, find or list")
	}
}

// debugf writes a diagnostic line to stderr when PENRO_PIG_DEBUG is on.
func (p *plugin) debugf(settings Settings, format string, args ...any) {
	if !settings.Debug {
		return
	}
	fmt.Fprintf(os.Stderr, "penro-loop-pig: "+format+"\n", args...)
}

// ingressThreshold is the L1 offload threshold. Unless explicitly pinned by
// PENRO_PIG_INGRESS_MIN_TOKENS, it lowers as the context fills: half at 50% of
// the usable window, a quarter (min 1500 tokens) at 75%.
func (p *plugin) ingressThreshold(ctx sdk.Context, settings Settings) int {
	base := settings.IngressMinTokens
	if base <= 0 {
		base = 6000
	}
	if settings.IngressMinExplicit {
		return base
	}
	usage, err := ctx.GetContextUsage()
	if err != nil || usage == nil || usage.ContextWindow <= 0 || usage.Tokens == nil {
		return base
	}
	provider, modelID := "", ""
	if info, ierr := ctx.GetModelInfo(); ierr == nil && info != nil {
		provider, modelID = info.Provider, info.ID
	}
	compaction := LoadCompactionConfig(p.agentDir)
	usable := compaction.UsableWindow(usage.ContextWindow, provider, modelID)
	if usable <= 0 {
		return base
	}
	ratio := float64(*usage.Tokens) / float64(usable)
	switch {
	case ratio >= 0.75:
		base = base / 4
	case ratio >= 0.5:
		base = base / 2
	}
	if base < 1500 {
		base = 1500
	}
	return base
}
