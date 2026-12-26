package penroloop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanCacheAndTotals(t *testing.T) {
	big := strings.Repeat("result line\n", 3000)
	messages := []any{
		msg("user", "task 1"),
		assistantCall("call-cache", "bash"),
		toolResult("call-cache", "bash", big, false),
		msg("assistant", "done"),
		msg("user", "task 2"),
	}
	cache := newPlanCache()
	if got, want := TotalTokensCached(messages, cache), TotalTokens(messages); got != want {
		t.Fatalf("cached total = %d, want %d", got, want)
	}
	if _, ok := cache.get("call-cache"); !ok {
		t.Fatal("token cache entry missing")
	}
	st := DefaultSettings()
	st.StartTokens = 1000
	st.PressureTokens = 1000000
	st.GuardUserSpans = 0
	st.ExplicitKeep = true
	st.KeepRounds = 0
	archivePath := func(id string) string { return "archive/" + id + ".txt" }
	first := PlanCutsCached(messages, 5000, 100000, st, archivePath, cache, func(string) bool { return false })
	if len(first) != 1 || first[0].ToolCallID != "call-cache" || first[0].Text == "" {
		t.Fatalf("first cuts = %v", cutIDs(first))
	}
	entry, ok := cache.get("call-cache")
	if !ok || !entry.CardKnown || entry.Card == "" || entry.Tokens <= 0 {
		t.Fatalf("card cache entry = %+v, ok=%v", entry, ok)
	}
	second := PlanCutsCached(messages, 5000, 100000, st, archivePath, cache, func(string) bool { return true })
	if len(second) != 1 || second[0].CardText != first[0].CardText || second[0].Tokens != first[0].Tokens {
		t.Fatalf("second cuts differ: %v", cutIDs(second))
	}
	if second[0].Text != "" {
		t.Fatal("archived cached cut should not re-extract its original text")
	}
	// If the archive vanished, the cached card still works and text is read
	// again so it can be re-archived.
	third := PlanCutsCached(messages, 5000, 100000, st, archivePath, cache, func(string) bool { return false })
	if len(third) != 1 || third[0].Text != big {
		t.Fatal("missing archive should restore original text for cached cut")
	}
}

func TestCountersPersistAndRestore(t *testing.T) {
	root := t.TempDir()
	archive := NewArchive(root, "session-counters")
	body := strings.Repeat("x", 5000)
	if err := archive.Store(Cut{ToolCallID: "archived-call", ToolName: "bash", Text: body, Tokens: EstimateTokens(body)}); err != nil {
		t.Fatal(err)
	}
	p := &plugin{}
	st := &sessionState{
		id:           "session-counters",
		archive:      archive,
		cutIDs:       map[string]bool{"archived-call": true},
		ingressCount: 3,
		ingressSaved: 900,
		l2SavedTotal: 700,
		cardsTotal:   2,
		requests:     5,
		economySkipped: 1,
	}
	p.saveCounters(st)
	data, err := os.ReadFile(filepath.Join(archive.Dir(), countersFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"l2SavedTotal": 700`) {
		t.Fatalf("counters file = %s", data)
	}
	restored := &sessionState{
		id:      "session-counters",
		archive: archive,
		cache:   newPlanCache(),
		cutIDs:  map[string]bool{},
	}
	restoreSession(restored)
	if !restored.cutIDs["archived-call"] {
		t.Fatal("archived cut id not restored")
	}
	if restored.ingressCount != 3 || restored.ingressSaved != 900 || restored.l2SavedTotal != 700 || restored.cardsTotal != 2 || restored.requests != 5 || restored.economySkipped != 1 {
		t.Fatalf("restored counters = %+v", restored)
	}
}

func TestFindCacheReusesAndInvalidates(t *testing.T) {
	root := t.TempDir()
	archive := NewArchive(root, "session-find-cache")
	body := "line one needle here\nline two\n" + strings.Repeat("filler\n", 2000)
	if err := archive.Store(Cut{ToolCallID: "call-find", ToolName: "bash", Text: body}); err != nil {
		t.Fatal(err)
	}
	hits, err := archive.FindQuery("needle", 5, false, false)
	if err != nil || len(hits) != 1 || hits[0].Line != 1 {
		t.Fatalf("first find = %v %v", hits, err)
	}
	if len(archive.findCache) != 1 {
		t.Fatalf("find cache entries = %d", len(archive.findCache))
	}
	// A second search hits the cache (same body pointer content).
	hits, err = archive.FindQuery("needle", 5, false, false)
	if err != nil || len(hits) != 1 {
		t.Fatalf("second find = %v %v", hits, err)
	}
	// Rewriting the archive body changes its size/stamp, so the cache refreshes.
	entries, _ := os.ReadDir(archive.Dir())
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".txt") {
			path := filepath.Join(archive.Dir(), entry.Name())
			if err := os.WriteFile(path, []byte("changed needle\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	hits, err = archive.FindQuery("changed", 5, false, false)
	if err != nil || len(hits) != 1 {
		t.Fatalf("find after rewrite = %v %v", hits, err)
	}
}
