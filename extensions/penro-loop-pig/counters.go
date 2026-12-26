// SPDX-License-Identifier: MIT
//
// Persisted per-session counters: totals survive resuming or reloading a
// session, so `/penro status` does not start from zero after a restart. The
// file is small (bounded read/write) and lives inside the session's archive
// directory; it never affects compression decisions.

package penroloop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const (
	countersFile     = "counters.json"
	maxCountersBytes = 64 * 1024
)

type persistedCounters struct {
	Version             int `json:"version"`
	IngressCount        int `json:"ingressCount"`
	IngressSaved        int `json:"ingressSaved"`
	L2SavedTotal        int `json:"l2SavedTotal"`
	CardsTotal          int `json:"cardsTotal"`
	Requests            int `json:"requests"`
	DeferredCompactions int `json:"deferredCompactions"`
	NativeCompactions   int `json:"nativeCompactions"`
	CompactFailed       int `json:"compactFailed"`
	EconomySkipped      int `json:"economySkipped"`
	BoundaryCuts        int `json:"boundaryCuts,omitempty"`
	BoundarySaved       int `json:"boundarySaved,omitempty"`
}

// restoreSession loads the archive's known cut ids and the persisted counters
// when a session state is created (fresh start, resume or reload).
func restoreSession(st *sessionState) {
	if st == nil || st.archive == nil {
		return
	}
	for _, meta := range st.archive.List() {
		if meta.ToolCallID != "" {
			st.cutIDs[meta.ToolCallID] = true
		}
	}
	data, err := os.ReadFile(filepath.Join(st.archive.Dir(), countersFile))
	if err != nil || len(data) > maxCountersBytes {
		return
	}
	var counters persistedCounters
	if json.Unmarshal(data, &counters) != nil || counters.Version != 1 {
		return
	}
	if counters.IngressCount > 0 {
		st.ingressCount = counters.IngressCount
	}
	if counters.IngressSaved > 0 {
		st.ingressSaved = counters.IngressSaved
	}
	if counters.L2SavedTotal > 0 {
		st.l2SavedTotal = counters.L2SavedTotal
	}
	if counters.CardsTotal > 0 {
		st.cardsTotal = counters.CardsTotal
	}
	if counters.Requests > 0 {
		st.requests = counters.Requests
	}
	if counters.DeferredCompactions > 0 {
		st.deferredCompactions = counters.DeferredCompactions
	}
	if counters.NativeCompactions > 0 {
		st.nativeCompactions = counters.NativeCompactions
	}
	if counters.CompactFailed > 0 {
		st.compactFailed = counters.CompactFailed
	}
	if counters.EconomySkipped > 0 {
		st.economySkipped = counters.EconomySkipped
	}
	if counters.BoundaryCuts > 0 {
		st.boundaryCuts = counters.BoundaryCuts
	}
	if counters.BoundarySaved > 0 {
		st.boundarySaved = counters.BoundarySaved
	}
}

// saveCounters writes the session totals when its archive directory already
// exists (an idle session with no archive writes nothing).
func (p *plugin) saveCounters(st *sessionState) {
	if st == nil || st.archive == nil {
		return
	}
	dir := st.archive.Dir()
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return
	}
	p.mu.Lock()
	data := persistedCounters{
		Version:             1,
		IngressCount:        st.ingressCount,
		IngressSaved:        st.ingressSaved,
		L2SavedTotal:        st.l2SavedTotal,
		CardsTotal:          st.cardsTotal,
		Requests:            st.requests,
		DeferredCompactions: st.deferredCompactions,
		NativeCompactions:   st.nativeCompactions,
		CompactFailed:       st.compactFailed,
		EconomySkipped:      st.economySkipped,
		BoundaryCuts:        st.boundaryCuts,
		BoundarySaved:       st.boundarySaved,
	}
	p.mu.Unlock()
	text, err := json.MarshalIndent(data, "", "  ")
	if err != nil || len(text) > maxCountersBytes {
		return
	}
	tmp := filepath.Join(dir, fmt.Sprintf("counters.%d.tmp", os.Getpid()))
	if err := os.WriteFile(tmp, append(text, '\n'), 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, filepath.Join(dir, countersFile)); err != nil {
		_ = os.Remove(tmp)
	}
}
