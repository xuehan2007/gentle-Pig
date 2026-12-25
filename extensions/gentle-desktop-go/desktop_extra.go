package gentledesktopgo

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// ── telemetry (gentle-ai owns it; we keep the same file it reads) ────────────

const telemetrySchema = "gentle-ai.telemetry/v1"

// telemetryPath is where gentle-ai stores the anonymous-usage consent:
// `<config home>/telemetry.json` (see gentle-ai's telemetry store).
func telemetryPath() string {
	return filepath.Join(configHome(), "telemetry.json")
}

type telemetryFile struct {
	Schema  string `json:"schema"`
	Enabled *bool  `json:"enabled,omitempty"`
	Locked  *bool  `json:"locked,omitempty"`
	Source  string `json:"source,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// readTelemetry mirrors the payload get_telemetry and set_telemetry answer:
// `enabled`, `source`, `reason`, `toggle` (on|off|unset) and `locked`.
func readTelemetry() map[string]any {
	enabled := false
	toggle := "unset"
	source := "default"
	reason := ""
	locked := false
	if raw, err := os.ReadFile(telemetryPath()); err == nil {
		var f telemetryFile
		if json.Unmarshal(raw, &f) == nil {
			if f.Enabled != nil {
				enabled = *f.Enabled
				if enabled {
					toggle = "on"
				} else {
					toggle = "off"
				}
			}
			if f.Source != "" {
				source = f.Source
			}
			reason = f.Reason
			if f.Locked != nil {
				locked = *f.Locked
			}
		}
	}
	if env := strings.TrimSpace(os.Getenv("GENTLE_AI_TELEMETRY")); env != "" {
		switch strings.ToLower(env) {
		case "on", "1", "true":
			enabled, toggle, source = true, "on", "environment"
		case "off", "0", "false":
			enabled, toggle, source = false, "off", "environment"
		}
	}
	return map[string]any{
		"enabled": enabled,
		"source":  source,
		"reason":  reason,
		"toggle":  toggle,
		"locked":  locked,
	}
}

func (s *rpcState) handleGetTelemetry(ctx sdk.Context, req request) {
	s.ok(ctx, req.RequestID, readTelemetry())
}

func (s *rpcState) handleSetTelemetry(ctx sdk.Context, req request) {
	var p struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.fail(ctx, req.RequestID, "invalid_request", "set_telemetry needs {enabled: true|false}")
		return
	}
	if readTelemetry()["locked"] == true {
		s.fail(ctx, req.RequestID, "telemetry_locked", "the telemetry setting is locked by the environment")
		return
	}
	path := telemetryPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.fail(ctx, req.RequestID, "write_failed", err.Error())
		return
	}
	body := map[string]any{"schema": telemetrySchema, "enabled": p.Enabled, "source": "user"}
	if b, err := json.MarshalIndent(body, "", "  "); err == nil {
		if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
			s.fail(ctx, req.RequestID, "write_failed", err.Error())
			return
		}
	}
	s.ok(ctx, req.RequestID, readTelemetry())
}

// ── background subagents policy ──────────────────────────────────────────────

const backgroundSchema = "gentle-pi.background-subagents/v1"

func backgroundPolicyFiles(cwd string) (project string, global string) {
	project = filepath.Join(cwd, ".pi", "gentle-ai", "background-subagents.json")
	global = filepath.Join(configHome(), "background-subagents.json")
	return
}

// parseBackgroundPolicy is the strict two-key decode: anything else is
// malformed and fails closed to "off".
func parseBackgroundPolicy(raw []byte) (string, bool) {
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false
	}
	if len(v) != 2 || v["schema"] != backgroundSchema {
		return "", false
	}
	policy, _ := v["policy"].(string)
	if policy != "on" && policy != "off" {
		return "", false
	}
	return policy, true
}

// resolveBackground mirrors gentle-pi's resolveBackgroundSubagentsPolicy:
// project file > global file > env > default "on".
func resolveBackground(cwd string) map[string]any {
	project, global := backgroundPolicyFiles(cwd)
	present := func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	}
	projectThere, globalThere := present(project), present(global)
	fileState := func(b bool) string {
		if b {
			return "present"
		}
		return "absent"
	}
	base := func(effective, source string, malformed bool) map[string]any {
		return map[string]any{
			"effective":   effective,
			"source":      source,
			"malformed":   malformed,
			"projectFile": fileState(projectThere),
			"globalFile":  fileState(globalThere),
			"capability":  "ready",
		}
	}
	for _, pair := range []struct {
		source string
		path   string
		there  bool
	}{{"project", project, projectThere}, {"global", global, globalThere}} {
		if !pair.there {
			continue
		}
		raw, err := os.ReadFile(pair.path)
		if err != nil {
			return base("off", pair.source, true)
		}
		if policy, ok := parseBackgroundPolicy(raw); ok {
			return base(policy, pair.source, false)
		}
		return base("off", pair.source, true)
	}
	if env := strings.TrimSpace(os.Getenv("GENTLE_PI_BACKGROUND_SUBAGENTS")); env == "on" || env == "off" {
		return base(env, "environment", false)
	}
	return base("on", "default", false)
}

func (s *rpcState) handleGetBackgroundSubagents(ctx sdk.Context, req request) {
	s.ok(ctx, req.RequestID, resolveBackground(cwdOfProcess()))
}

func (s *rpcState) handleSetBackgroundSubagents(ctx sdk.Context, req request) {
	var p struct {
		Policy            string `json:"policy"`
		ConfirmationToken string `json:"confirmationToken"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || (p.Policy != "on" && p.Policy != "off") {
		s.fail(ctx, req.RequestID, "invalid_request", "set_background_subagents needs {policy: \"on\"|\"off\"}")
		return
	}
	cwd := cwdOfProcess()
	if p.ConfirmationToken == "" {
		// Two calls, like set_review_mode: the first answers the confirmation.
		s.ok(ctx, req.RequestID, map[string]any{
			"status": "confirmation_required",
			"policy": p.Policy,
			"state":  resolveBackground(cwd),
			"confirmation": map[string]any{
				"title":   "Change the background subagents policy?",
				"message": fmt.Sprintf("This writes the machine-wide policy to %q.", filepath.Join(configHome(), "background-subagents.json")),
				"token":   "background-" + p.Policy,
			},
		})
		return
	}
	if p.ConfirmationToken != "background-"+p.Policy {
		s.fail(ctx, req.RequestID, "invalid_confirmation_token", "the confirmation token does not match this change")
		return
	}
	path := filepath.Join(configHome(), "background-subagents.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.fail(ctx, req.RequestID, "write_failed", err.Error())
		return
	}
	// The one-time default-on marker, recorded first as gentle-pi does.
	marker := filepath.Join(configHome(), "background-subagents-default-on.json")
	_ = os.WriteFile(marker, []byte(`{"schema":"gentle-pi.background-subagents-default-on/v1"}`+"\n"), 0o600)
	body := map[string]any{"schema": backgroundSchema, "policy": p.Policy}
	b, _ := json.MarshalIndent(body, "", "  ")
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		s.fail(ctx, req.RequestID, "write_failed", err.Error())
		return
	}
	s.ok(ctx, req.RequestID, map[string]any{
		"status":  "applied",
		"changed": true,
		"policy":  p.Policy,
		"state":   resolveBackground(cwd),
	})
}

// ── get_update_status ────────────────────────────────────────────────────────

func shellVersion() string {
	if v := os.Getenv("GENTLE_SHELL_VERSION"); v != "" {
		return v
	}
	return "5.4.0"
}

func (s *rpcState) handleGetUpdateStatus(ctx sdk.Context, req request) {
	// No lookup is run here (offline by default): every state is `unknown`
	// unless the version was given; GPUI shows "unknown" rather than claiming
	// up to date.
	now := time.Now().UTC().Format(time.RFC3339)
	shell := shellVersion()
	s.ok(ctx, req.RequestID, map[string]any{
		"refreshed": false,
		"offline":   true,
		"gentleShell": map[string]any{
			"current":   shell,
			"latest":    nil,
			"channel":   "unknown",
			"state":     "unknown",
			"command":   nil,
			"checkedAt": nil,
		},
		"pi": map[string]any{
			"current":   nil,
			"latest":    nil,
			"state":     "unknown",
			"command":   "pi update",
			"checkedAt": nil,
		},
		"packages": map[string]any{
			"available": false,
			"items":     []any{},
			"truncated": false,
			"command":   "pig update --extensions",
			"checkedAt": nil,
		},
	})
	_ = now
}

// ── get_design_canvas ────────────────────────────────────────────────────────

func (s *rpcState) handleGetDesignCanvas(ctx sdk.Context, req request) {
	s.ok(ctx, req.RequestID, map[string]any{
		"running":          false,
		"slug":             nil,
		"connectedClients": 0,
		"designs":          []any{},
	})
}

// ── pi-subagents sidecar (for the Agents panel) ─────────────────────────────

// subagentSidecar is pi-subagents' `<sessionDir>/<sessionId>.subagents.json`.
type subagentSidecar struct {
	Version int `json:"version"`
	Session string `json:"session"`
	Runs    []struct {
		ID        string `json:"id"`
		Mode      string `json:"mode"`
		Name      string `json:"name"`
		Task      string `json:"task"`
		StartedAt string `json:"startedAt"`
		EndedAt   string `json:"endedAt"`
		Steps     []struct {
			Agent    string `json:"agent"`
			Task     string `json:"task"`
			State    string `json:"state"`
			StartedAt string `json:"startedAt"`
			EndedAt   string `json:"endedAt"`
			Output    string `json:"output"`
			Err       string `json:"error"`
			Session   string `json:"session"`
			SessionID string `json:"sessionId"`
			SessionDir string `json:"sessionDir"`
		} `json:"steps"`
	} `json:"runs"`
}

// subagentSidecarFor finds the sidecar of the session this process runs: the
// session file's directory and stem come from the `--session` argument.
func subagentSidecarFor() *subagentSidecar {
	sessionFile := sessionFilePath()
	if sessionFile == "" {
		return nil
	}
	dir := filepath.Dir(sessionFile)
	stem := strings.TrimSuffix(filepath.Base(sessionFile), filepath.Ext(sessionFile))
	path := filepath.Join(dir, stem+".subagents.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var sc subagentSidecar
	if json.Unmarshal(raw, &sc) != nil {
		return nil
	}
	return &sc
}

// sessionFilePath reads the --session argument of the running pig process.
func sessionFilePath() string {
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "--session=") {
			return strings.TrimPrefix(arg, "--session=")
		}
	}
	for i, arg := range os.Args {
		if arg == "--session" && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	if v := os.Getenv("PIG_SESSION_FILE"); v != "" {
		return v
	}
	return ""
}

func msOf(iso string) uint64 {
	if iso == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return 0
	}
	return uint64(t.UnixMilli())
}

// agentsFromSidecar projects the sidecar's runs into the DesktopAgent wire
// shape GPUI's Agents panel draws.
func agentsFromSidecar(sc *subagentSidecar) []map[string]any {
	out := []map[string]any{}
	for _, run := range sc.Runs {
		agent := run.Name
		if agent == "" && len(run.Steps) > 0 {
			agent = run.Steps[len(run.Steps)-1].Agent
		}
		status := "running"
		ended := msOf(run.EndedAt)
		lastStep := "running"
		if ended > 0 {
			status = "completed"
			lastStep = "completed"
			if len(run.Steps) > 0 && run.Steps[len(run.Steps)-1].Err != "" {
				status = "failed"
				lastStep = "failed"
			}
		}
		var model string
		var turns, toolCalls int
		usage := map[string]any{"total": 0, "cost": 0.0}
		if len(run.Steps) > 0 {
			st := run.Steps[len(run.Steps)-1]
			if p := childSessionPath(st.Session, st.SessionDir, st.SessionID, parentSessionDir()); p != "" {
				if m, tn, tc, u := childStats(p); tn > 0 || m != "" {
					model, turns, toolCalls, usage = m, tn, tc, u
				}
			}
		}
		entry := map[string]any{
			"id":        run.ID,
			"agent":     agent,
			"status":    status,
			"lastStep":  lastStep,
			"usage":     usage,
			"model":     nilIfEmpty(model),
			"turns":     nilIfZero(turns),
			"toolCalls": nilIfZero(toolCalls),
		}
		if started := msOf(run.StartedAt); started > 0 {
			entry["startedAt"] = started
		}
		if ended > 0 {
			entry["endedAt"] = ended
		}
		out = append(out, entry)
	}
	return out
}

// mergeSidecarAgents appends pi-subagents runs to the list from the durable
// task files, so the Agents panel shows both.
func mergeSidecarAgents(base []map[string]any) []map[string]any {
	sc := subagentSidecarFor()
	if sc == nil {
		return base
	}
	seen := map[string]bool{}
	for _, a := range base {
		if id, ok := a["id"].(string); ok {
			seen[id] = true
		}
	}
	for _, a := range agentsFromSidecar(sc) {
		if id, ok := a["id"].(string); ok && !seen[id] {
			base = append(base, a)
		}
	}
	return base
}

// agentThreadFromSidecar reads one run's steps as the thread GPUI shows.
func agentThreadFromSidecar(id string) (map[string]any, bool) {
	sc := subagentSidecarFor()
	if sc == nil {
		return nil, false
	}
	for _, run := range sc.Runs {
		if run.ID != id {
			continue
		}
		items := []map[string]any{}
		for _, step := range run.Steps {
			text := step.Output
			if text == "" {
				text = step.Err
			}
			items = append(items, map[string]any{
				"kind": "text",
				"text": text,
			})
		}
		return map[string]any{"id": id, "version": 1, "items": items, "dropped": 0, "truncated": false}, true
	}
	return nil, false
}

// ── agents_update / jobs_update events ──────────────────────────────────────

// pushAgentsUpdate sends the `agents_update` event with the whole list, as the
// supervision channel expects (it replaces the list; never marks it fetched).
func (s *rpcState) pushAgentsUpdate(ctx sdk.Context) {
	agents := mergeSidecarAgents(agentsFromStoredTasks())
	s.emitEvent(ctx, "agents_update", map[string]any{"agents": agents})
}

func agentsFromStoredTasks() []map[string]any {
	out := []map[string]any{}
	for _, t := range loadStoredTasks() {
		out = append(out, agentEntry(t.Task))
	}
	return out
}

// pushJobsUpdate sends `jobs_update` with the jobs this extension knows: none
// (the TS JobRegistry was the owner).
func (s *rpcState) pushJobsUpdate(ctx sdk.Context) {
	s.emitEvent(ctx, "jobs_update", map[string]any{"jobs": []any{}})
}

var _ = exec.Command

// ── get_status (the /gentle:status facts the Settings screen reads) ─────────

// shellStatus reads the persona in effect (the project's wins, then the
// config home) and answers the same shape gentle-pi does, with the
// dev-binary override, managed assets and model routing at their defaults.
func shellStatus(cwd string) map[string]any {
	persona := "gentleman"
	for _, p := range []string{
		filepath.Join(cwd, ".pi", "gentle-ai", "persona.json"),
		filepath.Join(configHome(), "persona.json"),
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var v map[string]any
		if json.Unmarshal(raw, &v) == nil {
			if m, ok := v["mode"].(string); ok && (m == "gentleman" || m == "neutral") {
				persona = m
			}
		}
		break
	}
	return map[string]any{
		"package":  "active",
		"odd":      "active",
		"persona":  persona,
		"severity": "info",
		"devBinary": map[string]any{"state": "inactive", "sha256Prefix": nil},
		"assets": map[string]any{
			"delegation": map[string]any{"stale": 0, "userOverrides": 0, "activeAgentOverrides": 0},
			"review":     map[string]any{"stale": 0, "userOverrides": 0, "activeAgentOverrides": 0},
		},
		"modelConfig": map[string]any{"global": "present", "routing": "valid"},
	}
}

func (s *rpcState) handleGetStatus(ctx sdk.Context, req request) {
	s.ok(ctx, req.RequestID, shellStatus(cwdOfProcess()))
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nilIfZero(n int) any {
	if n == 0 {
		return nil
	}
	return n
}
