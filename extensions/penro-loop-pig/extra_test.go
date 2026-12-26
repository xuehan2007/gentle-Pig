package penroloop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func assistantWithAPI(api, model string, blocks []any) map[string]any {
	return map[string]any{"role": "assistant", "api": api, "model": model, "content": blocks}
}

func TestAppendOnlyGuard(t *testing.T) {
	plain := []any{assistantWithAPI("openai-completions", "deepseek-v4.1-flash", []any{
		map[string]any{"type": "thinking", "thinking": "hmm", "thinkingSignature": "reasoning_content"},
		map[string]any{"type": "text", "text": "hi"},
	})}
	if reason := AppendOnlyReason("auto", plain); reason != "" {
		t.Fatalf("plain openai-completions reasoning should not be protected: %q", reason)
	}
	if reason := AppendOnlyReason("on", plain); reason != "forced" {
		t.Fatalf("guard on should force: %q", reason)
	}
	if reason := AppendOnlyReason("off", plain); reason != "" {
		t.Fatalf("guard off should skip: %q", reason)
	}
	signed := []any{assistantWithAPI("anthropic-messages", "claude", []any{
		map[string]any{"type": "thinking", "thinking": "x", "thinkingSignature": "sig-abc"},
	})}
	if reason := AppendOnlyReason("auto", signed); reason != "protected-replay" {
		t.Fatalf("signed thinking = %q", reason)
	}
	redacted := []any{assistantWithAPI("anthropic-messages", "claude", []any{
		map[string]any{"type": "redacted_thinking", "data": "opaque"},
	})}
	if reason := AppendOnlyReason("auto", redacted); reason != "protected-replay" {
		t.Fatalf("redacted thinking = %q", reason)
	}
	google := []any{assistantWithAPI("google-generative-ai", "gemini", []any{
		map[string]any{"type": "text", "text": "answer", "textSignature": "ts"},
	})}
	if reason := AppendOnlyReason("auto", google); reason != "protected-replay" {
		t.Fatalf("google text signature = %q", reason)
	}
	details := []any{assistantWithAPI("openai-completions", "m", []any{
		map[string]any{"type": "thinking", "thinking": "x", "reasoning_details": []any{
			map[string]any{"data": "encrypted"},
		}},
	})}
	if reason := AppendOnlyReason("auto", details); reason != "protected-replay" {
		t.Fatalf("reasoning_details = %q", reason)
	}
	responses := []any{assistantWithAPI("openai-responses", "gpt-6.2", []any{
		map[string]any{"type": "text", "text": "hi"},
	})}
	if reason := AppendOnlyReason("auto", responses); reason != "responses" {
		t.Fatalf("gpt-6.2 responses = %q", reason)
	}
	oldModel := []any{assistantWithAPI("openai-responses", "gpt-5.4", []any{
		map[string]any{"type": "text", "text": "hi"},
	})}
	if reason := AppendOnlyReason("auto", oldModel); reason != "" {
		t.Fatalf("gpt-5.4 responses should be allowed: %q", reason)
	}
}

func TestIngressPreview(t *testing.T) {
	body := strings.Join([]string{
		strings.Repeat("head line\n", 30),
		"ERROR: something broke here\n",
		strings.Repeat("middle line\n", 800),
		strings.Repeat("tail line\n", 35),
	}, "")
	card := IngressText(CardInput{
		ToolName: "bash", ToolCallID: "call-7", Text: body,
		CallArguments: `{"command":"make"}`, BackupPath: `D:\a\b.txt`,
	})
	if !strings.HasPrefix(card, CardHeader) || !isCard([]any{textBlock(card)}) {
		t.Fatal("ingress preview must look like a card")
	}
	if !strings.Contains(card, "call-7") || !strings.Contains(card, "首个错误样例行") || !strings.Contains(card, "ERROR: something broke") {
		t.Fatalf("preview missing id/error: %.400s", card)
	}
	if !strings.Contains(card, `D:\\a\\b.txt`) {
		t.Fatalf("preview missing archive path: %.300s", card)
	}
	if EstimateTokens(card) >= EstimateTokens(body)/4 {
		t.Fatalf("preview not smaller: %d vs %d", EstimateTokens(card), EstimateTokens(body))
	}
}

func TestCompactionConfig(t *testing.T) {
	dir := t.TempDir()
	settings := `{"compaction":{"enabled":false,"reserveTokens":209716,"modelOverrides":{"magpie/auto/deepseek-v4.1-flash":{"reserveTokens":100000}}}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := LoadCompactionConfig(dir)
	if cfg.Enabled {
		t.Fatal("enabled should be false")
	}
	if cfg.ReserveFor("magpie", "auto/deepseek-v4.1-flash") != 100000 {
		t.Fatalf("override reserve = %d", cfg.ReserveFor("magpie", "auto/deepseek-v4.1-flash"))
	}
	if cfg.ReserveFor("other", "model") != 209716 {
		t.Fatalf("global reserve = %d", cfg.ReserveFor("other", "model"))
	}
	if got := cfg.UsableWindow(1048576, "other", "model"); got != 1048576-209716 {
		t.Fatalf("usable = %d", got)
	}
	if got := cfg.UsableWindow(1048576, "magpie", "auto/deepseek-v4.1-flash"); got != 1048576-100000 {
		t.Fatalf("override usable = %d", got)
	}
	empty := LoadCompactionConfig(t.TempDir())
	if !empty.Enabled || empty.ReserveFor("p", "m") != defaultReserveTokens {
		t.Fatalf("defaults = %+v", empty)
	}
	broken := t.TempDir()
	_ = os.WriteFile(filepath.Join(broken, "settings.json"), []byte("{"), 0o600)
	if cfg := LoadCompactionConfig(broken); cfg.Error == "" || !cfg.Enabled || cfg.ReserveFor("p", "m") != defaultReserveTokens {
		t.Fatalf("broken fallback = %+v", cfg)
	}
}

func TestArchivePruneAndVerify(t *testing.T) {
	root := t.TempDir()
	a := NewArchive(root, "session-x")
	makeCut := func(id string, n int) Cut {
		text := strings.Repeat("x", n)
		return Cut{ToolCallID: id, ToolName: "bash", Text: text, Tokens: EstimateTokens(text)}
	}
	for i, id := range []string{"old", "mid", "new"} {
		if err := a.Store(makeCut(id, 1000)); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(time.Duration(i-3) * time.Hour)
		_ = os.Chtimes(a.Path(id), ts, ts)
	}
	if removed := a.Prune(2500); removed != 1 {
		t.Fatalf("prune removed %d, want 1", removed)
	}
	if a.Has("old") || !a.Has("mid") || !a.Has("new") {
		t.Fatalf("unexpected remaining: old=%v mid=%v new=%v", a.Has("old"), a.Has("mid"), a.Has("new"))
	}
	if _, _, _, err := a.Read("mid", 1, 5); err != nil {
		t.Fatal(err)
	}
	// Corrupting the body must be refused by the sidecar checksum.
	if err := os.WriteFile(a.Path("mid"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := a.Read("mid", 1, 5); err == nil {
		t.Fatal("tampered archive should fail verification")
	}
}

func TestStructuredSummary(t *testing.T) {
	obj := `{"alpha":1,"beta":[{"name":"x"}]}`
	if s := StructuredSummary(obj, []string{obj}); !strings.HasPrefix(s, "JSON object keys:") || !strings.Contains(s, "alpha") {
		t.Fatalf("object summary = %q", s)
	}
	arr := `[{"id":1},{"id":2}]`
	if s := StructuredSummary(arr, []string{arr}); !strings.Contains(s, "JSON array (2)") {
		t.Fatalf("array summary = %q", s)
	}
	ndjson := `{"id":1,"name":"a"}` + "\n" + `{"id":2,"name":"b"}` + "\n" + `{"id":3,"name":"c"}`
	if s := StructuredSummary(ndjson, strings.Split(ndjson, "\n")); !strings.Contains(s, "NDJSON (3 records)") || !strings.Contains(s, "name") {
		t.Fatalf("ndjson summary = %q", s)
	}
	if s := StructuredSummary("plain text\nmore", []string{"plain text", "more"}); s != "" {
		t.Fatalf("plain text got summary %q", s)
	}
	// The L1 preview uses the structured summary for JSON output.
	card := IngressText(CardInput{ToolName: "bash", ToolCallID: "c1", Text: obj, BackupPath: `D:\x.txt`})
	if !strings.Contains(card, "JSON object keys:") {
		t.Fatalf("ingress preview missing JSON summary: %s", card)
	}
}

func TestEconomicGuard(t *testing.T) {
	cheapCache := ModelPricing{InputPerM: 0.15, CacheReadPerM: 0.003}
	if EconomicallyWorth(cheapCache, 10000, 100000, 10) {
		t.Fatal("cheap cache + huge rewrite suffix should not look worthwhile at horizon 10")
	}
	if !EconomicallyWorth(cheapCache, 10000, 1000, 10) {
		t.Fatal("small suffix rewrite should pay back")
	}
	expensiveCache := ModelPricing{InputPerM: 0.15, CacheReadPerM: 0.10}
	if !EconomicallyWorth(expensiveCache, 10000, 100000, 10) {
		t.Fatal("pricey cache read should make cuts worthwhile")
	}
	if !EconomicallyWorth(ModelPricing{}, 1, 999999, 1) {
		t.Fatal("missing pricing should allow cuts")
	}
	if EconomicallyWorth(cheapCache, 0, 10, 10) {
		t.Fatal("zero savings is never worthwhile")
	}
}

func TestHysteresisReady(t *testing.T) {
	if !HysteresisReady(false, 48000, 0, 8000, 713031) {
		t.Fatal("first cut should always be allowed")
	}
	if HysteresisReady(true, 49000, 42000, 8000, 713031) {
		t.Fatal("growth below margin should hold new cuts")
	}
	if !HysteresisReady(true, 51000, 42000, 8000, 713031) {
		t.Fatal("growth above margin should allow new cuts")
	}
	if !HysteresisReady(true, 50000, 42000, 8000, 45000) {
		t.Fatal("pressure line should always allow new cuts")
	}
	if !HysteresisReady(true, 50000, 42000, 0, 713031) {
		t.Fatal("growth 0 disables hysteresis")
	}
}

func TestFindQueryCaseAndRegex(t *testing.T) {
	a := NewArchive(t.TempDir(), "s")
	text := "Alpha Beta\nfoo-123 bar\ngamma\n"
	if err := a.Store(Cut{ToolCallID: "c1", ToolName: "bash", Text: text, Tokens: EstimateTokens(text)}); err != nil {
		t.Fatal(err)
	}
	if hits := a.Find("alpha", 10); len(hits) != 0 {
		t.Fatalf("default find should be case-sensitive: %+v", hits)
	}
	hits, err := a.FindQuery("alpha", 10, true, false)
	if err != nil || len(hits) != 1 || hits[0].Line != 1 {
		t.Fatalf("ignoreCase hits=%+v err=%v", hits, err)
	}
	hits, err = a.FindQuery(`foo-\d+`, 10, false, true)
	if err != nil || len(hits) != 1 || hits[0].Line != 2 {
		t.Fatalf("regex hits=%+v err=%v", hits, err)
	}
	if _, err := a.FindQuery(`(`, 10, false, true); err == nil {
		t.Fatal("invalid regex should error")
	}
}
