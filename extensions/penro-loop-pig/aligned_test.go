package penroloop

import "testing"

func TestStructuredContentGate(t *testing.T) {
	if !allowStructuredContent("bash", false, nil) {
		t.Fatal("absent structuredContent must be allowed")
	}
	if allowStructuredContent("bash", true, nil) {
		t.Fatal("null structuredContent must stay skipped")
	}
	if !allowStructuredContent("read", true, "text") {
		t.Fatal("builtin read string structuredContent must be allowed")
	}
	if allowStructuredContent("read", true, map[string]any{"lines": []any{}}) {
		t.Fatal("read object structuredContent must be skipped")
	}
	if !allowStructuredContent("bash", true, map[string]any{"output": "out", "exit_code": 0}) {
		t.Fatal("builtin bash output structuredContent must be allowed")
	}
	if allowStructuredContent("bash", true, map[string]any{"output": 123}) {
		t.Fatal("non-string bash output must be skipped")
	}
	if allowStructuredContent("powershell", true, map[string]any{"output": "ok"}) != true {
		t.Fatal("builtin powershell output structuredContent must be allowed")
	}
	if allowStructuredContent("custom_mcp", true, map[string]any{"output": "out"}) {
		t.Fatal("custom structuredContent must be skipped")
	}
	if allowStructuredContent("powershell", true, []any{"out"}) {
		t.Fatal("array structuredContent must be skipped")
	}
}
