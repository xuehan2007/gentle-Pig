// SPDX-License-Identifier: MIT
//
// Persistent L2 cuts through the host's native context_edit projection
// (aligned with pi-live-compact's turn_end boundary): instead of only
// rewriting the outgoing message list in the context hook, propose
// context_edit entries at turn_end so the cut survives reloads, forks and
// native compaction. The context hook stays as a fallback for hosts without
// boundary support and applies the same cache/threshold planning.

package penroloop

import (
	"errors"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// boundaryContext turns turn_end's context preview entries into the flat
// message slice PlanCuts expects and maps each tool result's toolCallId to
// the session entry id the context_edit must target.
func boundaryContext(data map[string]any) (messages []any, targets map[string]string, ok bool) {
	targets = map[string]string{}
	preview, _ := data["context"].(map[string]any)
	if preview == nil {
		return nil, nil, false
	}
	rawEntries, ok := preview["contextEntries"].([]any)
	if !ok {
		return nil, nil, false
	}
	for _, raw := range rawEntries {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		sourceID := ""
		if source, ok := entry["sourceEntry"].(map[string]any); ok {
			sourceID, _ = source["id"].(string)
		}
		msgs, _ := entry["messages"].([]any)
		for _, rawMessage := range msgs {
			messages = append(messages, rawMessage)
			message, _ := rawMessage.(map[string]any)
			if message == nil || sourceID == "" {
				continue
			}
			if role, _ := message["role"].(string); role == "toolResult" {
				if id, _ := message["toolCallId"].(string); id != "" {
					if _, exists := targets[id]; !exists {
						targets[id] = sourceID
					}
				}
			}
		}
	}
	return messages, targets, true
}

// contextEditDrafts builds the context_edit boundary drafts for accepted cuts.
func countCardMessages(messages []any) int {
	count := 0
	for _, raw := range messages {
		message := asMap(raw)
		if message == nil {
			continue
		}
		if role, _ := message["role"].(string); role == "toolResult" && isCard(message["content"]) {
			count++
		}
	}
	return count
}

func contextEditDrafts(cuts []Cut, targets map[string]string) ([]any, []Cut) {
	var drafts []any
	var accepted []Cut
	for _, cut := range cuts {
		target := targets[cut.ToolCallID]
		if target == "" {
			continue
		}
		content := make([]any, 0, len(cut.Images)+1)
		content = append(content, cut.Images...)
		content = append(content, map[string]any{"type": "text", "text": cut.CardText})
		drafts = append(drafts, map[string]any{
			"type":     "context_edit",
			"targetId": target,
			"replacement": map[string]any{
				"content": content,
			},
		})
		accepted = append(accepted, cut)
	}
	return drafts, accepted
}

// onTurnEnd proposes persistent context_edit entries for L2 cuts. It is
// fail-closed: any missing field, guard hit or archive failure leaves the
// session untouched. Existing boundary drafts from other extensions are kept
// in order.
func (p *plugin) onTurnEnd(ctx sdk.Context, data map[string]any) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			result, err = nil, nil
		}
	}()
	if data == nil {
		return nil, nil
	}
	st := p.state(ctx)
	p.mu.Lock()
	settings := p.settings
	enabled := settings.Enabled && st.enabled && !st.frozen && !settings.Lean && !st.lean
	archive := st.archive
	cache := st.cache
	savedPrev := st.savedLast
	p.mu.Unlock()
	if !enabled {
		return nil, nil
	}
	if outcome, _ := data["outcome"].(string); outcome != "" && outcome != "completed" {
		return nil, nil
	}
	if message, _ := data["message"].(map[string]any); message != nil {
		if stop, _ := message["stopReason"].(string); stop == "length" {
			return nil, nil
		}
	}
	messages, targets, ok := boundaryContext(data)
	if !ok || len(messages) == 0 || len(targets) == 0 {
		return nil, nil
	}
	guard := AppendOnlyReason(settings.AppendOnlyGuard, messages)
	if guard != "" {
		p.mu.Lock()
		st.guard = guard
		p.mu.Unlock()
		p.setStatus(ctx, st)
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

	total := 0
	if reported > 0 {
		total = reported + savedPrev
	}
	if estimate := TotalTokensCached(messages, cache); estimate > total {
		total = estimate
	}
	p.mu.Lock()
	growthBase := st.growthBase
	p.mu.Unlock()

	all := PlanCutsCached(messages, total, usable, settings, archive.Path, cache, archive.Has)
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
	cuts := existing
	economySkipped := false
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
			earliest := len(messages)
			for _, c := range fresh {
				savedFresh += c.Tokens - c.CardTokens
				if c.Index < earliest {
					earliest = c.Index
				}
			}
			suffix := 0
			if earliest < len(messages) {
				suffix = TotalTokens(messages[earliest:])
			}
			if !EconomicallyWorth(pricing, savedFresh, suffix, settings.EconomicHorizon) {
				allow = false
				economySkipped = true
			}
		}
		if allow {
			cuts = append(cuts, fresh...)
		}
	}
	drafts, accepted := contextEditDrafts(cuts, targets)
	if len(accepted) == 0 {
		if economySkipped {
			p.mu.Lock()
			st.economySkipped++
			st.economyLast = true
			p.mu.Unlock()
			p.saveCounters(st)
			p.setStatus(ctx, st)
		}
		return nil, nil
	}
	for _, cut := range accepted {
		if err := archive.Store(cut); err != nil {
			return nil, errors.New("archive failed")
		}
	}
	// Existing transient cuts were already counted by the context hook; only
	// count cuts first applied here.
	freshAdded := 0
	saved := 0
	p.mu.Lock()
	for _, cut := range accepted {
		if !st.cutIDs[cut.ToolCallID] {
			freshAdded++
			saved += cut.Tokens - cut.CardTokens
			st.cardsTotal++
			st.l2SavedTotal += cut.Tokens - cut.CardTokens
		}
		st.cutIDs[cut.ToolCallID] = true
	}
	st.boundaryCuts += len(accepted)
	st.boundarySaved += saved
	st.cardsLast = len(accepted)
	st.activeCards = countCardMessages(messages) + len(accepted)
	st.savedLast = 0 // persisted projection; context hook no longer needs savedPrev
	st.totalLast = total
	st.afterLast = total - saved
	if st.afterLast < 0 {
		st.afterLast = 0
	}
	st.windowLast = usable
	st.rawWindow = window
	st.reserveLast = reserve
	st.growthBase = st.afterLast
	st.economyLast = economySkipped
	st.compactionEnabled = compaction.Enabled
	st.compactionConfigErr = compaction.Error
	p.mu.Unlock()
	p.saveCounters(st)
	p.setStatus(ctx, st)
	p.debugf(settings, "turn_end context_edit: accepted=%d fresh=%d saved=%d total=%d after=%d", len(accepted), freshAdded, saved, total, total-saved)

	var existingEntries []any
	if raw, ok := data["entries"].([]any); ok {
		existingEntries = append(existingEntries, raw...)
	}
	return map[string]any{"entries": append(existingEntries, drafts...)}, nil
}
