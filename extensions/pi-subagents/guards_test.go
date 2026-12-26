package pi_subagents

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoopDetectorRepeatsAndStale(t *testing.T) {
	start := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	d := newLoopDetector(start)
	for i := 0; i < loopRepeatCount-1; i++ {
		if msg := d.observe("same", start.Add(time.Duration(i)*2*time.Second)); msg != "" {
			t.Fatalf("stopped too early at %d: %s", i, msg)
		}
	}
	if msg := d.observe("same", start.Add(time.Duration(loopRepeatCount-1)*2*time.Second)); !strings.Contains(msg, "loop guard") {
		t.Fatalf("expected loop stop, got %q", msg)
	}
	// A different result resets the cycle, and a slow cycle is not a fast loop.
	slow := newLoopDetector(start)
	for i := 0; i < loopRepeatCount; i++ {
		if msg := slow.observe("slow", start.Add(time.Duration(i)*15*time.Second)); msg != "" {
			t.Fatalf("slow poll stopped as fast loop: %s", msg)
		}
	}
	reset := newLoopDetector(start)
	for i := 0; i < loopRepeatCount; i++ {
		sig := "same"
		if i == 3 {
			sig = "other"
		}
		if msg := reset.observe(sig, start.Add(time.Duration(i)*time.Second)); msg != "" {
			if i < loopRepeatCount-1 {
				t.Fatalf("different result should reset: %s", msg)
			}
		}
	}
	stale := newLoopDetector(start)
	if msg := stale.stale(start.Add(loopStaleAfter - time.Second)); msg != "" {
		t.Fatalf("not stale yet: %s", msg)
	}
	if msg := stale.stale(start.Add(loopStaleAfter)); !strings.Contains(msg, "15 minutes") {
		t.Fatalf("expected stale stop, got %q", msg)
	}
}

func TestToolResultSignatureFromLine(t *testing.T) {
	line := `{"type":"message","id":"a1","message":{"role":"toolResult","toolCallId":"c1","toolName":"bash","content":[{"type":"text","text":"same output"}],"isError":false}}` + "\n"
	sig, ok := toolResultSignatureFromLine(line)
	if !ok || sig == "" {
		t.Fatalf("signature missing: %q %v", sig, ok)
	}
	other := strings.Replace(line, "same output", "different", 1)
	sig2, _ := toolResultSignatureFromLine(other)
	if sig == sig2 {
		t.Fatal("different output must differ")
	}
	if _, ok := toolResultSignatureFromLine(`{"type":"message","message":{"role":"assistant","content":[]}}`); ok {
		t.Fatal("assistant line must not be a tool result")
	}
}

func TestFallbackSelection(t *testing.T) {
	if got := parseFallbackList([]string{" a/b , c/d ", "a/b", `"e/f"`}); len(got) != 3 || got[0] != "a/b" || got[2] != "e/f" {
		t.Fatalf("parseFallbackList = %v", got)
	}
	usable := map[string]bool{"fb1": true, "fb2": true}
	choose := func(model string) bool { return usable[model] }
	chosen, remaining := pickInitialModel("primary", []string{"bad", "fb1", "fb2"}, choose)
	if chosen != "fb1" || len(remaining) != 1 || remaining[0] != "fb2" {
		t.Fatalf("chosen=%q remaining=%v", chosen, remaining)
	}
	usable["primary"] = true
	chosen, remaining = pickInitialModel("primary", []string{"fb1"}, choose)
	if chosen != "primary" || len(remaining) != 1 {
		t.Fatalf("usable primary changed: %q %v", chosen, remaining)
	}
	if chosen, _ := pickInitialModel("primary", nil, func(string) bool { return false }); chosen != "primary" {
		t.Fatalf("no fallback should keep primary, got %q", chosen)
	}
}

func TestModelUsableInAndFallbackWorthy(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "models.json"), []byte(`{"providers":{"magpie":{"baseUrl":"http://127.0.0.1:1/v1","apiKey":"magpie"},"nokey":{"baseUrl":"http://x/v1"}}}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"oauthprov":{"type":"oauth","access":"tok"}}`), 0o600)
	if !modelUsableIn(dir, "magpie/auto/model") {
		t.Fatal("apiKey provider should be usable")
	}
	if !modelUsableIn(dir, "oauthprov/model") {
		t.Fatal("oauth provider should be usable")
	}
	if modelUsableIn(dir, "nokey/model") {
		t.Fatal("provider without key should be unusable")
	}
	if !modelUsableIn(dir, "plain-model") {
		t.Fatal("bare model id is left to the child")
	}
	if !fallbackWorthy(errors.New("No API key found for provider custom"), "") {
		t.Fatal("missing key should fall back")
	}
	if fallbackWorthy(errors.New("HTTP 429 rate limit"), "partial answer") {
		t.Fatal("partial output must not retry")
	}
	if fallbackWorthy(errors.New("HTTP 500 internal error"), "") {
		t.Fatal("server error must not retry")
	}
	if fallbackWorthy(errors.New("background subagent stopped by loop guard"), "") {
		t.Fatal("loop guard stop must not retry")
	}
}

func TestProfileFallbackUsesActiveProfile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GENTLE_PI_CONFIG_HOME", dir)
	t.Setenv("GENTLE_PI_PROFILE", "")
	t.Setenv("PIG_PROFILE", "")
	_ = os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(`{"kind":"gentle-pi.agent_model_profiles","version":1,"active":"main","profiles":{"main":{}}}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "profile-fallbacks.json"), []byte(`{"kind":"gentle-pi.profile_model_fallbacks","version":1,"profiles":{"main":{"worker":[{"model":"a/b"},{"model":"c/d"}]}}}`), 0o600)
	got := profileFallbackModels("worker")
	if len(got) != 2 || got[0] != "a/b" || got[1] != "c/d" {
		t.Fatalf("active profile fallbacks = %v", got)
	}
}
