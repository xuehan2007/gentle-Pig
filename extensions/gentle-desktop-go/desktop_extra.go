package gentledesktopgo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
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
	if raw, err := os.ReadFile(filepath.Join(os.Getenv("GENTLE_SHELL_GPUI_DATA_DIR"), "running.json")); err == nil {
		var doc struct { Version string `json:"version"` }
		if json.Unmarshal(raw, &doc) == nil && strings.TrimSpace(doc.Version) != "" {
			return strings.TrimSpace(doc.Version)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(os.Getenv("GENTLE_SHELL_GPUI_DATA_DIR"), "running.json")); err == nil {
		home, _ := os.UserHomeDir()
		_ = home
		var doc struct { Version string `json:"version"` }
		if json.Unmarshal(raw, &doc) == nil && strings.TrimSpace(doc.Version) != "" {
			return strings.TrimSpace(doc.Version)
		}
	}
	return "5.4.0"
}

func (s *rpcState) handleGetUpdateStatus(ctx sdk.Context, req request) {
	var p struct { Refresh bool `json:"refresh"` }
	_ = json.Unmarshal(req.Params, &p)
	now := time.Now().UTC().Format(time.RFC3339)
	shell := shellVersion()
	latest := ""
	checkedAt := any(nil)
	if p.Refresh && os.Getenv("PI_OFFLINE") == "" {
		client := &http.Client{Timeout: 6 * time.Second}
		req2, _ := http.NewRequest("GET", "https://api.github.com/repos/xuehan2007/gentle-shell-gpui-zh/releases/latest", nil)
		req2.Header.Set("Accept", "application/vnd.github+json")
		if resp, err := client.Do(req2); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == 200 {
				var rel struct { TagName string `json:"tag_name"` }
				if json.NewDecoder(resp.Body).Decode(&rel) == nil && strings.TrimSpace(rel.TagName) != "" {
					latest = strings.TrimSpace(rel.TagName)
					checkedAt = now
				}
			}
		}
	}
	state := "unknown"
	if latest != "" && shell != "" {
		trim := func(v string) string { return strings.TrimPrefix(strings.TrimSpace(v), "v") }
		if trim(latest) == trim(shell) {
			state = "up_to_date"
		} else {
			state = "update_available"
		}
	}
	var latestVal any
	if latest != "" { latestVal = latest }
	s.ok(ctx, req.RequestID, map[string]any{
		"refreshed": p.Refresh, "offline": os.Getenv("PI_OFFLINE") != "",
		"gentleShell": map[string]any{"current": shell, "latest": latestVal, "channel": "release", "state": state, "command": "launcher update", "checkedAt": checkedAt},
		"pi": map[string]any{"current": nil, "latest": nil, "state": "unknown", "command": "pi update", "checkedAt": nil},
		"packages": map[string]any{"available": false, "items": []any{}, "truncated": false, "command": "pig update --extensions", "checkedAt": nil},
	})
	_ = now
}

// ── get_design_canvas ────────────────────────────────────────────────────────

func (s *rpcState) handleGetDesignCanvas(ctx sdk.Context, req request) {
	designCanvas.Lock()
	running := designCanvas.srv != nil
	url := designCanvas.url
	slug := designCanvas.slug
	designCanvas.Unlock()
	var slugVal any
	if slug != "" {
		slugVal = slug
	}
	designs := []map[string]any{}
	root := designRoot(ctx.Cwd())
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if !e.IsDir() || !designSlugPattern.MatchString(e.Name()) {
				continue
			}
			manifestPath := filepath.Join(root, e.Name(), designManifestFile)
			info, err := os.Stat(manifestPath)
			if err != nil {
				continue
			}
			title := e.Name()
			if raw, err := os.ReadFile(manifestPath); err == nil {
				var v map[string]any
				if json.Unmarshal(raw, &v) == nil {
					if t, ok := v["title"].(string); ok && strings.TrimSpace(t) != "" {
						title = strings.TrimSpace(t)
					}
				}
			}
			designs = append(designs, map[string]any{"slug": e.Name(), "title": title, "mtime": float64(info.ModTime().UnixMilli())})
		}
	}
	sort.SliceStable(designs, func(i, j int) bool { return designs[i]["mtime"].(float64) > designs[j]["mtime"].(float64) })
	if len(designs) > 100 {
		designs = designs[:100]
	}
	out := map[string]any{
		"running": running, "slug": slugVal, "connectedClients": 0, "designs": designs,
	}
	if url != "" {
		out["url"] = url
	}
	s.ok(ctx, req.RequestID, out)
}

// ── pi-subagents sidecar (for the Agents panel) ─────────────────────────────

type subagentSidecarStep struct {
	Agent      string `json:"agent"`
	Task       string `json:"task"`
	State      string `json:"state"`
	StartedAt  string `json:"startedAt"`
	EndedAt    string `json:"endedAt"`
	Output     string `json:"output"`
	Err        string `json:"error"`
	Session    string `json:"session"`
	SessionID  string `json:"sessionId"`
	SessionDir string `json:"sessionDir"`
}

type subagentSidecarRun struct {
	ID        string                `json:"id"`
	Mode      string                `json:"mode"`
	Name      string                `json:"name"`
	Task      string                `json:"task"`
	StartedAt string                `json:"startedAt"`
	EndedAt   string                `json:"endedAt"`
	Steps     []subagentSidecarStep `json:"steps"`
}

// subagentSidecar is pi-subagents' `<sessionDir>/<sessionId>.subagents.json`.
type subagentSidecar struct {
	Version int                  `json:"version"`
	Session string               `json:"session"`
	Next    int                  `json:"next"`
	Runs    []subagentSidecarRun `json:"runs"`
}

// subagentSidecarFor finds the sidecar of the session this process runs. The
// sidecar is named after the session id (pi-subagents' sidecarPath), while the
// session file may carry a timestamp prefix: `<time>_<sessionId>.jsonl`.
func subagentSidecarFor() *subagentSidecar {
	sessionFile := sessionFilePath()
	if sessionFile == "" {
		return nil
	}
	dir := filepath.Dir(sessionFile)
	stem := strings.TrimSuffix(filepath.Base(sessionFile), filepath.Ext(sessionFile))
	var candidates []string
	add := func(id string) {
		if id == "" {
			return
		}
		p := filepath.Join(dir, id+".subagents.json")
		for _, c := range candidates {
			if c == p {
				return
			}
		}
		candidates = append(candidates, p)
	}
	if idx := strings.LastIndex(stem, "_"); idx >= 0 && idx+1 < len(stem) {
		add(stem[idx+1:])
	}
	add(stem)
	// The session record on disk names the id directly.
	if f, err := os.Open(sessionFile); err == nil {
		buf := make([]byte, 512)
		n, _ := f.Read(buf)
		f.Close()
		var rec struct{ ID string `json:"id"` }
		line := strings.SplitN(string(buf[:n]), "\n", 2)[0]
		if json.Unmarshal([]byte(line), &rec) == nil {
			add(rec.ID)
		}
	}
	for _, path := range candidates {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var sc subagentSidecar
		if json.Unmarshal(raw, &sc) != nil {
			continue
		}
		return &sc
	}
	return nil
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

func sidecarRunStatus(run subagentSidecarRun) (string, string) {
	anyRunning, anyQueued := false, false
	last := ""
	for _, st := range run.Steps {
		last = st.State
		switch st.State {
		case "running":
			anyRunning = true
		case "queued":
			anyQueued = true
		}
	}
	if anyRunning {
		return "running", "running"
	}
	if anyQueued {
		return "queued", "queued"
	}
	switch last {
	case "complete":
		return "completed", "completed"
	case "failed":
		return "failed", "failed"
	case "stopped", "paused":
		return "cancelled", "cancelled"
	case "running":
		return "running", "running"
	case "queued":
		return "queued", "queued"
	default:
		return "queued", "queued"
	}
}

// projectSidecarRun projects one sidecar run into the DesktopAgent wire shape.
func projectSidecarRun(run subagentSidecarRun) map[string]any {
	agent := run.Name
	var model string
	var turns, toolCalls int
	var lastStepOutput string
	var lastErr string
	if len(run.Steps) > 0 {
		st := run.Steps[len(run.Steps)-1]
		if agent == "" {
			agent = st.Agent
		}
		lastStepOutput = st.Output
		lastErr = st.Err
		if p := childSessionPath(st.Session, st.SessionDir, st.SessionID, parentSessionDir()); p != "" {
			if m, tn, tc, _ := childStats(p); tn > 0 || m != "" {
				model, turns, toolCalls = m, tn, tc
			}
		}
	}
	if agent == "" {
		agent = "subagent"
	}
	_ = lastStepOutput
	status, lastStep := sidecarRunStatus(run)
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
		"id": run.ID, "agent": agent, "status": status, "lastStep": lastStep, "usage": usage,
		"model": nilIfEmpty(model), "turns": nilIfZero(turns), "toolCalls": nilIfZero(toolCalls),
	}
	if lastErr != "" {
		entry["error"] = lastErr
	}
	return entry
}

// agentsFromSidecar projects the sidecar's runs into the DesktopAgent wire
// shape GPUI's Agents panel draws.
func agentsFromSidecar(sc *subagentSidecar) []map[string]any {
	out := []map[string]any{}
	for _, run := range sc.Runs {
		out = append(out, projectSidecarRun(run))
	}
	return out
}

// mergeSidecarAgents appends pi-subagents runs to the list from the durable
// task files, so the Agents panel shows both. Like gentle-pi's
// selectDesktopAgents it lists active tasks first, then recent finished ones,
// capped at 50 — a finished subagent stays visible for the session (it is not
// cleared next turn the way the todo list is), but the list never grows with
// the lifetime of the process.
func mergeSidecarAgents(base []map[string]any) []map[string]any {
	sc := subagentSidecarFor()
	if sc == nil {
		return capAgentList(base)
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
	return capAgentList(base)
}

// capAgentList keeps active agents (recency order) then finished ones, at most
// 50 total, matching gentle-pi's DESKTOP_AGENTS_LIST_LIMIT.
func capAgentList(agents []map[string]any) []map[string]any {
	const limit = 50
	var active, finished []map[string]any
	for _, a := range agents {
		switch a["status"] {
		case "running", "queued", "waiting", "starting", "writing":
			active = append(active, a)
		default:
			finished = append(finished, a)
		}
	}
	out := append(active, finished...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// threadItemFromContent extracts text from a tool result content field.
func threadTextFromRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var b strings.Builder
		for _, bl := range blocks {
			if bl.Type == "text" && bl.Text != "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(bl.Text)
			}
		}
		return b.String()
	}
	return ""
}

// childThreadItems reads a child session JSONL and projects its messages into
// the text/thinking/tool thread items GPUI's Activity tab displays.
func childThreadItems(path string) ([]map[string]any, int64) {
	if path == "" {
		return nil, 0
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0
	}
	var items []map[string]any
	toolIdx := map[string]int{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec struct {
			Message *struct {
				Role       string          `json:"role"`
				Content    json.RawMessage `json:"content"`
				ToolCallID string          `json:"toolCallId"`
				ToolName   string          `json:"toolName"`
				IsError    bool            `json:"isError"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &rec) != nil || rec.Message == nil {
			continue
		}
		msg := rec.Message
		var blocks []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Thinking  string          `json:"thinking"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Content   json.RawMessage `json:"content"`
		}
		var strContent string
		if len(msg.Content) > 0 {
			if msg.Content[0] == '"' {
				_ = json.Unmarshal(msg.Content, &strContent)
			} else {
				_ = json.Unmarshal(msg.Content, &blocks)
			}
		}
		switch msg.Role {
		case "assistant":
			for _, b := range blocks {
				switch b.Type {
				case "text":
					if strings.TrimSpace(b.Text) != "" {
						items = append(items, map[string]any{"kind": "text", "text": b.Text})
					}
				case "thinking":
					if strings.TrimSpace(b.Thinking) != "" {
						items = append(items, map[string]any{"kind": "thinking", "text": b.Thinking})
					}
				case "toolCall":
					args := "{}"
					if len(b.Arguments) > 0 {
						args = string(b.Arguments)
					}
					idx := len(items)
					toolIdx[b.ID] = idx
					items = append(items, map[string]any{
						"kind": "tool", "name": b.Name, "args": args, "running": true, "isError": false, "output": nil,
					})
				}
			}
		case "toolResult", "tool":
			out := threadTextFromRaw(msg.Content)
			if out == "" && len(blocks) > 0 {
				for _, b := range blocks {
					if b.Text != "" {
						out += b.Text
					}
				}
			}
			idx, ok := toolIdx[msg.ToolCallID]
			if !ok {
				items = append(items, map[string]any{"kind": "note", "text": out})
				continue
			}
			items[idx]["running"] = false
			items[idx]["isError"] = msg.IsError
			items[idx]["output"] = out
		}
	}
	if len(items) > 40 {
		items = items[len(items)-40:]
	}
	return items, st.Size()
}

// agentThreadFromSidecar reads one run's child transcript as the thread GPUI
// shows; a run without a child session falls back to its step outputs.
func agentThreadFromSidecar(id string) (map[string]any, bool) {
	sc := subagentSidecarFor()
	if sc == nil {
		return nil, false
	}
	for _, run := range sc.Runs {
		if run.ID != id {
			continue
		}
		var items []map[string]any
		var version int64 = 1
		for i := len(run.Steps) - 1; i >= 0; i-- {
			st := run.Steps[i]
			p := childSessionPath(st.Session, st.SessionDir, st.SessionID, parentSessionDir())
			if its, sz := childThreadItems(p); len(its) > 0 {
				items = its
				if sz > 0 {
					version = sz
				}
				break
			}
		}
		if len(items) == 0 {
			for _, step := range run.Steps {
				text := step.Output
				if text == "" {
					text = step.Err
				}
				if text != "" {
					items = append(items, map[string]any{"kind": "text", "text": text})
					version += int64(len(text))
				}
			}
		}
		return map[string]any{"id": id, "version": uint64(version), "items": items, "dropped": 0, "truncated": false}, true
	}
	return nil, false
}

func findSidecarRun(id string) (subagentSidecarRun, bool) {
	sc := subagentSidecarFor()
	if sc == nil {
		return subagentSidecarRun{}, false
	}
	for _, run := range sc.Runs {
		if run.ID == id {
			return run, true
		}
	}
	return subagentSidecarRun{}, false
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

// pushJobsUpdate sends `jobs_update` with the live background job list.
func (s *rpcState) pushJobsUpdate(ctx sdk.Context) {
	s.emitEvent(ctx, "jobs_update", map[string]any{"jobs": jobsListProjection()})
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
	globalModels := "missing"
	if pathExists(filepath.Join(configHome(), "models.json")) {
		globalModels = "present"
	}
	routing := "missing"
	if raw, err := os.ReadFile(filepath.Join(configHome(), "profiles.json")); err == nil {
		var doc map[string]any
		if json.Unmarshal(raw, &doc) == nil {
			routing = "valid"
		} else {
			routing = "invalid"
		}
	}
	packageStatus := "missing"
	if pathExists(filepath.Join(agentHome(), "gentle-Pig")) { packageStatus = "active" }
	oddStatus := "missing"
	if entries, err := os.ReadDir(filepath.Join(agentHome(), "agents")); err == nil && len(entries) > 0 { oddStatus = "active" }
	delegation, review := map[string]any{"stale": 0, "userOverrides": 0, "activeAgentOverrides": 0}, map[string]any{"stale": 0, "userOverrides": 0, "activeAgentOverrides": 0}
	if raw, err := os.ReadFile(filepath.Join(agentHome(), "gentle-ai", "managed-assets.json")); err == nil {
		var mra struct { Assets []struct { Path string `json:"path"`; Kind string `json:"kind"` } `json:"assets"` }
		if json.Unmarshal(raw, &mra) == nil {
			for _, a := range mra.Assets {
				if a.Path == "" { continue }
				missing := 0
				if !pathExists(filepath.Join(configHome(), a.Path)) { missing = 1 }
				target := review
				if strings.Contains(strings.ToLower(a.Kind+a.Path), "deleg") { target = delegation }
				target["stale"] = target["stale"].(int) + missing
			}
		}
	}
	return map[string]any{
		"package":  packageStatus,
		"odd":      oddStatus,
		"persona":  persona,
		"severity": "info",
		"devBinary": map[string]any{"state": "inactive", "sha256Prefix": nil},
		"assets": map[string]any{"delegation": delegation, "review": review},
		"modelConfig": map[string]any{"global": globalModels, "routing": routing},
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
