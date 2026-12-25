package gentledesktopgo

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// Gentle UI: the generative UI extension — the `gentle_ui` tool the agent
// shows diagrams, tables, forms, checklists, boards, charts, HTML pages and
// change reviews with, and the `/gentle-ui:event` command the app sends the
// user's edits through. A Go port of gentle-pi's / GPUI's gentle-ui.ts: same
// tool name, same kinds, same result shapes (details are the surface the app
// renders), same outcome widget, same mode handling.

const (
	genuiTool          = "gentle_ui"
	genuiEventMessage  = "gentle-ui.event"
	genuiEventCommand  = "gentle-ui:event"
	genuiOutcomeWidget = "gentle-ui.outcome"
	genuiContextMsg    = "gentle-ui.context"
	genuiModeEnv       = "GENTLE_UI_MODE"
)

var genuiModes = []string{"proactive", "asked", "off"}

var genuiNodeKinds = []string{"service", "database", "queue", "cache", "client", "external", "storage", "function", "note"}
var genuiStatuses = []string{"planned", "existing", "deprecated", "risk"}
var genuiEdgeStyles = []string{"sync", "async", "data", "dependency"}
var genuiColors = []string{"blue", "green", "yellow", "red", "purple", "teal", "pink", "gold", "gray"}
var genuiColorSynonyms = map[string]string{
	"orange": "yellow", "amber": "yellow", "violet": "purple", "indigo": "purple", "cyan": "teal", "aqua": "teal",
	"magenta": "pink", "rose": "pink", "grey": "gray", "slate": "gray", "neutral": "gray",
}
var genuiIcons = []string{
	"activity", "archive", "book-open", "bot", "box", "boxes", "brain", "bug", "building", "cable", "calendar",
	"chart-column", "circle-check", "circle-x", "clock", "cloud", "cloud-cog", "cloud-download", "cloud-upload",
	"code", "container", "cookie", "cpu", "credit-card", "database", "database-zap", "download", "eye", "file",
	"file-text", "fingerprint-pattern", "flag", "folder", "gauge", "git-branch", "git-merge", "git-pull-request",
	"globe", "graduation-cap", "hammer", "hard-drive", "heart", "hourglass", "image", "inbox", "key-round", "laptop",
	"layers", "lightbulb", "list-todo", "lock", "log-in", "log-out", "mail", "map-pin", "memory-stick", "merge",
	"message-square", "monitor", "network", "package", "pause", "play", "plug", "puzzle", "radio", "receipt",
	"refresh-cw", "repeat", "rocket", "router", "satellite", "scale", "scan-face", "search", "send", "server",
	"server-cog", "settings", "shield", "shield-check", "shopping-cart", "smartphone", "sparkles", "split",
	"square-function", "star", "store", "table", "terminal", "timer", "trash", "triangle-alert", "truck", "unplug",
	"upload", "user", "users", "wallet", "warehouse", "webhook", "wifi", "workflow", "wrench", "zap",
}
var genuiIconAliases = map[string]string{
	"lambda": "square-function", "function": "square-function", "fn": "square-function", "queue": "layers", "stream": "layers",
	"kafka": "layers", "api": "server", "service": "server", "cache": "zap", "redis": "zap", "db": "database", "postgres": "database",
	"sql": "database", "user-group": "users", "team": "users", "people": "users", "person": "user", "actor": "user",
	"fingerprint": "fingerprint-pattern", "auth": "fingerprint-pattern", "phone": "smartphone", "mobile": "smartphone",
	"web": "globe", "browser": "globe", "internet": "globe", "storage": "archive", "bucket": "archive", "s3": "archive",
	"email": "mail", "chat": "message-square", "message": "message-square", "payment": "credit-card",
	"payments": "credit-card", "card": "credit-card", "cart": "shopping-cart", "k8s": "container", "kubernetes": "container",
	"docker": "container", "ai": "sparkles", "llm": "sparkles", "model": "sparkles", "worker": "timer", "job": "timer",
	"cron": "timer", "alert": "triangle-alert", "warning": "triangle-alert", "ok": "circle-check", "done": "circle-check",
	"check": "circle-check", "error": "circle-x", "fail": "circle-x", "failed": "circle-x",
}

const (
	genuiMaxNodes    = 200
	genuiMaxEdges    = 400
	genuiMaxGroups   = 50
	genuiMaxID       = 64
	genuiMaxLabel    = 80
	genuiMaxText     = 1000
	genuiMaxErrors   = 10
	genuiMaxListed   = 60
	genuiMaxColumns  = 60
	genuiMaxRows     = 500
	genuiMaxFields   = 60
	genuiMaxOptions  = 100
	genuiMaxItems    = 300
	genuiMaxCards    = 300
	genuiMaxBoardCol = 30
	genuiMaxSeries   = 50
	genuiMaxPoints   = 500
	genuiMaxLines    = 6000
	genuiMaxHunkLine = 1000
	genuiMaxFiles    = 50
	genuiMaxHunks    = 300
	genuiMaxHtml     = 512 * 1024
	genuiMaxOrigins  = 16
	genuiReviewWait  = 30 * 60 * 1000
)

var genuiColumnTypes = []string{"text", "number", "date", "status", "link"}
var genuiAligns = []string{"left", "center", "right"}
var genuiFieldTypes = []string{"text", "textarea", "number", "select", "multiselect", "checkbox", "radio", "slider", "date"}
var genuiChartTypes = []string{"bar", "line", "area", "pie", "donut", "scatter"}
var genuiParticipantKinds = []string{"actor", "service", "db", "queue", "external"}
var genuiMessageKinds = []string{"sync", "async", "return", "self"}
var genuiFragmentKinds = []string{"alt", "opt", "loop", "par"}
var genuiCardinalities = []string{"1-1", "1-n", "n-1", "n-n"}
var genuiStateKinds = []string{"initial", "normal", "final", "choice"}
var genuiRunStatuses = []string{"pending", "running", "done", "failed", "skipped"}
var genuiRunModes = []string{"idle", "all", "step"}

type genuiSurface struct {
	ID      string
	Version int
	Kind    string
	Title   string
	Spec    map[string]any
}

type genuiState struct {
	mu           sync.Mutex
	surfaces     map[string]*genuiSurface
	seen         map[string]bool
	mode         string
	pendingCtx   map[string]map[string]any
	waiting      map[string]chan string
	seq          int
}

var genui = &genuiState{
	surfaces:   map[string]*genuiSurface{},
	seen:       map[string]bool{},
	mode:       "proactive",
	pendingCtx: map[string]map[string]any{},
	waiting:    map[string]chan string{},
}

func genuiInitMode() {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv(genuiModeEnv))); v != "" {
		for _, m := range genuiModes {
			if m == v {
				genui.mode = m
			}
		}
	}
}

func genuiParseMode(v any) string {
	s, _ := v.(string)
	s = strings.ToLower(strings.TrimSpace(s))
	for _, m := range genuiModes {
		if m == s {
			return m
		}
	}
	return ""
}

func genuiFreshID(want string) string {
	genui.mu.Lock()
	defer genui.mu.Unlock()
	if want != "" && !genui.seen[want] {
		return want
	}
	highest := 0
	for id := range genui.seen {
		if strings.HasPrefix(id, "ui-") {
			if n, err := strconv.Atoi(strings.TrimPrefix(id, "ui-")); err == nil && n > highest {
				highest = n
			}
		}
	}
	return "ui-" + strconv.Itoa(highest+1)
}

// genuiSummary returns the text the tool result / event message carries.
func genuiSummary(s *genuiSurface) string {
	switch s.Kind {
	case "table":
		return genuiSummaryTable(s)
	case "form":
		return genuiSummaryForm(s)
	case "checklist":
		return genuiSummaryChecklist(s)
	case "kanban":
		return genuiSummaryKanban(s)
	case "chart":
		return genuiSummaryChart(s)
	case "html":
		return genuiSummaryHTML(s)
	case "review":
		return genuiSummaryReview(s)
	case "sequence":
		return genuiSummarySequence(s)
	case "erd":
		return genuiSummaryERD(s)
	case "state":
		return genuiSummaryState(s)
	case "timeline":
		return genuiSummaryTimeline(s)
	default:
		return genuiSummaryDiagram(s)
	}
}

func genuiNoun(kind string) string {
	switch kind {
	case "table":
		return "table"
	case "form":
		return "form"
	case "checklist":
		return "checklist"
	case "kanban":
		return "board"
	case "chart":
		return "chart"
	case "html":
		return "HTML UI"
	case "review":
		return "review"
	case "sequence":
		return "sequence diagram"
	case "erd":
		return "data model"
	case "state":
		return "state machine"
	case "timeline":
		return "timeline"
	default:
		return "diagram"
	}
}

func genuiTitle(kind string) string {
	switch kind {
	case "table":
		return "Table"
	case "form":
		return "Form"
	case "checklist":
		return "Checklist"
	case "kanban":
		return "Board"
	case "chart":
		return "Chart"
	case "html":
		return "HTML"
	case "review":
		return "Review"
	case "sequence":
		return "Sequence"
	case "erd":
		return "Data model"
	case "state":
		return "State machine"
	case "timeline":
		return "Timeline"
	default:
		return "Diagram"
	}
}

// ── shared helpers ──────────────────────────────────────────────────────────

func genuiIsObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func genuiLower(v any) string {
	s, _ := v.(string)
	return strings.ToLower(strings.TrimSpace(s))
}

func genuiOptionalText(v any, max int) string {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func genuiIDText(v any) string {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if s == "" || len([]rune(s)) > genuiMaxID {
		return ""
	}
	return s
}

func genuiNum(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func genuiPlural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func genuiQuoted(s string, max int) string {
	return "\"" + genuiCut(s, max) + "\""
}

func genuiCut(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func genuiListed(label string, items []string) string {
	if len(items) == 0 {
		return label + ": (none)"
	}
	return label + ": " + strings.Join(items, ", ")
}

func genuiContains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func genuiStyleColor(v any) string {
	name := strings.ToLower(strings.TrimSpace(genuiLower(v)))
	if c, ok := genuiColorSynonyms[name]; ok {
		name = c
	}
	if genuiContains(genuiColors, name) {
		return name
	}
	return ""
}

func genuiStyleIcon(v any) string {
	name := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(genuiLower(v), "_", "-"), " ", "-")))
	if c, ok := genuiIconAliases[name]; ok {
		name = c
	}
	if genuiContains(genuiIcons, name) {
		return name
	}
	return ""
}

func genuiSlugOf(label, fallback string, taken func(string) bool) string {
	base := strings.ToLower(strings.TrimSpace(label))
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '_' || r == '-' || r == '/' {
			b.WriteRune('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = fallback
	}
	if len([]rune(s)) > 64 {
		s = string([]rune(s)[:64])
	}
	cand := s
	for i := 2; taken(cand); i++ {
		cand = s + "-" + strconv.Itoa(i)
	}
	return cand
}

func genuiCloneMap(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func genuiCloneSlice(list []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, it := range list {
		out = append(out, genuiCloneMap(it))
	}
	return out
}

func genuiAsList(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	if ms, ok := v.([]map[string]any); ok {
		out := make([]any, 0, len(ms))
		for _, m := range ms {
			out = append(out, m)
		}
		return out
	}
	if ss, ok := v.([]string); ok {
		out := make([]any, 0, len(ss))
		for _, s := range ss {
			out = append(out, s)
		}
		return out
	}
	return nil
}

func genuiAsMapSlice(v any) []map[string]any {
	var out []map[string]any
	for _, it := range genuiAsList(v) {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func genuiStringSet(v any) map[string]bool {
	out := map[string]bool{}
	for _, it := range genuiAsList(v) {
		if s, ok := it.(string); ok && s != "" {
			out[s] = true
		}
	}
	return out
}

func genuiRemoved(patch map[string]any, key string) map[string]bool {
	rem, _ := patch["remove"].(map[string]any)
	if rem == nil {
		return map[string]bool{}
	}
	return genuiStringSet(rem[key])
}

func genuiScalars(next, patch map[string]any, keys []string) {
	for _, k := range keys {
		if v, ok := patch[k]; ok {
			if v == nil {
				delete(next, k)
			} else {
				next[k] = v
			}
		}
	}
}

// ── tool registration ───────────────────────────────────────────────────────

func registerGenuiTool(ext *sdk.Extension) {
	genuiInitMode()
	ext.Tool(genuiTool,
		"Show an interactive UI in the user's Gentle Shell conversation (diagram, sequence, erd, state, timeline, table, form, checklist, kanban, chart, review, html page); update (spec replaces, patch merges) or close. Users can edit/use it (charts read-only); returns a state summary.",
		genuiParamsSchema(), genuiToolExecute)
	ext.Command(genuiEventCommand, "Gentle Shell app: what the user did in a gentle_ui UI (sent by the app)", genuiHandleEvent)
}

func genuiParamsSchema() sdk.Schema {
	return sdk.Schema{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"action"},
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"show", "update", "close"}},
			"id":     map[string]any{"type": "string"},
			"title":  map[string]any{"type": "string"},
			"kind": map[string]any{"type": "string", "enum": []string{
				"diagram", "table", "form", "checklist", "kanban", "chart", "html", "review", "sequence", "erd", "state", "timeline",
			}},
			"spec":  map[string]any{"type": "object", "additionalProperties": true},
			"patch": map[string]any{"type": "object", "additionalProperties": true},
			"wait":  map[string]any{"type": "boolean"},
		},
	}
}

func genuiToolExecute(ctx sdk.Context, params map[string]any) (any, error) {
	genui.mu.Lock()
	mode := genui.mode
	genui.mu.Unlock()
	if mode == "off" {
		return nil, fmt.Errorf("gentle_ui is off: the user turned it off in the app (Configuration › Agent UI). Answer in text instead.")
	}
	action, _ := params["action"].(string)
	if action == "close" {
		id, _ := params["id"].(string)
		genui.mu.Lock()
		s := genui.surfaces[id]
		delete(genui.surfaces, id)
		delete(genui.pendingCtx, id)
		genui.mu.Unlock()
		if s == nil {
			return nil, fmt.Errorf("gentle_ui: no open UI with id %q", id)
		}
		noun := genuiNoun(s.Kind)
		return sdk.ToolResult{
			Content: fmt.Sprintf("Closed %s \"%s\" (%s).", noun, s.Title, s.ID),
			Details: map[string]any{"id": s.ID, "version": s.Version, "kind": s.Kind, "title": s.Title, "spec": nil, "closed": true},
		}, nil
	}
	rawSpec, hasSpec := params["spec"]
	rawPatch, hasPatch := params["patch"]
	if hasPatch && rawPatch != nil && !genuiIsObject(rawPatch) {
		return nil, fmt.Errorf("patch must be an object")
	}
	var surface *genuiSurface
	if action == "show" {
		if !hasSpec || rawSpec == nil {
			return nil, fmt.Errorf("gentle_ui show needs a spec")
		}
		kind, _ := params["kind"].(string)
		if kind == "" {
			kind = "diagram"
		}
		base, err := genuiNormalize(kind, rawSpec)
		if err != nil {
			return nil, err
		}
		spec := base
		if hasPatch && rawPatch != nil {
			spec, err = genuiPatch(kind, base, rawPatch.(map[string]any))
			if err != nil {
				return nil, err
			}
		}
		title := genuiOptionalText(params["title"], genuiMaxLabel)
		if title == "" {
			title = genuiTitle(kind)
		}
		want, _ := params["id"].(string)
		id := genuiFreshID(want)
		surface = &genuiSurface{ID: id, Version: 1, Kind: kind, Title: title, Spec: spec}
	} else {
		id, _ := params["id"].(string)
		genui.mu.Lock()
		current := genui.surfaces[id]
		genui.mu.Unlock()
		if current == nil {
			return nil, fmt.Errorf("gentle_ui: no open UI with id %q", id)
		}
		if k, _ := params["kind"].(string); k != "" && k != current.Kind {
			return nil, fmt.Errorf("gentle_ui: %q is a %s; show a new UI for a %s", current.ID, current.Kind, k)
		}
		if (!hasSpec || rawSpec == nil) && (!hasPatch || rawPatch == nil) {
			return nil, fmt.Errorf("gentle_ui update needs a spec (replace) or a patch (merge)")
		}
		base := current.Spec
		if hasSpec && rawSpec != nil {
			var err error
			base, err = genuiNormalize(current.Kind, rawSpec)
			if err != nil {
				return nil, err
			}
		}
		spec := base
		if hasPatch && rawPatch != nil {
			var err error
			spec, err = genuiPatch(current.Kind, base, rawPatch.(map[string]any))
			if err != nil {
				return nil, err
			}
		}
		title := current.Title
		if t := genuiOptionalText(params["title"], genuiMaxLabel); t != "" {
			title = t
		}
		surface = &genuiSurface{ID: current.ID, Version: current.Version + 1, Kind: current.Kind, Title: title, Spec: spec}
	}
	genui.mu.Lock()
	genui.surfaces[surface.ID] = surface
	genui.seen[surface.ID] = true
	genui.mu.Unlock()
	text := genuiSummary(surface)
	if w, _ := params["wait"].(bool); w && surface.Kind == "review" {
		// wait: true is a no-op in this port (the TS waits for decisions);
		// return the summary now and let later events arrive as messages.
	}
	return sdk.ToolResult{Content: text, Details: genuiSurfaceDetails(surface)}, nil
}

func genuiSurfaceDetails(s *genuiSurface) map[string]any {
	return map[string]any{"id": s.ID, "version": s.Version, "kind": s.Kind, "title": s.Title, "spec": s.Spec}
}

// genuiHandleEvent answers /gentle-ui:event {json} from the app.
func genuiHandleEvent(ctx sdk.Context, args string) error {
	var event map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(args)), &event); err != nil || event == nil {
		ctx.Notify("gentle_ui: unreadable event", "error")
		return nil
	}
	op, _ := event["op"].(string)
	if op == "mode" {
		next := genuiParseMode(event["mode"])
		if next == "" {
			ctx.Notify("gentle_ui: unknown mode", "error")
			return nil
		}
		genui.mu.Lock()
		genui.mode = next
		genui.mu.Unlock()
		_ = os.Setenv(genuiModeEnv, next)
		genuiSyncTool(ctx, next)
		return nil
	}
	id, _ := event["id"].(string)
	baseVersion, hasVersion := genuiNum(event["version"])
	reply, _ := event["reply"].(string)
	answer := func(ok bool, current int, errMsg string) {
		out := map[string]any{"id": id, "version": 0, "ok": ok}
		if hasVersion {
			out["version"] = int(baseVersion)
		}
		if ok {
			out["current"] = current
		} else {
			out["error"] = errMsg
		}
		if reply != "" {
			out["reply"] = reply
		}
		b, _ := json.Marshal(out)
		_ = ctx.SetWidget(genuiOutcomeWidget, []string{string(b)})
		_ = ctx.SetWidget(genuiOutcomeWidget, nil)
	}
	if op == "insert" {
		kind, _ := event["kind"].(string)
		spec, err := genuiNormalize(kind, event["spec"])
		if err != nil {
			answer(false, 0, err.Error())
			return nil
		}
		title := genuiOptionalText(event["title"], genuiMaxLabel)
		if title == "" {
			title = genuiTitle(kind)
		}
		s := &genuiSurface{ID: genuiFreshID(id), Version: 1, Kind: kind, Title: title, Spec: spec}
		genui.mu.Lock()
		genui.surfaces[s.ID] = s
		genui.seen[s.ID] = true
		genui.mu.Unlock()
		content := fmt.Sprintf("The user inserted the %s \"%s\" (%s, v1) from their saved template.", genuiNoun(kind), s.Title, s.ID)
		_ = ctx.SendMessage(genuiEventMessage, content, true, sdk.SendMessageOptions{Details: genuiSurfaceDetails(s)})
		answer(true, 1, "")
		return nil
	}
	genui.mu.Lock()
	current := genui.surfaces[id]
	genui.mu.Unlock()
	if current == nil {
		answer(false, 0, fmt.Sprintf("The agent no longer has the UI %q open.", id))
		return nil
	}
	changes := genuiAsList(event["changes"])
	if op == "docs" {
		content := fmt.Sprintf("The user asks you to add the %s \"%s\" (%s, v%d) to the project's documentation.", genuiNoun(current.Kind), current.Title, current.ID, current.Version)
		_ = ctx.SendMessage(genuiEventMessage, content, true, sdk.SendMessageOptions{Details: genuiSurfaceDetails(current)})
		answer(true, current.Version, "")
		return nil
	}
	if current.Kind == "html" {
		allContext := len(changes) > 0
		for _, c := range changes {
			if m, ok := c.(map[string]any); !ok || m["op"] != "context" {
				allContext = false
			}
		}
		if allContext {
			if m, ok := changes[len(changes)-1].(map[string]any); ok {
				genui.mu.Lock()
				genui.pendingCtx[current.ID] = m
				genui.mu.Unlock()
			}
			answer(true, current.Version, "")
			return nil
		}
	} else if hasVersion && int(baseVersion) != current.Version {
		answer(false, 0, fmt.Sprintf("The agent changed this %s meanwhile (now v%d); review your edits on it and send again.", genuiNoun(current.Kind), current.Version))
		return nil
	}
	spec := current.Spec
	if current.Kind != "html" {
		if rawSpec, ok := event["spec"]; ok {
			normalized, err := genuiNormalize(current.Kind, rawSpec)
			if err != nil {
				answer(false, 0, err.Error())
				return nil
			}
			spec = normalized
		}
	}
	next := &genuiSurface{ID: current.ID, Version: current.Version + 1, Kind: current.Kind, Title: current.Title, Spec: spec}
	genui.mu.Lock()
	genui.surfaces[next.ID] = next
	genui.mu.Unlock()
	note := genuiOptionalText(event["note"], genuiMaxText)
	content := genuiEventContent(next, changes, note)
	_ = ctx.SendMessage(genuiEventMessage, content, true, sdk.SendMessageOptions{
		TriggerTurn: boolPtr(true),
		Details:     genuiSurfaceDetails(next),
	})
	answer(true, next.Version, "")
	return nil
}

func boolPtr(v bool) *bool { return &v }

func genuiEventContent(s *genuiSurface, changes []any, note string) string {
	lines := []string{fmt.Sprintf("The user edited the %s \"%s\" (%s, now v%d) in the app:", genuiNoun(s.Kind), s.Title, s.ID, s.Version)}
	if note != "" {
		lines = append(lines, "Note from the user: "+note)
	}
	lines = append(lines, "Changes: "+mustJSON(changes))
	lines = append(lines, genuiSummary(s))
	return strings.Join(lines, "\n")
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func genuiSyncTool(ctx sdk.Context, mode string) {
	active, err := ctx.GetActiveTools()
	if err != nil {
		return
	}
	on := genuiContains(active, genuiTool)
	if mode == "off" && on {
		var next []string
		for _, n := range active {
			if n != genuiTool {
				next = append(next, n)
			}
		}
		ctx.SetActiveTools(next)
	} else if mode != "off" && !on {
		ctx.SetActiveTools(append(active, genuiTool))
	}
}

// sortedKeys returns a map's keys in a stable order (for summaries).
func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
