package penroloop

import "testing"

func TestBoundaryContextAndDrafts(t *testing.T) {
	data := map[string]any{
		"entries": []any{map[string]any{"type": "custom", "customType": "keep", "data": map[string]any{"a": 1}}},
		"context": map[string]any{
			"contextEntries": []any{
				map[string]any{
					"sourceEntry": map[string]any{"id": "e-user", "type": "message"},
					"messages":    []any{map[string]any{"role": "user", "content": "task"}},
				},
				map[string]any{
					"sourceEntry": map[string]any{"id": "e-tool-1", "type": "message"},
					"messages": []any{map[string]any{
						"role":       "toolResult",
						"toolCallId": "call-1",
						"toolName":   "bash",
						"content":    "original output",
					}},
				},
			},
		},
	}
	messages, targets, ok := boundaryContext(data)
	if !ok || len(messages) != 2 || targets["call-1"] != "e-tool-1" {
		t.Fatalf("boundaryContext = %d %v %v", len(messages), targets, ok)
	}
	if _, _, ok := boundaryContext(map[string]any{}); ok {
		t.Fatal("missing context must fail closed")
	}
	cut := Cut{ToolCallID: "call-1", CardText: CardHeader + "\npreview", CardTokens: 10, Tokens: 100}
	drafts, accepted := contextEditDrafts([]Cut{cut}, targets)
	if len(drafts) != 1 || len(accepted) != 1 {
		t.Fatalf("drafts=%d accepted=%d", len(drafts), len(accepted))
	}
	draft := drafts[0].(map[string]any)
	if draft["type"] != "context_edit" || draft["targetId"] != "e-tool-1" {
		t.Fatalf("draft = %+v", draft)
	}
	replacement := draft["replacement"].(map[string]any)
	content := replacement["content"].([]any)
	if len(content) != 1 || content[0].(map[string]any)["type"] != "text" {
		t.Fatalf("replacement content = %+v", content)
	}
	// A cut without a target entry id is skipped, never written without target.
	if drafts, accepted := contextEditDrafts([]Cut{{ToolCallID: "missing", CardText: "x"}}, targets); len(drafts) != 0 || len(accepted) != 0 {
		t.Fatalf("missing target must be skipped: %+v", drafts)
	}
}

func TestCountCardMessages(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "x"},
		map[string]any{"role": "toolResult", "content": "raw"},
		map[string]any{"role": "toolResult", "content": CardHeader + "\ncard"},
	}
	if got := countCardMessages(messages); got != 1 {
		t.Fatalf("countCardMessages = %d", got)
	}
}
