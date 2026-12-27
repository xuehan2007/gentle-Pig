package gentledesktopgo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// Schema and widget identifiers GPUI expects.
const (
	schema    = "gentle-shell.desktop-rpc/v1"
	command   = "gentle:desktop"
	widgetKey = "gentle-desktop-rpc"
)

// request is GPUI's RPC envelope.
type request struct {
	Schema    string          `json:"schema"`
	RequestID string          `json:"requestId"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
}

// response is the standard reply envelope.
type response struct {
	Schema    string         `json:"schema"`
	Kind      string         `json:"kind"`
	RequestID string         `json:"requestId"`
	OK        bool           `json:"ok"`
	Data      map[string]any `json:"data,omitempty"`
	Error     *rpcError      `json:"error,omitempty"`
}

type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// event is an event line pushed to GPUI.
type event struct {
	Schema string         `json:"schema"`
	Kind   string         `json:"kind"`
	Seq    int            `json:"seq"`
	Event  string         `json:"event"`
	Data   map[string]any `json:"data,omitempty"`
}

// Extension is the factory PiG loads.
var fdAgentsUnsub func()

func Extension() *sdk.Extension {
	ext := sdk.New("gentle-desktop-go")
	state := &rpcState{}
	desktopState = state
	bgState = state

	ext.Command(command, "Gentle Desktop RPC (Go implementation for GPUI)", func(ctx sdk.Context, args string) error {
		req := request{}
		if err := json.Unmarshal([]byte(strings.TrimSpace(args)), &req); err != nil || req.RequestID == "" {
			// The command was not valid JSON: answer as an error so GPUI does not hang.
			state.emit(ctx, response{Schema: schema, Kind: "response", RequestID: req.RequestID, OK: false,
				Error: &rpcError{Code: "invalid_request", Message: "malformed request"}})
			return nil
		}
		state.handle(ctx, req)
		return nil
	})

	ext.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		activityIdle()
		bgState = state
		bgCtx = ctx
		bgHaveCtx = true
		// Seed the supervision lists so the Agents panel has data at once; the
		// lists are re-read after every agent turn too.
		replayTodoFromSessionFile()
		if fdAgentsUnsub != nil {
			fdAgentsUnsub()
		}
		fdAgentsUnsub, _ = ctx.Events().On("pi-subagents:changed", func(c sdk.Context, _ any) error {
			state.pushAgentsUpdate(c)
			return nil
		})
		state.pushAgentsUpdate(ctx)
		state.pushJobsUpdate(ctx)
		state.pushSessionSnapshot(ctx, map[string]any{"activity": activitySection(), "context": contextSection(ctx)})
		startConfigWatcher(state, ctx)
		return nil, nil
	})
	// Activity follows the turn: a prompt starts work, the first text delta is
	// streaming, a dialog blocks it, and the end of the turn is idle again.
	ext.OnEvent(sdk.EventMessageStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		activityWorking()
		state.pushSessionSnapshot(ctx, map[string]any{"activity": activitySection()})
		return nil, nil
	})
	ext.OnEvent(sdk.EventMessageEnd, func(ctx sdk.Context, _ map[string]any) (any, error) {
		activityStreaming()
		state.pushSessionSnapshot(ctx, map[string]any{"activity": activitySection()})
		return nil, nil
	})
	ext.OnEvent(sdk.EventToolExecutionStart, func(ctx sdk.Context, data map[string]any) (any, error) {
		if n, _ := data["toolName"].(string); n != "" { lastToolName = n }
		activityWorking()
		state.pushSessionSnapshot(ctx, map[string]any{"activity": activitySection()})
		return nil, nil
	})
	ext.OnEvent(sdk.EventToolExecutionEnd, func(ctx sdk.Context, data map[string]any) (any, error) {
		if name, _ := data["toolName"].(string); name == "subagent" || strings.HasPrefix(name, "subagent_") {
			state.pushAgentsUpdate(ctx)
			state.pushSessionSnapshot(ctx, map[string]any{"todo": todoSection(), "activity": activitySection()})
		}
		return nil, nil
	})
	ext.OnEvent(sdk.EventAgentEnd, func(ctx sdk.Context, _ map[string]any) (any, error) {
		activityIdle()
		lastToolName = ""
		state.pushAgentsUpdate(ctx)
		state.pushSessionSnapshot(ctx, map[string]any{"activity": activitySection()})
		return nil, nil
	})

	ext.OnEvent(sdk.EventSessionShutdown, func(_ sdk.Context, _ map[string]any) (any, error) {
		stopConfigWatcher()
		if fdAgentsUnsub != nil { fdAgentsUnsub(); fdAgentsUnsub = nil }
		return nil, nil
	})

	registerBackgroundJobTools(ext)
	registerAskTools(ext)
		registerQuestionTool(ext)
		registerTodoTool(ext)
	registerTodoEvents(ext, state)
	ext.OnEvent(sdk.EventBeforeAgentStart, func(_ sdk.Context, data map[string]any) (any, error) {
		sp, _ := data["systemPrompt"].(string)
		const block = "## Todo list\nA small task uses no todo list: do it and report. For tracked or multi-step work keep it current with the `todo` tool: mark in_progress before starting, done right after finishing, rewrite the whole list with `write` when the plan changes, and update it before ending the turn. A blocked task waits outside the list; mark obsolete tasks dropped, never done. The current list arrives as a hidden `gentle-todo-state` message whenever it changes."
		if !strings.Contains(sp, "## Todo list") {
			if sp == "" { sp = block } else { sp += "\n\n" + block }
		}
		return map[string]any{"systemPrompt": sp}, nil
	})
		registerGenuiTool(ext)
		registerBrowserTool(ext)
		registerScreenTool(ext)
		registerCanvasTools(ext)
		registerGuideTool(ext)
		registerDesignTools(ext)
		return ext
}

type rpcState struct {
	mu  sync.Mutex
	seq int
}

func (s *rpcState) emit(ctx sdk.Context, r response) {
	b, err := json.Marshal(r)
	if err != nil {
		return
	}
	ctx.SetWidget(widgetKey, []string{string(b)})
}

func (s *rpcState) emitEvent(ctx sdk.Context, name string, data map[string]any) {
	s.mu.Lock()
	s.seq++
	seq := s.seq
	s.mu.Unlock()
	b, _ := json.Marshal(event{Schema: schema, Kind: "event", Seq: seq, Event: name, Data: data})
	ctx.SetWidget(widgetKey, []string{string(b)})
}

func (s *rpcState) ok(ctx sdk.Context, id string, data map[string]any) {
	s.emit(ctx, response{Schema: schema, Kind: "response", RequestID: id, OK: true, Data: data})
}

func (s *rpcState) fail(ctx sdk.Context, id, code, msg string) {
	s.emit(ctx, response{Schema: schema, Kind: "response", RequestID: id, OK: false, Error: &rpcError{Code: code, Message: msg}})
}

// methods is the advertised capability set: only what this extension implements.
func (s *rpcState) methods() []string {
	return []string{
		"capabilities",
		"get_status",
		"get_permission_mode",
		"set_permission_mode",
		"get_review_mode",
		"set_review_mode",
		"get_profile_binding",
		"get_background_subagents",
		"get_config",
		"set_config",
		"get_snapshot",
		"list_sessions",
		"switch_session",
		// subagents
		"list_subagents",
		"cancel_subagent",
		"get_subagent_thread",
		// background jobs
		"list_jobs",
		"cancel_job",
		"get_job_output",
		// changes
		"get_changes",
		"get_change_diff",
		// usage + stats
		"get_usage_stats",
		"get_subscription_usage",
		"refresh_subscription_usage",
		// profiles + definitions
		"apply_profile",
		"save_profile",
		"list_agent_definitions",
		// read by the settings screens
		"get_telemetry",
		"set_telemetry",
		"set_background_subagents",
		"get_update_status",
		"get_design_canvas",
		// credentials
		"get_auth_status",
		"reload_credentials",
		// profile binding
		"clear_profile_binding",
		// voice dictation
		"voice_status",
		"voice_install",
		"voice_start",
		"voice_stop",
		"voice_cancel",
	}
}

func (s *rpcState) events() []string {
	return []string{"session_snapshot", "agents_update", "jobs_update", "permission_mode_changed", "profile_applied", "review_mode_changed", "profile_binding_changed", "design_canvas", "config_changed", "telemetry_changed", "rate_limit"}
}

func (s *rpcState) handle(ctx sdk.Context, req request) {
	switch req.Method {
	case "capabilities":
		s.ok(ctx, req.RequestID, map[string]any{
			"schema":  schema,
			"command": command,
			"widget":  widgetKey,
			"methods": s.methods(),
			"events":  s.events(),
		})
	case "get_status":
		s.handleGetStatus(ctx, req)
	case "get_permission_mode":
		s.handleGetPermissionMode(ctx, req)
	case "set_permission_mode":
		s.handleSetPermissionMode(ctx, req)
	case "get_review_mode":
		s.handleGetReviewMode(ctx, req)
	case "set_review_mode":
		s.handleSetReviewMode(ctx, req)
	case "get_profile_binding":
		s.ok(ctx, req.RequestID, profileBindingFor(ctx))
	case "clear_profile_binding":
		s.handleClearProfileBinding(ctx, req)
	case "get_auth_status":
		s.handleGetAuthStatus(ctx, req)
	case "reload_credentials":
		s.handleReloadCredentials(ctx, req)
	case "voice_status":
		s.handleVoiceStatus(ctx, req)
	case "voice_install", "voice_start", "voice_stop", "voice_cancel":
		s.handleVoiceAction(ctx, req)
	case "get_background_subagents":
		s.handleGetBackgroundSubagents(ctx, req)
	case "set_background_subagents":
		s.handleSetBackgroundSubagents(ctx, req)
	case "get_telemetry":
		s.handleGetTelemetry(ctx, req)
	case "set_telemetry":
		s.handleSetTelemetry(ctx, req)
	case "get_update_status":
		s.handleGetUpdateStatus(ctx, req)
	case "get_design_canvas":
		s.handleGetDesignCanvas(ctx, req)
	case "get_config":
		s.handleGetConfig(ctx, req)
	case "set_config":
		s.handleSetConfig(ctx, req)
	case "get_snapshot":
		s.handleGetSnapshot(ctx, req)
	case "list_sessions":
		s.handleListSessions(ctx, req)
	case "switch_session":
		s.handleSwitchSession(ctx, req)
	case "list_subagents":
		s.handleListSubagents(ctx, req)
	case "cancel_subagent":
		s.handleCancelSubagent(ctx, req)
	case "get_subagent_thread":
		s.handleGetSubagentThread(ctx, req)
	case "list_jobs":
		s.handleListJobs(ctx, req)
	case "cancel_job":
		s.handleCancelJob(ctx, req)
	case "get_job_output":
		s.handleGetJobOutput(ctx, req)
	case "get_changes":
		s.handleGetChanges(ctx, req)
	case "get_change_diff":
		s.handleGetChangeDiff(ctx, req)
	case "get_usage_stats":
		s.handleGetUsageStats(ctx, req)
	case "get_subscription_usage":
		s.handleSubscriptionUsage(ctx, req, "read")
	case "refresh_subscription_usage":
		s.handleSubscriptionUsage(ctx, req, "refresh")
	case "apply_profile":
		s.handleApplyProfile(ctx, req)
	case "save_profile":
		s.handleSaveProfile(ctx, req)
	case "list_agent_definitions":
		s.handleListAgentDefinitions(ctx, req)
	default:
		s.fail(ctx, req.RequestID, "method_not_supported", fmt.Sprintf("method %q is not implemented by the Go Desktop RPC", req.Method))
	}
}

// ── config home ──────────────────────────────────────────────────────────────

// configHome mirrors gentle-pi's resolveGentlePiConfigHome: an explicit
// GENTLE_PI_CONFIG_HOME, then <agent dir>/.., then ~/.pi.
func configHome() string {
	if v := os.Getenv("GENTLE_PI_CONFIG_HOME"); v != "" {
		return v
	}
	if v := os.Getenv("PIG_CODING_AGENT_DIR"); v != "" {
		return filepath.Join(filepath.Dir(v), "config")
	}
	if v := os.Getenv("PI_CODING_AGENT_DIR"); v != "" {
		return filepath.Join(filepath.Dir(v), "config")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".pi", "config")
}

func agentHome() string {
	if v := strings.TrimSpace(os.Getenv("PIG_CODING_AGENT_DIR")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("GENTLE_SHELL_HOME")); v != "" {
		return v
	}
	if v := os.Getenv("PI_CODING_AGENT_DIR"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".pi", "agent")
}

func execPath(ctx sdk.Context) (string, bool) {
	if v := os.Getenv("PIG_CODING_AGENT_DIR"); v != "" {
		ctxDir := filepath.Dir(v)
		_ = ctxDir
	}
	return "", false
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func readJSONFile(p string, out any) (bool, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, json.Unmarshal(raw, out)
}

func revOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])[:32]
}

// ── permission mode ──────────────────────────────────────────────────────────

func isPermissionMode(v string) bool {
	return v == "normal" || v == "auto" || v == "yolo" || v == "super-yolo"
}

// permissionDefaults reads the global saved default (permission-mode.json).
func permissionDarkDefault() string {
	p := filepath.Join(configHome(), "permission-mode.json")
	var doc struct {
		Schema string `json:"schema"`
		Mode   string `json:"mode"`
	}
	ok, err := readJSONFile(p, &doc)
	if err != nil || !ok || doc.Schema != "gentle-pi.permission-mode/v1" || !isPermissionMode(doc.Mode) {
		return "normal"
	}
	return doc.Mode
}

func (s *rpcState) handleGetPermissionMode(ctx sdk.Context, req request) {
	def := permissionDarkDefault()
	s.ok(ctx, req.RequestID, map[string]any{"mode": def, "default_mode": def})
}

func (s *rpcState) handleSetPermissionMode(ctx sdk.Context, req request) {
	var p struct {
		Mode    string `json:"mode"`
		Persist bool   `json:"persist"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || !isPermissionMode(p.Mode) {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid permission mode parameters")
		return
	}
	before := permissionDarkDefault()
	persisted := false
	if p.Persist {
		if err := writePermissionMode(p.Mode); err != nil {
			s.ok(ctx, req.RequestID, map[string]any{
				"mode": before, "default_mode": before, "persisted": false, "changed": false,
				"persist_error": map[string]any{"code": "default_unchanged", "message": "Default permission mode unchanged"},
			})
			return
		}
		persisted = true
	}
	after := permissionDarkDefault()
	if p.Persist {
		s.ok(ctx, req.RequestID, map[string]any{
			"mode": after, "default_mode": after, "persisted": persisted, "changed": after != before,
		})
		return
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"mode": after, "default_mode": after, "persisted": false, "changed": after != before,
	})
	s.emitEvent(ctx, "permission_mode_changed", map[string]any{"mode": after, "previous_mode": before, "default_mode": after, "persisted": false, "source": "desktop"})
}

func writePermissionMode(mode string) error {
	home := configHome()
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	p := filepath.Join(home, "permission-mode.json")
	body := fmt.Sprintf("{\"schema\":\"gentle-pi.permission-mode/v1\",\"mode\":%q}\n", mode)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ── review mode ──────────────────────────────────────────────────────────────

// gentleAiBinary finds the bundled gentle-ai; empty when absent.
func gentleAiBinary() string {
	candidates := []string{}
	if v := os.Getenv("GENTLE_AI_BIN"); v != "" {
		candidates = append(candidates, v)
	}
	// bundled next to the gentle-pi install
	candidates = append(candidates,
		filepath.Join(agentHome(), "..", "..", "runtime", "node_modules", "gentle-pi", ".gentle-ai", "v5.3.1", "gentle-ai.exe"),
	)
	for _, c := range candidates {
		if c != "" && pathExists(c) {
			return c
		}
	}
	return ""
}

type reviewStatus struct {
	Global     string `json:"global"`
	CloneLocal string `json:"clone_local"`
	Effective  string `json:"effective"`
	Source     string `json:"source"`
	Revision   string `json:"revision"`
}

func runReviewStatus() (*reviewStatus, error) {
	bin := gentleAiBinary()
	if bin == "" {
		return nil, fmt.Errorf("no gentle-ai")
	}
	cmd := exec.Command(bin, "review", "mode", "status", "--json")
	cmd.Env = os.Environ()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var doc struct {
		Schema string `json:"schema"`
		Status struct {
			Global     string `json:"global"`
			CloneLocal string `json:"clone_local"`
			Effective  string `json:"effective"`
			Source     string `json:"source"`
			Revision   string `json:"revision"`
		} `json:"status"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	if doc.Schema != "gentle-ai.review-mode/v1" {
		return nil, fmt.Errorf("unexpected review status schema")
	}
	st := &reviewStatus{
		Global: doc.Status.Global, CloneLocal: doc.Status.CloneLocal,
		Effective: doc.Status.Effective, Source: doc.Status.Source, Revision: doc.Status.Revision,
	}
	return st, nil
}

func wireScope(v string) string {
	switch v {
	case "on":
		return "enabled"
	case "off":
		return "disabled"
	default:
		return "unset"
	}
}

func reviewWire(st *reviewStatus) map[string]any {
	if st == nil {
		return map[string]any{
			"effective": "unknown", "source": "unknown",
			"scopes": map[string]any{"global": "unknown", "clone": "unknown"},
		}
	}
	eff := "disabled"
	if st.Effective == "on" {
		eff = "enabled"
	} else if st.Effective != "off" {
		eff = "unknown"
	}
	src := st.Source
	if src == "clone_local" {
		src = "clone"
	}
	if src == "" {
		src = "unknown"
	}
	return map[string]any{
		"effective": eff, "source": src,
		"scopes": map[string]any{"global": wireScope(st.Global), "clone": wireScope(st.CloneLocal)},
	}
}

func (s *rpcState) handleGetReviewMode(ctx sdk.Context, req request) {
	var p map[string]any
	_ = json.Unmarshal(req.Params, &p)
	if len(p) > 0 {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid get_review_mode parameters")
		return
	}
	st, err := runReviewStatus()
	if err != nil {
		s.ok(ctx, req.RequestID, reviewWire(nil))
		return
	}
	s.ok(ctx, req.RequestID, reviewWire(st))
}

func (s *rpcState) handleSetReviewMode(ctx sdk.Context, req request) {
	var p struct {
		Enabled           *bool  `json:"enabled"`
		Scope             string `json:"scope"`
		ConfirmationToken string `json:"confirmationToken"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Enabled == nil || (p.Scope != "clone" && p.Scope != "global") {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid set_review_mode parameters")
		return
	}
	st, err := runReviewStatus()
	if err != nil {
		s.fail(ctx, req.RequestID, "review_unavailable", "Review mode is not available in this session")
		return
	}
	wire := reviewWire(st)
	if p.ConfirmationToken == "" {
		// First call: a confirmation the human must see.
		word := "turn review mode on"
		if !*p.Enabled {
			word = "turn review mode off"
		}
		title := fmt.Sprintf("Turn review mode %s for this repository?", onOff(*p.Enabled))
		_ = word
		s.ok(ctx, req.RequestID, map[string]any{
			"status":             "confirmation_required",
			"enabled":            *p.Enabled,
			"scope":              p.Scope,
			"mode":               wire,
			"confirmation": map[string]any{
				"title":   title,
				"message": "Receipt-driven development is currently " + st.Effective + ".",
				"token":   confirmationToken(st, *p.Enabled, p.Scope),
			},
		})
		return
	}
	if p.ConfirmationToken != confirmationToken(st, *p.Enabled, p.Scope) {
		// stale token: answer a fresh confirmation
		s.ok(ctx, req.RequestID, map[string]any{
			"status":  "confirmation_required",
			"enabled": *p.Enabled,
			"scope":   p.Scope,
			"mode":    wire,
			"confirmation": map[string]any{
				"title":   "Turn review mode " + onOff(*p.Enabled) + " for this repository?",
				"message": "Receipt-driven development is currently " + st.Effective + ".",
				"token":   confirmationToken(st, *p.Enabled, p.Scope),
			},
		})
		return
	}
	if err := runReviewSet(*p.Enabled, p.Scope); err != nil {
		s.fail(ctx, req.RequestID, "review_unavailable", "The review mode change did not complete; re-read the mode")
		return
	}
	after, err2 := runReviewStatus()
	if err2 != nil {
		s.fail(ctx, req.RequestID, "review_unavailable", "The review mode change did not complete; re-read the mode")
		return
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"status":  "applied",
		"enabled": *p.Enabled,
		"scope":   p.Scope,
		"mode":    reviewWire(after),
	})
	s.emitEvent(ctx, "review_mode_changed", map[string]any{"mode": reviewWire(after), "previous_mode": wire})
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func confirmationToken(st *reviewStatus, enabled bool, scope string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%v|%s", st.Effective, st.Source, st.Global, enabled, scope)))
	return hex.EncodeToString(h[:])
}

func runReviewSet(enabled bool, scope string) error {
	bin := gentleAiBinary()
	if bin == "" {
		return fmt.Errorf("no gentle-ai")
	}
	word := "disable"
	if enabled {
		word = "enable"
	}
	args := []string{"review", "mode", word, "--scope", scope, "--cwd", cwdOfProcess()}
	cmd := exec.Command(bin, args...)
	cmd.Env = os.Environ()
	_, err := cmd.CombinedOutput()
	return err
}

func cwdOfProcess() string {
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// ── config stores ────────────────────────────────────────────────────────────

type storeDef struct {
	scope      string
	readOnly   bool
	targets    []string
	file       func() string
	layers     []map[string]any
}

func storeScope(store string) string {
	switch store {
	case "models", "subagents", "persona", "mcp", "pi_settings":
		return "global+project"
	case "pins":
		return "local+repo"
	default:
		return "global"
	}
}

func storeReadOnly(store string) bool {
	switch store {
	case "models", "subagents", "managed_assets", "mcp", "pi_settings", "claude_bridge":
		return true
	}
	return false
}

func storeTargets(store string) []string {
	switch store {
	case "models", "subagents", "managed_assets", "mcp", "pi_settings", "claude_bridge":
		return nil
	case "pins":
		return []string{"local", "repo"}
	default:
		return []string{"global"}
	}
}

func storeFilePath(store string) string {
	home := configHome()
	switch store {
	case "profiles":
		return filepath.Join(home, "profiles.json")
	case "profile_fallbacks":
		return filepath.Join(home, "profile-fallbacks.json")
	case "pins":
		return filepath.Join(home, "pins.json")
	case "persona":
		return filepath.Join(home, "persona.json")
	case "banner":
		return filepath.Join(home, "banner.json")
	case "notifications":
		return filepath.Join(home, "notifications.json")
	case "mcp":
		return filepath.Join(agentHome(), "mcp.json")
	case "pi_settings":
		return filepath.Join(agentHome(), "settings.json")
	case "claude_bridge":
		return filepath.Join(home, "claude-bridge.json")
	default:
		return ""
	}
}

var knownStores = []string{
	"profiles", "models", "profile_fallbacks", "subagents", "pins",
	"managed_assets", "persona", "banner", "notifications",
	"mcp", "pi_settings", "claude_bridge",
}

func isKnownStore(s string) bool {
	for _, k := range knownStores {
		if k == s {
			return true
		}
	}
	return false
}

// configState builds the wire answer for one store.
func configState(store string) map[string]any {
	scope := storeScope(store)
	ro := storeReadOnly(store)
	status := "missing"
	value := map[string]any{}
	layers := []map[string]any{}
	var revision string

	if p := storeFilePath(store); p != "" {
		raw, err := os.ReadFile(p)
		if err == nil {
			status = "ok"
			_ = json.Unmarshal(raw, &value)
			if value == nil {
				value = map[string]any{}
			}
			revision = revOf(raw)
		} else if err != nil && !os.IsNotExist(err) {
			status = "invalid"
		}
	}
	if revision == "" {
		revision = "sha256:" + strings.Repeat("0", 32)
	}
	// One layer per scope of the store.
	for _, l := range layersFor(store) {
		layers = append(layers, map[string]any{"source": l, "status": status})
	}
	out := map[string]any{
		"store": store, "scope": scope, "readOnly": ro, "status": status,
		"revision": revision, "layers": layers,
	}
	if status == "ok" || store == "pins" {
		switch store {
		case "mcp":
			servers := []map[string]any{}
			if raw, ok := value["mcpServers"].(map[string]any); ok {
				for name, v := range raw {
					m, _ := v.(map[string]any)
					en := true
					if b, ok := m["enabled"].(bool); ok { en = b }
					transport := "stdio"
					if _, ok := m["url"]; ok { transport = "http" }
					servers = append(servers, map[string]any{"name": name, "transport": transport, "enabled": en})
				}
			}
			out["value"] = map[string]any{"servers": servers, "truncated": false, "omitted": 0}
		case "pi_settings":
			out["value"] = map[string]any{
				"defaultProvider": value["defaultProvider"], "defaultModel": value["defaultModel"],
				"defaultThinkingLevel": value["defaultThinkingLevel"], "enabledModels": []any{}, "extensions": []any{}, "truncated": false,
			}
		case "claude_bridge":
			plan := any(nil)
			if p, ok := value["provider"].(map[string]any); ok { plan = p["plan"] }
			out["value"] = map[string]any{"plan": plan}
		default:
			out["value"] = value
		}
	}
	if !ro {
		ts := []map[string]any{}
		for _, t := range storeTargets(store) {
			ts = append(ts, map[string]any{"target": t, "status": status, "writeRevision": revision})
		}
		out["writeTargets"] = ts
	}
	return out
}

func layersFor(store string) []string {
	switch storeScope(store) {
	case "global+project":
		return []string{"global", "project"}
	case "local+repo":
		return []string{"local", "repo"}
	default:
		return []string{"global"}
	}
}

func (s *rpcState) handleGetConfig(ctx sdk.Context, req request) {
	var p struct {
		Store string `json:"store"`
	}
	_ = json.Unmarshal(req.Params, &p)
	store := p.Store
	if store == "" {
		s.fail(ctx, req.RequestID, "unknown_store", "Unknown Desktop config store")
		return
	}
	if !isKnownStore(store) {
		s.fail(ctx, req.RequestID, "unknown_store", "Unknown Desktop config store")
		return
	}
	s.ok(ctx, req.RequestID, configState(store))
}

func (s *rpcState) handleSetConfig(ctx sdk.Context, req request) {
	var p struct {
		Store            string          `json:"store"`
		Data             json.RawMessage `json:"data"`
		ExpectedRevision string          `json:"expectedRevision"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid set_config parameters")
		return
	}
	if p.Store == "" || !isKnownStore(p.Store) {
		s.fail(ctx, req.RequestID, "unknown_store", "Unknown Desktop config store")
		return
	}
	if storeReadOnly(p.Store) {
		s.fail(ctx, req.RequestID, "read_only", "This config store is read-only")
		return
	}
	if p.ExpectedRevision == "" {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid expectedRevision")
		return
	}
	cur := configState(p.Store)
	if cur["revision"] != p.ExpectedRevision {
		s.fail(ctx, req.RequestID, "revision_conflict", "The config store changed since it was read")
		return
	}
	path := storeFilePath(p.Store)
	if path == "" {
		s.fail(ctx, req.RequestID, "write_failed", "No file backs this store")
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.fail(ctx, req.RequestID, "write_failed", err.Error())
		return
	}
	body, err := json.Marshal(p.Data)
	if err != nil {
		s.fail(ctx, req.RequestID, "invalid_data", "The config data is not valid JSON")
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		s.fail(ctx, req.RequestID, "write_failed", err.Error())
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		s.fail(ctx, req.RequestID, "write_failed", err.Error())
		return
	}
	after := configState(p.Store)
	changed := after["revision"] != cur["revision"]
	target := "global"
	if t := storeTargets(p.Store); len(t) > 0 {
		target = t[0]
	}
	writeRevision := fmt.Sprint(after["revision"])
	if ts, ok := after["writeTargets"].([]map[string]any); ok && len(ts) > 0 {
		for _, t := range ts {
			if t["target"] == target {
				writeRevision = fmt.Sprint(t["writeRevision"])
			}
		}
	}
	out := map[string]any{}
	for k, v := range after {
		out[k] = v
	}
	out["writeTarget"] = target
	out["writeRevision"] = writeRevision
	out["changed"] = changed
	s.ok(ctx, req.RequestID, out)
	s.emitEvent(ctx, "config_changed", map[string]any{
		"store": p.Store, "scope": storeScope(p.Store), "revision": after["revision"],
		"source": "desktop", "writeTarget": target, "writeRevision": writeRevision,
	})
	rememberWatcherState(p.Store)
}

// pushSessionSnapshot emits the sections that changed, as gentle-pi's feed does.
func (s *rpcState) pushSessionSnapshot(ctx sdk.Context, sections map[string]any) {
	s.emitEvent(ctx, "session_snapshot", map[string]any{"sections": sections})
}

func contextSection(ctx sdk.Context) any {
	if u, err := ctx.GetContextUsage(); err == nil && u != nil {
		return map[string]any{"percent": u.Percent, "tokens": u.Tokens, "window": u.ContextWindow}
	}
	return nil
}

// ── snapshot ─────────────────────────────────────────────────────────────────

func (s *rpcState) handleGetSnapshot(ctx sdk.Context, req request) {
	var p struct {
		Sections []string `json:"sections"`
	}
	_ = json.Unmarshal(req.Params, &p)
	want := map[string]bool{}
	for _, sec := range p.Sections {
		want[sec] = true
	}
	session := map[string]any{}
	if want["context"] || len(want) == 0 {
		if u, err := ctx.GetContextUsage(); err == nil && u != nil {
			session["context"] = map[string]any{
				"percent": u.Percent, "tokens": u.Tokens, "window": u.ContextWindow,
			}
		} else {
			session["context"] = nil
		}
	}
	if want["todo"] || len(want) == 0 {
		if sec, ok := todoSectionIfAny(); ok {
			session["todo"] = sec
		}
	}
	if want["activity"] || len(want) == 0 {
		session["activity"] = activitySection()
	}
	if want["commands"] || len(want) == 0 {
		session["commands"] = readCommands(ctx)
	}
	if want["pendingQuestion"] {
		session["pendingQuestion"] = pendingSection()
	}
	if want["profiles"] {
		if sec := profilesSection(); sec != nil {
			session["profiles"] = sec
		} else {
			session["profiles"] = nil
		}
	}
	s.mu.Lock()
	seq := s.seq
	s.mu.Unlock()
	s.ok(ctx, req.RequestID, map[string]any{
		"schema":   schema,
		"sequence": seq,
		"state": map[string]any{
			"session": session,
		},
	})
}

func readTodo() map[string]any {
	p := filepath.Join(configHome(), "todo.json")
	var items []map[string]any
	if ok, err := readJSONFile(p, &items); err != nil || !ok {
		return map[string]any{
			"items":     []any{},
			"progress":  map[string]any{"done": 0, "total": 0, "open": 0},
			"current":   nil,
			"truncated": false,
		}
	}
	return map[string]any{
		"items": items,
		"progress": map[string]any{
			"done": countStatus(items, "done"), "total": len(items),
			"open": len(items) - countStatus(items, "done"),
		},
		"current":   nil,
		"truncated": false,
	}
}

func countStatus(items []map[string]any, st string) int {
	n := 0
	for _, it := range items {
		if fmt.Sprint(it["status"]) == st {
			n++
		}
	}
	return n
}

func readCommands(ctx sdk.Context) map[string]any {
	cmds, err := ctx.GetCommands()
	if err != nil {
		return map[string]any{"items": []any{}, "truncated": false}
	}
	items := make([]map[string]any, 0, len(cmds))
	for _, c := range cmds {
		src := c.Source
		if src == "" {
			src = "extension"
		}
		var desc any
		if c.Description != "" {
			desc = c.Description
		}
		items = append(items, map[string]any{
			"name": c.Name, "description": desc, "args": nil,
			"terminal": false, "rpc": true, "source": src,
		})
	}
	return map[string]any{"items": items, "truncated": false}
}

// ── sessions ─────────────────────────────────────────────────────────────────

func projectName(cwd string) string {
	p, err := url.Parse(cwd)
	_ = p
	if err != nil || cwd == "" {
		return "unknown"
	}
	clean := strings.TrimRight(filepath.ToSlash(cwd), "/")
	if clean == "" {
		return "unknown"
	}
	name := filepath.Base(clean)
	if name == "" || name == "." || name == "/" {
		return "unknown"
	}
	return name
}

func truncateText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (s *rpcState) handleListSessions(ctx sdk.Context, req request) {
	var p struct {
		Scope  string `json:"scope"`
		Limit  int    `json:"limit"`
		Cursor string `json:"cursor"`
	}
	_ = json.Unmarshal(req.Params, &p)
	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 50 {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid list_sessions limit")
		return
	}
	cwd := ctx.Cwd()
	currentID, _ := ctx.GetSessionID()
	var infos []sdk.SessionInfo
	var err error
	if p.Scope == "all" {
		infos, err = sdk.SessionManagerListAll(ctx, nil, nil)
	} else {
		infos, err = sdk.SessionManagerList(ctx, cwd, nil, nil)
	}
	if err != nil {
		s.ok(ctx, req.RequestID, map[string]any{"sessions": []any{}, "nextCursor": nil})
		return
	}
	sort.SliceStable(infos, func(i, j int) bool { return infos[i].Modified.After(infos[j].Modified) })
	entries := make([]map[string]any, 0, len(infos))
	for _, in := range infos {
		e := map[string]any{
			"id":           in.ID,
			"modified":     in.Modified.UnixMilli(),
			"firstMessage": truncateText(in.FirstMessage, 200),
			"project":      projectName(in.Cwd),
			"current":      in.ID == currentID,
		}
		if in.Name != nil {
			e["name"] = *in.Name
		}
		if in.MessageCount > 0 {
			e["messageCount"] = in.MessageCount
		}
		entries = append(entries, e)
	}
	// cursor is the opaque id of the last entry of the previous page
	start := 0
	if p.Cursor != "" {
		for i, e := range entries {
			if fmt.Sprint(e["id"]) == p.Cursor {
				start = i + 1
				break
			}
		}
	}
	end := start + p.Limit
	if end > len(entries) {
		end = len(entries)
	}
	page := entries[start:end]
	var next any
	if end < len(entries) {
		next = page[len(page)-1]["id"]
	}
	s.ok(ctx, req.RequestID, map[string]any{"sessions": page, "nextCursor": next})
}

func (s *rpcState) handleSwitchSession(ctx sdk.Context, req request) {
	var p struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.ID == "" || len(p.ID) > 256 {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid switch_session parameters")
		return
	}
	cwd := ctx.Cwd()
	path, err := sdk.SessionManagerFindByID(ctx, cwd, p.ID, nil)
	if err != nil || path == nil || *path == "" {
		s.fail(ctx, req.RequestID, "not_found", "No session with that id in the requested scope")
		return
	}
	currentID, _ := ctx.GetSessionID()
	if currentID == p.ID {
		s.ok(ctx, req.RequestID, map[string]any{"id": p.ID, "changed": false})
		return
	}
	if _, err := ctx.SwitchSession(*path, nil); err != nil {
		s.fail(ctx, req.RequestID, "switch_failed", err.Error())
		return
	}
	s.ok(ctx, req.RequestID, map[string]any{"id": p.ID, "changed": true})
}

// keep time referenced
var _ = time.Now

// ── subagents (tasks persisted under <agent home>/gentle-agents/tasks) ──────

func tasksDir() string {
	return filepath.Join(agentHome(), "gentle-agents", "tasks")
}

type taskRecord struct {
	ID         string `json:"id"`
	Agent      string `json:"agent"`
	Mode       string `json:"mode"`
	Status     string `json:"status"`
	Label      string `json:"label"`
	CreatedAt  int64  `json:"createdAt"`
	StartedAt  int64  `json:"startedAt"`
	EndedAt    int64  `json:"endedAt"`
	Model      string `json:"model"`
	Thinking   string `json:"thinking"`
	SessionPath string `json:"sessionPath"`
	Error      string `json:"error"`
	Turns      int    `json:"turns"`
	ToolCalls  int    `json:"toolCalls"`
	Cost       float64 `json:"cost"`
	Tokens     struct {
		Total int `json:"total"`
		Input int `json:"input"`
		Output int `json:"output"`
		Cache int `json:"cache"`
	} `json:"tokens"`
}

type storedTask struct {
	Task   taskRecord      `json:"task"`
	Thread json.RawMessage `json:"thread"`
}

// taskStep maps a task status to the closed DesktopAgentStep vocabulary.
func taskStep(status string) string {
	switch status {
	case "queued":
		return "queued"
	case "running", "in_progress", "started":
		return "running"
	case "waiting", "awaiting_input":
		return "waiting"
	case "completed", "done":
		return "completed"
	case "failed", "error":
		return "failed"
	case "cancelled", "canceled", "aborted":
		return "cancelled"
	case "timed_out", "timeout":
		return "timed_out"
	default:
		if status == "" {
			return "queued"
		}
		return "running"
	}
}

func loadStoredTasks() []storedTask {
	dir := tasksDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []storedTask
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var st storedTask
		if json.Unmarshal(raw, &st) != nil || st.Task.ID == "" {
			continue
		}
		out = append(out, st)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Task.CreatedAt > out[j].Task.CreatedAt })
	return out
}

// agentEntry projects a stored task into the DesktopAgent wire shape.
func agentEntry(t taskRecord) map[string]any {
	step := taskStep(t.Status)
	model := any(nil)
	if t.Model != "" {
		model = t.Model
	}
	thinking := any(nil)
	if t.Thinking != "" {
		thinking = t.Thinking
	}
	turns := any(nil)
	if t.Turns > 0 {
		turns = t.Turns
	}
	toolCalls := any(nil)
	if t.ToolCalls > 0 {
		toolCalls = t.ToolCalls
	}
	usage := map[string]any{"total": t.Tokens.Total, "cost": t.Cost}
	if t.Tokens.Input > 0 {
		usage["input"] = t.Tokens.Input
	}
	if t.Tokens.Output > 0 {
		usage["output"] = t.Tokens.Output
	}
	if t.Tokens.Cache > 0 {
		usage["cache"] = t.Tokens.Cache
	}
	return map[string]any{
		"id": t.ID, "agent": t.Agent, "status": step, "model": model,
		"thinking": thinking, "lastStep": step, "turns": turns,
		"toolCalls": toolCalls, "usage": usage,
	}
}

func (s *rpcState) handleListSubagents(ctx sdk.Context, req request) {
	var p map[string]any
	if err := json.Unmarshal(req.Params, &p); err != nil || len(p) > 0 {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid list_subagents parameters")
		return
	}
	// The live owner (gentle-pi's TS extension) is the source of truth: ask it
	// through the bridge. With no bridge, read the durable task files on disk.
	if a, answered := askBridge(ctx, "agents", "list", nil); answered {
		if a.OK {
			s.ok(ctx, req.RequestID, bridgeData(a))
			return
		}
		s.bridgeFail(ctx, req, a, "agents_unavailable", "The subagent owner is unavailable for this session")
		return
	}
	entries := []map[string]any{}
	for _, st := range loadStoredTasks() {
		entries = append(entries, agentEntry(st.Task))
	}
	s.ok(ctx, req.RequestID, map[string]any{"agents": mergeSidecarAgents(entries)})
}

func findStoredTask(id string) *storedTask {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(tasksDir(), id+".json"))
	if err != nil {
		return nil
	}
	var st storedTask
	if json.Unmarshal(raw, &st) != nil || st.Task.ID == "" {
		return nil
	}
	return &st
}

func (s *rpcState) handleCancelSubagent(ctx sdk.Context, req request) {
	var p struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.ID == "" {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid cancel_subagent parameters")
		return
	}
	if a, answered := askBridge(ctx, "agents", "cancel", map[string]any{"id": p.ID}); answered {
		if a.OK {
			s.ok(ctx, req.RequestID, bridgeData(a))
			return
		}
		s.bridgeFail(ctx, req, a, "not_found", "No subagent with that id in this session")
		return
	}
	if run, ok := findSidecarRun(p.ID); ok {
		_ = ctx.Events().Emit("pi-subagents:control", map[string]any{"op": "cancel", "id": p.ID})
		s.ok(ctx, req.RequestID, map[string]any{"agent": projectSidecarRun(run), "requested": true, "changed": false})
		return
	}
	if st := findStoredTask(p.ID); st != nil {
		s.fail(ctx, req.RequestID, "agents_unavailable", "The subagent owner is unavailable for this session")
		return
	}
	s.fail(ctx, req.RequestID, "not_found", "No subagent with that id in this session")
}

func (s *rpcState) handleGetSubagentThread(ctx sdk.Context, req request) {
	var p struct {
		ID          string `json:"id"`
		SinceVersion *uint64 `json:"sinceVersion"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.ID == "" {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid get_subagent_thread parameters")
		return
	}
	if a, answered := askBridge(ctx, "agents", "thread", map[string]any{"id": p.ID}); answered {
		if a.OK {
			s.ok(ctx, req.RequestID, bridgeData(a))
			return
		}
		s.bridgeFail(ctx, req, a, "not_found", "No subagent with that id in this session")
		return
	}
	st := findStoredTask(p.ID)
	if st == nil {
		if thread, ok := agentThreadFromSidecar(p.ID); ok {
			s.ok(ctx, req.RequestID, thread)
			return
		}
		s.fail(ctx, req.RequestID, "not_found", "No subagent with that id in this session")
		return
	}
	items := []map[string]any{}
	var thread struct {
		Items []map[string]any `json:"items"`
	}
	if json.Unmarshal(st.Thread, &thread) == nil {
		for _, it := range thread.Items {
			items = append(items, it)
		}
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"id": p.ID, "version": 1, "items": items, "dropped": 0, "truncated": false,
	})
}

// ── background jobs (the TS JobRegistry lives in memory) ────────────────────

func (s *rpcState) handleListJobs(ctx sdk.Context, req request) {
	var p map[string]any
	if err := json.Unmarshal(req.Params, &p); err != nil || len(p) > 0 {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid list_jobs parameters")
		return
	}
	s.ok(ctx, req.RequestID, map[string]any{"jobs": jobsListProjection()})
}

func (s *rpcState) handleCancelJob(ctx sdk.Context, req request) {
	var p struct { ID string `json:"id"` }
	if err := json.Unmarshal(req.Params, &p); err != nil || p.ID == "" {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid cancel_job parameters")
		return
	}
	j := findJob(p.ID)
	if j == nil {
		s.fail(ctx, req.RequestID, "not_found", "No background job with that id in this session")
		return
	}
	bgMu.Lock()
	changed := false
	if j.Status == "running" {
		if j.cancel != nil { j.cancel() }
		changed = true
	}
	proj := jobProjection(j)
	bgMu.Unlock()
	s.ok(ctx, req.RequestID, map[string]any{"job": proj, "changed": changed})
	bgEmitUpdate()
}

func (s *rpcState) handleGetJobOutput(ctx sdk.Context, req request) {
	var p struct { ID string `json:"id"` }
	if err := json.Unmarshal(req.Params, &p); err != nil || p.ID == "" {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid get_job_output parameters")
		return
	}
	j := findJob(p.ID)
	if j == nil {
		s.fail(ctx, req.RequestID, "not_found", "No background job with that id in this session")
		return
	}
	bgMu.Lock()
	proj := jobProjection(j)
	bgMu.Unlock()
	out, trunc := jobTailOutput(j)
	s.ok(ctx, req.RequestID, map[string]any{"job": proj, "output": out, "truncated": trunc})
}

// ── uncommitted changes (git in the session's working directory) ────────────

func gitOut(cwd string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", cwd}, args...)...)
	out, err := cmd.Output()
	return string(out), err
}

func changeStatus(code string) string {
	switch code {
	case "M":
		return "modified"
	case "A":
		return "added"
	case "D":
		return "deleted"
	case "R", "C":
		return "renamed"
	case "?":
		return "untracked"
	default:
		return "modified"
	}
}

func (s *rpcState) handleGetChanges(ctx sdk.Context, req request) {
	var p map[string]any
	if err := json.Unmarshal(req.Params, &p); err != nil || len(p) > 0 {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid get_changes parameters")
		return
	}
	cwd := ctx.Cwd()
	out, err := gitOut(cwd, "status", "--porcelain=v1", "-z")
	if err != nil {
		s.fail(ctx, req.RequestID, "changes_unavailable", "Changes are unavailable for this session")
		return
	}
	label := filepath.Base(strings.TrimRight(filepath.ToSlash(cwd), "/"))
	if label == "" || label == "." || label == "/" {
		label = "unknown"
	}
	root := map[string]any{"id": "root-1", "label": label}
	numstat := gitNumstat(cwd)
	files := []map[string]any{}
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		code := string(e[0])
		path := e[3:]
		// Renames carry the source path as the next NUL-separated field.
		if code == "R" || code == "C" {
			i++
		}
		if len(files) >= 200 {
			finishChanges(s, ctx, req, root, files, true)
			return
		}
		added, deleted := 0, 0
		if n, ok := numstat[path]; ok {
			added, deleted = n[0], n[1]
		}
		if code == "?" {
			if data, err := os.ReadFile(filepath.Join(cwd, path)); err == nil {
				added = strings.Count(string(data), "\n")
			}
		}
		files = append(files, map[string]any{
			"root": "root-1", "path": path, "status": changeStatus(code),
			"added": added, "deleted": deleted,
		})
	}
	finishChanges(s, ctx, req, root, files, false)
}

func finishChanges(s *rpcState, ctx sdk.Context, req request, root map[string]any, files []map[string]any, truncated bool) {
	roots := []map[string]any{}
	if len(files) > 0 {
		roots = append(roots, root)
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"roots": roots, "files": files, "truncated": truncated,
	})
}

func (s *rpcState) handleGetChangeDiff(ctx sdk.Context, req request) {
	var p struct {
		Root string `json:"root"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Root == "" || p.Path == "" {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid get_change_diff parameters")
		return
	}
	if strings.Contains(p.Path, "..") {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid get_change_diff parameters")
		return
	}
	cwd := ctx.Cwd()
	out, err := gitOut(cwd, "diff", "HEAD", "--", p.Path)
	if err != nil || out == "" {
		out, err = gitOut(cwd, "diff", "--", p.Path)
	}
	if err != nil {
		s.fail(ctx, req.RequestID, "changes_unavailable", "Changes are unavailable for this session")
		return
	}
	const maxDiff = 256 * 1024
	truncated := false
	if len(out) > maxDiff {
		out = out[:maxDiff]
		truncated = true
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"root": p.Root, "path": p.Path, "diff": out, "truncated": truncated,
	})
}

// ── usage stats and subscription usage ───────────────────────────────────────

// handleGetUsageStats aggregates the local session history like /gentle:stats.
func (s *rpcState) handleGetUsageStats(ctx sdk.Context, req request) {
	var p struct {
		Range string `json:"range"`
		Scope string `json:"scope"`
	}
	_ = json.Unmarshal(req.Params, &p)
	rng, scope := p.Range, p.Scope
	if rng != "7d" && rng != "30d" && rng != "all" {
		rng = "7d"
	}
	if scope != "all" {
		scope = "project"
	}
	s.ok(ctx, req.RequestID, collectUsageStats(ctx.Cwd(), scope, rng))
}

func (s *rpcState) handleSubscriptionUsage(ctx sdk.Context, req request, op string) {
	var p struct {
		Provider string `json:"provider"`
	}
	_ = json.Unmarshal(req.Params, &p)
	args := map[string]any{}
	if p.Provider != "" {
		args["provider"] = p.Provider
	}
	if a, answered := askBridge(ctx, "usage", op, args); answered {
		if a.OK {
			s.ok(ctx, req.RequestID, bridgeData(a))
			return
		}
		// No owner (gentle-pi's gentle-shell.ts is not loaded): report an
		// unavailable provider instead of an error, so the app shows no
		// failure banner.
	}
	name := p.Provider
	if name == "" {
		name = "providers"
	}
	entry := map[string]any{
		"provider": name, "status": "unavailable", "plan": nil, "fetchedAt": nil,
		"note": "No subscription usage provider is available in this session", "limits": []any{},
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"provider": name, "status": "unavailable", "plan": nil, "fetchedAt": nil,
		"note": "No subscription usage provider is available in this session", "limits": []any{},
		"providers": []map[string]any{entry},
	})
	s.emitEvent(ctx, "rate_limit", map[string]any{"source": "refresh", "snapshots": providerSnapshots()})
}

// ── agent definitions ────────────────────────────────────────────────────────

func agentDirs() []string {
	home := agentHome()
	wd, _ := os.Getwd()
	return []string{filepath.Join(home, "agents"), filepath.Join(wd, ".pi", "agents")}
}

func (s *rpcState) handleListAgentDefinitions(ctx sdk.Context, req request) {
	cwd := ctx.Cwd()
	dirs := []struct {
		dir   string
		scope string
		source string
	}{
		{filepath.Join(agentHome(), "agents"), "global", "user"},
		{filepath.Join(cwd, ".pi", "agents"), "project", "project"},
		{filepath.Join(cwd, ".agents"), "project", "project"},
	}
	agents := []map[string]any{}
	for _, d := range dirs {
		entries, err := os.ReadDir(d.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			fm := readAgentFrontmatter(filepath.Join(d.dir, e.Name()))
			desc := fmt.Sprint(fm["description"])
			entry := map[string]any{
				"name": name, "description": desc, "scope": d.scope, "source": d.source,
				"model": nil, "thinking": nil, "mode": nil, "tools": []any{}, "toolsTruncated": false,
			}
			if v, ok := fm["model"]; ok { entry["model"] = v }
			if v, ok := fm["thinking"]; ok { entry["thinking"] = v }
			if v, ok := fm["mode"]; ok { entry["mode"] = v }
			if v, ok := fm["tools"]; ok { entry["tools"] = v }
			agents = append(agents, entry)
		}
	}
	sort.SliceStable(agents, func(i, j int) bool {
		return fmt.Sprint(agents[i]["name"]) < fmt.Sprint(agents[j]["name"])
	})
	truncated := false
	if len(agents) > 200 {
		agents = agents[:200]
		truncated = true
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"agents": agents, "truncated": truncated,
		"problems":          map[string]any{"invalid": 0, "notices": 0},
		"subagentDefaults":  map[string]any{"model": nil, "thinking": nil, "mode": "task"},
		"defaultOrchestrator": map[string]any{"status": "missing"},
	})
}

// ── profiles ─────────────────────────────────────────────────────────────────

func (s *rpcState) handleApplyProfile(ctx sdk.Context, req request) {
	var p struct {
		Profile string `json:"profile"`
		Name    string `json:"name"`
		Mode    string `json:"mode"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid apply_profile parameters")
		return
	}
	name := p.Profile
	if name == "" { name = p.Name }
	if name == "" {
		s.fail(ctx, req.RequestID, "invalid_request", "Invalid apply_profile parameters")
		return
	}
	mode := p.Mode
	if mode == "" { mode = "session" }
	path := filepath.Join(configHome(), "profiles.json")
	var doc map[string]any
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &doc) != nil {
		s.fail(ctx, req.RequestID, "profile_unavailable", "No saved profiles are available in this session")
		return
	}
	profiles, _ := doc["profiles"].(map[string]any)
	if _, ok := profiles[name]; !ok {
		s.fail(ctx, req.RequestID, "unknown_profile", "No saved profile named "+name)
		return
	}
	if mode == "default" {
		doc["active"] = name
		if b, err := json.MarshalIndent(doc, "", "  "); err == nil {
			_ = os.WriteFile(path, append(b, '\n'), 0o600)
		}
	}
	s.bindProfileForSession(ctx, name)
	s.ok(ctx, req.RequestID, map[string]any{"profile": name, "mode": mode, "status": "applied", "notes": []any{}})
	s.emitEvent(ctx, "profile_applied", map[string]any{"profile": name, "mode": mode, "source": "desktop"})
}

// ── bridge to gentle-pi's TypeScript owner services ──────────────────────────
//
// Background jobs, subagents and subscription usage are owned by TypeScript
// extensions whose API is a JS function object; it cannot cross a process
// boundary. A tiny companion TS extension (gentle-desktop-bridge.ts) answers
// those service channels, keeps the objects, and forwards plain JSON over the
// shared event bus. This is that client.
//
// Everything here is best-effort: a missing bridge or a slow answer degrades
// to whatever the pure-Go fallback can say, never to an error GPUI cannot
// read.

const (
	bridgeAskChannel  = "gentle-desktop-go:ask"
	bridgeReplyChannel = "gentle-desktop-go:answer"
	bridgeTimeout     = 1500 * time.Millisecond
)

type bridgeAnswer struct {
	ID    string          `json:"id"`
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *rpcError       `json:"error"`
}

// askBridge sends one request to the TS bridge and waits briefly for its
// answer. ok is false when no bridge answered in time.
// bridgeLoaded reports whether the launcher loaded the TS bridge extension.
// Without it the owner services it forwards are unavailable, so a call skips
// the wait instead of timing out on every jobs/agents/usage request.
func bridgeLoaded() bool {
	return os.Getenv("GENTLE_DESKTOP_BRIDGE") == "1"
}

func askBridge(ctx sdk.Context, service, op string, args map[string]any) (*bridgeAnswer, bool) {
	if !bridgeLoaded() {
		return nil, false
	}
	id := fmt.Sprintf("go-%d", time.Now().UnixNano())
	reply := make(chan *bridgeAnswer, 1)
	unsubscribe, err := ctx.Events().On(bridgeReplyChannel, func(_ sdk.Context, data any) error {
		raw, err := json.Marshal(data)
		if err != nil {
			return nil
		}
		var a bridgeAnswer
		if json.Unmarshal(raw, &a) != nil || a.ID != id {
			return nil
		}
		select {
		case reply <- &a:
		default:
		}
		return nil
	})
	if err != nil {
		return nil, false
	}
	defer unsubscribe()
	if err := ctx.Events().Emit(bridgeAskChannel, map[string]any{
		"id": id, "service": service, "op": op, "args": args,
	}); err != nil {
		return nil, false
	}
	select {
	case a := <-reply:
		return a, true
	case <-time.After(bridgeTimeout):
		return nil, false
	}
}

// bridgeFail answers GPUI with the bridge's own error code, or the fallback
// code when no bridge answered.
func (s *rpcState) bridgeFail(ctx sdk.Context, req request, a *bridgeAnswer, fallbackCode, fallbackMsg string) {
	if a != nil && a.Error != nil {
		s.fail(ctx, req.RequestID, a.Error.Code, a.Error.Message)
		return
	}
	s.fail(ctx, req.RequestID, fallbackCode, fallbackMsg)
}

// bridgeData turns the bridge's data object into the map s.ok expects.
func bridgeData(a *bridgeAnswer) map[string]any {
	if a == nil || len(a.Data) == 0 {
		return map[string]any{}
	}
	var out map[string]any
	if json.Unmarshal(a.Data, &out) != nil || out == nil {
		return map[string]any{}
	}
	return out
}
