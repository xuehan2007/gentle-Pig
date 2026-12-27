package gentledesktopgo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// ── credentials (get_auth_status, reload_credentials) ────────────────────────
//
// The host's model registry cannot be asked from inside a synchronous RPC
// command handler (the host is waiting for this command to return), so the
// status is projected from the agent home's own files: models.json (which
// providers and models it lists, and the API keys written there), auth.json
// (stored credentials) and the environment. Status only: no credential value
// ever crosses.

const authProviderLimit = 200
const authDisplayNameLimit = 128

var providerID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// authStatus reads the agent home's models.json, auth.json and the environment
// and projects them as the Desktop contract's { providers, truncated } document.
func authStatus() (map[string]any, bool) {
	home := agentHome()
	var modelsDoc struct {
		Providers map[string]struct {
			APIKey string `json:"apiKey"`
			Models []struct {
				ID string `json:"id"`
			} `json:"models"`
		} `json:"providers"`
	}
	if ok, err := readJSONFile(filepath.Join(home, "models.json"), &modelsDoc); err != nil {
		return nil, false
	} else if !ok {
		modelsDoc.Providers = nil
	}
	var authDoc map[string]map[string]any
	if ok, err := readJSONFile(filepath.Join(home, "auth.json"), &authDoc); err != nil {
		return nil, false
	} else if !ok {
		authDoc = nil
	}
	seen := map[string]bool{}
	for id := range modelsDoc.Providers {
		seen[id] = true
	}
	for id := range authDoc {
		seen[id] = true
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		if providerID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	truncated := len(ids) > authProviderLimit
	if truncated {
		ids = ids[:authProviderLimit]
	}
	providers := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		configured := false
		var kind any
		var source any
		if entry, ok := authDoc[id]; ok && entry != nil {
			if t, _ := entry["type"].(string); t != "" {
				configured = true
				if t == "oauth" {
					kind = "oauth"
				} else {
					kind = "api_key"
				}
				source = "stored"
			}
		}
		if !configured {
			if p, ok := modelsDoc.Providers[id]; ok && strings.TrimSpace(p.APIKey) != "" {
				configured = true
				kind = "api_key"
				source = "models_json"
			}
		}
		if !configured {
			if _, ok := os.LookupEnv(strings.ToUpper(strings.ReplaceAll(id, "-", "_")) + "_API_KEY"); ok {
				configured = true
				kind = "api_key"
				source = "environment"
			}
		}
		name := id
		if len([]rune(name)) > authDisplayNameLimit {
			name = string([]rune(name)[:authDisplayNameLimit])
		}
		providers = append(providers, map[string]any{
			"provider":    id,
			"displayName": name,
			"configured":  configured,
			"type":        kind,
			"source":      source,
		})
	}
	return map[string]any{"providers": providers, "truncated": truncated}, true
}

func (s *rpcState) handleGetAuthStatus(ctx sdk.Context, req request) {
	if !isEmptyParams(req.Params) {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid get_auth_status parameters")
		return
	}
	status, ok := authStatus()
	if !ok {
		s.fail(ctx, req.RequestID, "auth_unavailable", "Credential status unavailable")
		return
	}
	s.ok(ctx, req.RequestID, status)
}

func (s *rpcState) handleReloadCredentials(ctx sdk.Context, req request) {
	if !isEmptyParams(req.Params) {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid reload_credentials parameters")
		return
	}
	status, ok := authStatus()
	if !ok {
		s.fail(ctx, req.RequestID, "auth_unavailable", "Credential status unavailable")
		return
	}
	data := map[string]any{
		"reloaded":        true,
		"aborted":         false,
		"failedProviders": []string{},
	}
	for k, v := range status {
		data[k] = v
	}
	s.ok(ctx, req.RequestID, data)
}

// ── profile binding (clear_profile_binding) ──────────────────────────────────
//
// This backend has no session-profile store of its own: get_profile_binding
// answers the follow defaults, and a clear has nothing to undo.

func (s *rpcState) handleClearProfileBinding(ctx sdk.Context, req request) {
	if !isEmptyParams(req.Params) {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid profile binding parameters")
		return
	}
	changed := false
	if sid, _ := ctx.GetSessionID(); sid != "" {
		p := filepath.Join(configHome(), "session-profiles.json")
		var m map[string]string
		if raw, err := os.ReadFile(p); err == nil && json.Unmarshal(raw, &m) == nil {
			if _, ok := m[sid]; ok {
				delete(m, sid)
				if b, err := json.MarshalIndent(m, "", "  "); err == nil {
					_ = os.WriteFile(p, append(b, '\n'), 0o600)
				}
				changed = true
			}
		}
	}
	status := "unchanged"
	if changed { status = "cleared" }
	s.ok(ctx, req.RequestID, map[string]any{
		"status": status, "changed": changed,
		"binding": map[string]any{"kind": "follow", "profile": nil, "origin": nil},
	})
	s.emitEvent(ctx, "profile_binding_changed", map[string]any{"kind": "follow", "profile": nil, "origin": nil, "source": "desktop"})
}

// ── voice (voice_status, voice_install, voice_start, voice_stop, voice_cancel)
//
// The Go backend has no dictation pipeline: the status is honest (not
// installed, idle, no error) and the actions refuse with `voice_unavailable`,
// one of the contract's own error codes.

func (s *rpcState) handleVoiceStatus(ctx sdk.Context, req request) {
	if !isEmptyParams(req.Params) {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid voice parameters")
		return
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"installed":    false,
		"installing":   false,
		"download":     nil,
		"recording":    false,
		"transcribing": false,
		"error":        nil,
	})
}

func (s *rpcState) handleVoiceAction(ctx sdk.Context, req request) {
	if !isEmptyParams(req.Params) {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid voice parameters")
		return
	}
	s.fail(ctx, req.RequestID, "voice_unavailable", "Voice dictation is unavailable on this system")
}

// isEmptyParams reports whether params is absent, null or an empty object.
func isEmptyParams(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return true
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	return len(m) == 0
}

func profileBindingFor(ctx sdk.Context) map[string]any {
	sid, _ := ctx.GetSessionID()
	if sid != "" {
		if raw, err := os.ReadFile(filepath.Join(configHome(), "session-profiles.json")); err == nil {
			var m map[string]string
			if json.Unmarshal(raw, &m) == nil {
				if name := m[sid]; name != "" {
					return map[string]any{"kind": "explicit", "profile": name, "origin": "session"}
				}
			}
		}
	}
	return map[string]any{"kind": "follow", "profile": nil, "origin": nil}
}

func (s *rpcState) bindProfileForSession(ctx sdk.Context, name string) {
	sid, _ := ctx.GetSessionID()
	if sid == "" {
		return
	}
	p := filepath.Join(configHome(), "session-profiles.json")
	m := map[string]string{}
	if raw, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	m[sid] = name
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, append(b, '\n'), 0o600)
	}
}
