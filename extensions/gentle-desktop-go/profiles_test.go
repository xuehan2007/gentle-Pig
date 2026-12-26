package gentledesktopgo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveProfileAtSavesAndDetectsConflict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	draft := map[string]any{
		"config": map[string]any{"models": map[string]any{"default": "auto/deepseek-v4.1-flash"}},
	}
	raw, _ := json.Marshal(map[string]any{
		"profile": "work",
		"draft":   draft,
		"base":    nil,
	})
	data, rpcErr := saveProfileAt(path, raw)
	if rpcErr != nil {
		t.Fatalf("save error: %+v", rpcErr)
	}
	if data["status"] != "saved" || data["profile"] != "work" {
		t.Fatalf("result = %+v", data)
	}
	doc, err := profileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, ok := doc["profiles"].(map[string]any)["work"].(map[string]any)
	if !ok || saved["models"] == nil {
		t.Fatalf("saved profile config missing/flat shape wrong: %+v", doc)
	}
	if _, hasWorkflow := doc["workflow"]; hasWorkflow {
		t.Fatalf("default organic workflow should not be written: %+v", doc)
	}
	// Saving again against the old (null) base is stale now.
	data, rpcErr = saveProfileAt(path, raw)
	if rpcErr != nil {
		t.Fatalf("stale call error: %+v", rpcErr)
	}
	if data["status"] != "stale" {
		t.Fatalf("expected stale, got %+v", data)
	}
	// With the matching screen definition as base it saves the edit plus workflow.
	next := map[string]any{
		"profile": "work",
		"draft": map[string]any{
			"config":                map[string]any{"models": map[string]any{"default": "auto/qfmodel"}},
			"orchestratorMode":      "full-delegation",
			"controlledEngineering": true,
		},
		"base": map[string]any{"config": saved},
	}
	raw, _ = json.Marshal(next)
	data, rpcErr = saveProfileAt(path, raw)
	if rpcErr != nil || data["status"] != "saved" {
		t.Fatalf("edit save = %+v, err=%+v", data, rpcErr)
	}
	doc, _ = profileStore(path)
	if got := doc["profiles"].(map[string]any)["work"].(map[string]any)["models"].(map[string]any)["default"]; got != "auto/qfmodel" {
		t.Fatalf("saved config = %v", got)
	}
	wf, ok := doc["workflow"].(map[string]any)["work"].(map[string]any)
	if !ok || wf["orchestratorMode"] != "full-delegation" || wf["controlledEngineering"] != true {
		t.Fatalf("workflow = %+v", doc["workflow"])
	}
	// Going back to organic/uncontrolled removes the workflow entry.
	raw, _ = json.Marshal(map[string]any{
		"profile": "work",
		"draft": map[string]any{
			"config":           map[string]any{"models": map[string]any{"default": "auto/qfmodel"}},
			"orchestratorMode": "organic",
		},
		"base": map[string]any{
			"config":                map[string]any{"models": map[string]any{"default": "auto/qfmodel"}},
			"orchestratorMode":      "full-delegation",
			"controlledEngineering": true,
		},
	})
	if data, rpcErr = saveProfileAt(path, raw); rpcErr != nil || data["status"] != "saved" {
		t.Fatalf("organic save = %+v err=%+v", data, rpcErr)
	}
	doc, _ = profileStore(path)
	if _, hasWorkflow := doc["workflow"]; hasWorkflow {
		t.Fatalf("default workflow should be removed: %+v", doc)
	}
}

func TestSaveProfileAtValidationAndEmptyStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	for _, params := range []map[string]any{
		{},
		{"profile": "", "draft": map[string]any{"config": map[string]any{}}, "base": nil},
		{"profile": "x", "draft": map[string]any{"bad": true}, "base": nil},
		{"profile": "x", "draft": map[string]any{"config": map[string]any{}, "orchestratorMode": "unknown"}, "base": nil},
		{"profile": "x", "draft": map[string]any{"config": map[string]any{}}, "base": nil, "extra": 1},
	} {
		raw, _ := json.Marshal(params)
		if _, rpcErr := saveProfileAt(path, raw); rpcErr == nil || rpcErr.Code != "invalid_request" {
			t.Fatalf("params %+v should be invalid, got %+v", params, rpcErr)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid requests must not create profiles.json: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{
		"profile": "fresh",
		"draft":   map[string]any{"config": map[string]any{}},
		"base":    nil,
	})
	if data, rpcErr := saveProfileAt(path, raw); rpcErr != nil || data["status"] != "saved" {
		t.Fatalf("fresh save = %+v err=%+v", data, rpcErr)
	}
}
