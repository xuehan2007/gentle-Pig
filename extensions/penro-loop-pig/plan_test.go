package penroloop

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func msg(role string, content any) map[string]any {
	return map[string]any{"role": role, "content": content}
}

func textBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func toolResult(id, name, text string, isError bool) map[string]any {
	return map[string]any{
		"role":       "toolResult",
		"toolCallId": id,
		"toolName":   name,
		"content":    []any{textBlock(text)},
		"isError":    isError,
	}
}

func assistantCall(id, name string) map[string]any {
	return map[string]any{
		"role": "assistant",
		"content": []any{
			map[string]any{"type": "toolCall", "id": id, "name": name, "arguments": map[string]any{"command": "printf x"}},
		},
	}
}

func TestEstimateTokens(t *testing.T) {
	if got := EstimateTokens(""); got != 0 {
		t.Fatalf("empty = %d", got)
	}
	if got := EstimateTokens(strings.Repeat("a", 400)); got != 100 {
		t.Fatalf("ascii = %d, want 100", got)
	}
	zh := EstimateTokens(strings.Repeat("中", 100))
	if zh < 100 || zh > 200 {
		t.Fatalf("chinese = %d, want CJK-weighted range", zh)
	}
	if EstimateTokens(strings.Repeat("a", 400)) >= zh {
		t.Fatalf("CJK must weigh more than ASCII for the same count")
	}
}

func TestCardAndApplyCuts(t *testing.T) {
	if !strings.HasPrefix(CardHeader, CardMark) {
		t.Fatal("header must start with mark")
	}
	body := strings.Repeat("line of output\n", 800) + "Error: boom\n" + strings.Repeat("tail line\n", 20)
	card := CardText(CardInput{ToolName: "bash", ToolCallID: "call-1", Text: body, CallArguments: `{"command":"seq 1 8000"}`, BackupPath: `D:\archive\a.txt`})
	if card == "" {
		t.Fatal("expected a card")
	}
	if !strings.HasPrefix(card, CardHeader) || !strings.Contains(card, `call-1`) || !strings.Contains(card, jsonQuoted(`D:\archive\a.txt`)) {
		t.Fatalf("card missing pieces: %.300s", card)
	}
	if EstimateTokens(card) >= EstimateTokens(body)/4 {
		t.Fatalf("card too big: %d vs body %d", EstimateTokens(card), EstimateTokens(body))
	}

	messages := []any{
		msg("user", "first task"),
		assistantCall("call-1", "bash"),
		toolResult("call-1", "bash", body, false),
	}
	cut := Cut{Index: 2, ToolCallID: "call-1", ToolName: "bash", Tokens: EstimateTokens(body), CardTokens: EstimateTokens(card), CardText: card, Text: body}
	out := ApplyCuts(messages, []Cut{cut})
	// The original message stays untouched; the output has the card.
	orig := messages[2].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if orig != body {
		t.Fatal("ApplyCuts mutated the original message")
	}
	blocks := out[2].(map[string]any)["content"].([]any)
	if len(blocks) != 1 || blocks[0].(map[string]any)["text"] != card {
		t.Fatalf("cut content = %#v", blocks)
	}
	if got, ok := out[0].(map[string]any); !ok || got["role"] != messages[0].(map[string]any)["role"] {
		t.Fatal("uncut messages should be kept")
	}
}

func TestPlanCutsGuardAndThreshold(t *testing.T) {
	big := strings.Repeat("result line\n", 2000) // ~3000 tokens
	messages := []any{
		msg("user", "task 1"),
		assistantCall("call-1", "bash"),
		toolResult("call-1", "bash", big, false),
		msg("assistant", "done 1"),
		msg("user", "task 2"),
		assistantCall("call-2", "bash"),
		toolResult("call-2", "bash", big, false),
	}
	st := DefaultSettings()
	st.StartTokens = 1000
	st.PressureTokens = 1000000
	archivePath := func(id string) string { return "archive/" + id + ".txt" }

	// Guard default is 1 below the pressure line: the round after the newest
	// user message (task 2) is guarded, and only call-1 is closed before it.
	cuts := PlanCuts(messages, 5000, 100000, st, archivePath)
	if len(cuts) != 1 || cuts[0].ToolCallID != "call-1" || cuts[0].Index != 2 {
		t.Fatalf("cuts = %d (%v)", len(cuts), cutIDs(cuts))
	}
	// A new user message closes task 2's round too.
	messages = append(messages, msg("user", "task 3"))
	cuts = PlanCuts(messages, 5000, 100000, st, archivePath)
	if len(cuts) != 2 {
		t.Fatalf("expected 2 cuts, got %d (%v)", len(cuts), cutIDs(cuts))
	}
	// Above the pressure line guard lifts, and keepRounds=3 retains both
	// rounds, so nothing is cut until keepRounds says otherwise.
	st.PressureTokens = 1000
	if cuts := PlanCuts(messages, 5000, 100000, st, archivePath); len(cuts) != 0 {
		t.Fatalf("keepRounds should retain both rounds, got %v", cutIDs(cuts))
	}
	st.ExplicitKeep = true
	st.KeepRounds = 0
	if cuts := PlanCuts(messages, 5000, 100000, st, archivePath); len(cuts) != 2 {
		t.Fatalf("expected 2 cuts with keep 0, got %v", cutIDs(cuts))
	}
	// Below the start line nothing is cut.
	st.StartTokens = 100000
	if cuts := PlanCuts(messages, 5000, 100000, st, archivePath); len(cuts) != 0 {
		t.Fatalf("expected no cuts below start, got %d", len(cuts))
	}
	// Already-cut messages (cards) are skipped.
	st.StartTokens = 1000
	messages[2] = toolResult("call-1", "bash", CardHeader+"\ncard", false)
	cuts = PlanCuts(messages, 5000, 100000, st, archivePath)
	if len(cuts) != 1 || cuts[0].ToolCallID != "call-2" {
		t.Fatalf("card should be skipped, got %v", cutIDs(cuts))
	}
	// Error results are not cut unless configured.
	st.ExplicitKeep = false
	st.KeepRounds = 3
	st.PressureTokens = 1000000
	errMsgs := []any{
		msg("user", "task err"),
		assistantCall("call-e", "bash"),
		toolResult("call-e", "bash", big, true),
		msg("user", "next"),
	}
	if cuts := PlanCuts(errMsgs, 5000, 100000, st, archivePath); len(cuts) != 0 {
		t.Fatalf("error result cut by default: %v", cutIDs(cuts))
	}
	st.CutFailed = true
	if cuts := PlanCuts(errMsgs, 5000, 100000, st, archivePath); len(cuts) != 1 {
		t.Fatalf("error result not cut with CutFailed: %v", cutIDs(cuts))
	}
}

func cutIDs(cuts []Cut) []string {
	ids := make([]string, len(cuts))
	for i, c := range cuts {
		ids[i] = c.ToolCallID
	}
	return ids
}

func TestArchiveStoreReadFind(t *testing.T) {
	root := t.TempDir()
	a := NewArchive(root, "session-1")
	body := "alpha line\nbeta needle here\ngamma\n"
	cut := Cut{ToolCallID: "call-9", ToolName: "bash", Text: body, Tokens: EstimateTokens(body)}
	card := CardText(CardInput{ToolName: "bash", ToolCallID: "call-9", Text: body, BackupPath: a.Path("call-9")})
	if err := a.Store(cut); err != nil {
		t.Fatal(err)
	}
	if !a.Has("call-9") {
		t.Fatal("archive missing entry")
	}
	text, total, _, err := a.Read("call-9", 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || !strings.Contains(text, "2: beta needle here") {
		t.Fatalf("read = %q total=%d", text, total)
	}
	if _, _, _, err := a.Read("missing", 1, 10); err == nil {
		t.Fatal("expected ErrNotFound")
	}
	hits := a.Find("needle", 10)
	if len(hits) != 1 || hits[0].ToolCallID != "call-9" || hits[0].Line != 2 {
		t.Fatalf("hits = %+v", hits)
	}
	metas := a.List()
	if len(metas) != 1 || metas[0].ToolCallID != "call-9" || metas[0].Lines != 4 {
		t.Fatalf("metas = %+v", metas)
	}
	// Card path equals the deterministic archive path.
	if !strings.Contains(card, jsonQuoted(a.Path("call-9"))) {
		t.Fatalf("card does not name its archive path: %s", card)
	}
}

// TestReplaySession is an optional offline comparison against a real PiG
// session JSONL. It is skipped unless PENRO_PIG_REPLAY_SESSION names a file.
func TestReplaySession(t *testing.T) {
	path := os.Getenv("PENRO_PIG_REPLAY_SESSION")
	if path == "" {
		t.Skip("PENRO_PIG_REPLAY_SESSION not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var messages []any
	var recordedInput int
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry struct {
			Type    string         `json:"type"`
			Message map[string]any `json:"message"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil || entry.Type != "message" || entry.Message == nil {
			continue
		}
		messages = append(messages, entry.Message)
		if role, _ := entry.Message["role"].(string); role == "assistant" {
			if usage, ok := entry.Message["usage"].(map[string]any); ok {
				if in, ok := usage["input"].(float64); ok {
					recordedInput += int(in)
				}
			}
		}
	}
	st := DefaultSettings()
	window := 1048576
	totalBefore, totalAfter := 0, 0
	cutsCount := 0
	// Replay at each assistant message boundary: the messages before it are
	// the request context; cut as the extension would, with the same guard.
	for i, raw := range messages {
		m := raw.(map[string]any)
		if role, _ := m["role"].(string); role != "assistant" {
			continue
		}
		ctxMsgs := messages[:i]
		before := TotalTokens(ctxMsgs)
		if before == 0 {
			continue
		}
		cuts := PlanCuts(ctxMsgs, before, window, st, func(id string) string { return "archive/" + id + ".txt" })
		after := before
		for _, c := range cuts {
			after -= c.Tokens - c.CardTokens
			cutsCount++
		}
		totalBefore += before
		totalAfter += after
	}
	if totalBefore == 0 {
		t.Fatal("no messages replayed")
	}
	savedPct := 100.0 * float64(totalBefore-totalAfter) / float64(totalBefore)
	t.Logf("session=%s messages=%d recorded_input_tokens=%d estimated_before=%d estimated_after=%d saved=%.1f%% cuts=%d",
		path, len(messages), recordedInput, totalBefore, totalAfter, savedPct, cutsCount)
}
