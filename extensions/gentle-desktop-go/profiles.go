package gentledesktopgo

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// profileDefinition is the screen's editable definition: routing config plus
// the two workflow options. It matches gentle-pi's desktop-rpc-profiles.ts.
type profileDefinition struct {
	Config                map[string]any
	OrchestratorMode      string
	ControlledEngineering *bool
}

func parseProfileDefinition(raw json.RawMessage) (*profileDefinition, bool) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, false
	}
	for key := range object {
		if key != "config" && key != "orchestratorMode" && key != "controlledEngineering" {
			return nil, false
		}
	}
	configRaw, ok := object["config"]
	if !ok {
		return nil, false
	}
	var config map[string]any
	if err := json.Unmarshal(configRaw, &config); err != nil || config == nil {
		return nil, false
	}
	def := &profileDefinition{Config: config}
	if modeRaw, ok := object["orchestratorMode"]; ok {
		var mode string
		if err := json.Unmarshal(modeRaw, &mode); err != nil || (mode != "organic" && mode != "full-delegation") {
			return nil, false
		}
		def.OrchestratorMode = mode
	}
	if controlledRaw, ok := object["controlledEngineering"]; ok {
		var controlled bool
		if err := json.Unmarshal(controlledRaw, &controlled); err != nil {
			return nil, false
		}
		def.ControlledEngineering = &controlled
	}
	return def, true
}

// normalizedProfileDefinition maps a screen definition and the stored file
// shape to the same comparable value (defaults: organic, uncontrolled).
func normalizedProfileDefinition(def *profileDefinition) any {
	if def == nil {
		return nil
	}
	mode := def.OrchestratorMode
	if mode == "" {
		mode = "organic"
	}
	controlled := def.ControlledEngineering != nil && *def.ControlledEngineering
	return map[string]any{
		"config":                def.Config,
		"orchestratorMode":      mode,
		"controlledEngineering": controlled,
	}
}

func currentProfileDefinition(doc map[string]any, profile string) (*profileDefinition, bool) {
	profiles, ok := doc["profiles"].(map[string]any)
	if !ok {
		return nil, false
	}
	raw, exists := profiles[profile]
	if !exists {
		return nil, false
	}
	config, _ := raw.(map[string]any)
	if config == nil {
		config = map[string]any{}
	}
	def := &profileDefinition{Config: config}
	if workflow, ok := doc["workflow"].(map[string]any); ok {
		if entry, ok := workflow[profile].(map[string]any); ok {
			if mode, _ := entry["orchestratorMode"].(string); mode != "" {
				def.OrchestratorMode = mode
			}
			if controlled, ok := entry["controlledEngineering"].(bool); ok {
				def.ControlledEngineering = &controlled
			}
		}
	}
	return def, true
}

func validBoundedString(value string) bool {
	return value != "" && len([]rune(value)) <= 128
}

func jsonEqualInterface(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	if err != nil {
		return false
	}
	var la, ra any
	if json.Unmarshal(left, &la) != nil || json.Unmarshal(right, &ra) != nil {
		return false
	}
	return reflect.DeepEqual(la, ra)
}

func profileStore(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{
				"kind":     "gentle-pi.agent_model_profiles",
				"version": float64(1),
				"profiles": map[string]any{},
			}, nil
		}
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, fmt.Errorf("profiles.json is unreadable")
	}
	if doc["profiles"] == nil {
		doc["profiles"] = map[string]any{}
	}
	if _, ok := doc["profiles"].(map[string]any); !ok {
		return nil, fmt.Errorf("profiles.json has an invalid profiles object")
	}
	if _, ok := doc["kind"]; !ok {
		doc["kind"] = "gentle-pi.agent_model_profiles"
	}
	if _, ok := doc["version"]; !ok {
		doc["version"] = float64(1)
	}
	return doc, nil
}

// saveProfileAt implements Desktop `save_profile` against one profiles.json.
// It validates the same request shape and conflict check (base vs saved) as
// gentle-pi's desktop-rpc-profiles.ts and writes atomically.
func saveProfileAt(path string, params json.RawMessage) (map[string]any, *rpcError) {
	var paramsMap map[string]json.RawMessage
	if err := json.Unmarshal(params, &paramsMap); err != nil || paramsMap == nil {
		return nil, &rpcError{Code: "invalid_request", Message: "Invalid save_profile parameters"}
	}
	for key := range paramsMap {
		if key != "profile" && key != "draft" && key != "base" && key != "confirmation" {
			return nil, &rpcError{Code: "invalid_request", Message: "Invalid save_profile parameters"}
		}
	}
	var profile string
	if raw, ok := paramsMap["profile"]; !ok || json.Unmarshal(raw, &profile) != nil || !validBoundedString(profile) {
		return nil, &rpcError{Code: "invalid_request", Message: "Invalid save_profile parameters"}
	}
	if raw, ok := paramsMap["confirmation"]; ok {
		var confirmation string
		if json.Unmarshal(raw, &confirmation) != nil || !validBoundedString(confirmation) {
			return nil, &rpcError{Code: "invalid_request", Message: "Invalid save_profile parameters"}
		}
	}
	draftRaw, ok := paramsMap["draft"]
	if !ok {
		return nil, &rpcError{Code: "invalid_request", Message: "Invalid save_profile parameters"}
	}
	draftDef, ok := parseProfileDefinition(draftRaw)
	if !ok {
		return nil, &rpcError{Code: "invalid_request", Message: "Invalid save_profile parameters"}
	}
	baseRaw, hasBase := paramsMap["base"]
	var baseDef *profileDefinition
	if hasBase {
		trimmed := strings.TrimSpace(string(baseRaw))
		if trimmed != "null" {
			if baseDef, ok = parseProfileDefinition(baseRaw); !ok {
				return nil, &rpcError{Code: "invalid_request", Message: "Invalid save_profile parameters"}
			}
		}
	}

	doc, err := profileStore(path)
	if err != nil {
		return nil, &rpcError{Code: "profiles_unavailable", Message: err.Error()}
	}
	profiles := doc["profiles"].(map[string]any)
	currentDef, exists := currentProfileDefinition(doc, profile)
	if baseDef == nil {
		if exists {
			return map[string]any{
				"profile": profile,
				"status":  "stale",
				"notes": []map[string]any{{
					"level": "warning",
					"text":  "The saved profile changed since it was loaded; reload it before saving.",
				}},
			}, nil
		}
	} else if !exists || !jsonEqualInterface(normalizedProfileDefinition(baseDef), normalizedProfileDefinition(currentDef)) {
		return map[string]any{
			"profile": profile,
			"status":  "stale",
			"notes": []map[string]any{{
				"level": "warning",
				"text":  "The saved profile changed since it was loaded; reload it before saving.",
			}},
		}, nil
	}
	profiles[profile] = draftDef.Config
	mode := draftDef.OrchestratorMode
	controlled := draftDef.ControlledEngineering != nil && *draftDef.ControlledEngineering
	workflow, _ := doc["workflow"].(map[string]any)
	if (mode != "" && mode != "organic") || controlled {
		if workflow == nil {
			workflow = map[string]any{}
		}
		entry := map[string]any{}
		if mode != "" && mode != "organic" {
			entry["orchestratorMode"] = mode
		}
		if controlled {
			entry["controlledEngineering"] = true
		}
		workflow[profile] = entry
		doc["workflow"] = workflow
	} else if workflow != nil {
		delete(workflow, profile)
		if len(workflow) == 0 {
			delete(doc, "workflow")
		}
	}
	text, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, &rpcError{Code: "profiles_unavailable", Message: "Could not encode profiles.json"}
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, &rpcError{Code: "profiles_unavailable", Message: err.Error()}
		}
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, append(text, '\n'), 0o600); err != nil {
		return nil, &rpcError{Code: "profiles_unavailable", Message: err.Error()}
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return nil, &rpcError{Code: "profiles_unavailable", Message: err.Error()}
	}
	return map[string]any{
		"profile": profile,
		"status":  "saved",
		"notes":   []map[string]any{},
	}, nil
}

func (s *rpcState) handleSaveProfile(ctx sdk.Context, req request) {
	path := storeFilePath("profiles")
	if path == "" {
		s.fail(ctx, req.RequestID, "profiles_unavailable", "No profiles store for this session")
		return
	}
	data, rpcErr := saveProfileAt(path, req.Params)
	if rpcErr != nil {
		s.fail(ctx, req.RequestID, rpcErr.Code, rpcErr.Message)
		return
	}
	s.ok(ctx, req.RequestID, data)
}
