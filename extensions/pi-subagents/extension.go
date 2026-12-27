// Package pi_subagents is a Go port (partial) of pi-subagents: delegation to child sessions. It ports the agent and chain
// definitions, their discovery, the `subagent` tool's list and get actions, and the tool-activation loader; see port/PORT.md.
package pi_subagents

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

const (
	extensionID   = "pi-subagents"
	loaderName    = "subagents_enable"
	subagentName  = "subagent"
	asyncWidget   = "subagent-async"
	promptSnippet = "For operator-requested delegation, use subagents; compose multi-child work in one workflow call."
)

//go:embed tooldefs.json
var tooldefsJSON []byte

type toolDef struct {
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

func toolDefs() map[string]toolDef {
	var defs map[string]toolDef
	if err := json.Unmarshal(tooldefsJSON, &defs); err != nil {
		panic("pi-subagents: tooldefs.json: " + err.Error())
	}
	return defs
}

// nextSelection is the active tool list after subagents_enable (include) or at session start: the subagent tool added or
// removed, the loader kept, no duplicates (the original's setSelection).
func nextSelection(active []string, include bool) []string {
	var next []string
	for _, n := range active {
		if include || n != subagentName {
			next = append(next, n)
		}
	}
	if include {
		next = append(next, subagentName)
	}
	has := false
	for _, n := range next {
		has = has || n == loaderName
	}
	if !has {
		next = append(next, loaderName)
	}
	seen := map[string]bool{}
	uniq := []string{}
	for _, n := range next {
		if !seen[n] {
			seen[n] = true
			uniq = append(uniq, n)
		}
	}
	return uniq
}

func setSelection(ctx sdk.Context, include bool) error {
	active, err := ctx.GetActiveTools()
	if err != nil {
		return err
	}
	ctx.SetActiveTools(nextSelection(active, include))
	return nil
}

func textResult(text string, isError bool) sdk.ToolResult {
	return sdk.ToolResult{Content: text, IsError: isError}
}

func init() {
	registerAction("list", []string{"agentScope", "capabilities"}, func(ctx sdk.Context, params map[string]any) (any, error) {
		return manageOutcome(listAgents(ctx.Cwd(), params))
	})
	registerAction("get", []string{"agent", "agentScope"}, func(ctx sdk.Context, params map[string]any) (any, error) {
		return manageOutcome(getAgent(ctx.Cwd(), params))
	})
}

// extensionHooks add what a slice registers (tools, commands, events, flags) to the extension. A slice appends its hook from
// an init() in its own file, so no slice edits Extension() for another.
var extensionHooks []func(e *sdk.Extension)

// manageOutcome is the tool result of a management action.
func manageOutcome(r manageResult) (any, error) {
	if r.isError {
		// Pi reports a refused action as a failed tool call: the content, empty details, the error flag on the event
		return nil, sdk.NewToolError(r.text)
	}
	return explicitOK{Content: r.text, Details: map[string]any{"mode": "management", "results": []any{}}}, nil
}

var controlUnsubscribe func()

// Extension returns the subagents extension.
func Extension() *sdk.Extension {
	e := sdk.New(extensionID)

	e.RegisterTool(sdk.ToolDefinition{
		Name:          subagentName,
		Label:         "Subagent",
		Description:   "Delegate to a specialist agent, or manage runs. agent+task runs one child; action picks list|get|status|stop|interrupt|resume|steer|guide|help. help:true lists every field.",
		PromptSnippet: "Delegate to a specialist agent: subagent({agent, task}); {action:\"list\"} shows them.",
		PromptGuidelines: []string{"Do not invoke subagents unless the operator requested delegation directly or through applicable instructions."},
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":       map[string]any{"type": "string", "enum": []string{"list", "get", "status", "stop", "interrupt", "resume", "steer", "guide", "help"}},
				"agent":        map[string]any{"type": "string", "description": "Agent name from {action:\"list\"}."},
				"task":         map[string]any{"type": "string", "description": "What the child should do."},
				"async":        map[string]any{"type": "boolean", "description": "Run detached; it reports back when it ends."},
				"model":        map[string]any{"type": "string", "description": "Optional provider/model override."},
				"thinking":     map[string]any{"type": "string", "description": "Optional thinking level."},
				"timeoutMs":    map[string]any{"type": "integer", "description": "Deadline for the run."},
				"output":       map[string]any{"type": "string", "description": "Bind the answer to a file path, or \"false\" to turn it off."},
				"agentScope":   map[string]any{"type": "string", "enum": []string{"user", "project", "both"}},
				"capabilities": map[string]any{"type": "boolean", "description": "With action:\"list\", include each agent's tools and model."},
				"cwd":          map[string]any{"type": "string"},
				"context":      map[string]any{"type": "string", "enum": []string{"fresh", "fork"}},
				"id":           map[string]any{"type": "string", "description": "Run id for status/stop/steer/resume."},
				"message":      map[string]any{"type": "string", "description": "Message for steer/resume/reply."},
				"topic":        map[string]any{"type": "string", "description": "Guide topic for action:\"guide\"."},
				"input":        map[string]any{"type": "string", "description": "JSON object carrying any advanced field of the full port."},
				"help":         map[string]any{"type": "boolean"},
			},
		},
		Execute: executeLeanSubagent,
	})

	e.RegisterTool(sdk.ToolDefinition{
		Name:          "subagent_run",
		Label:         "Subagent run",
		Description:   "Delegate a task to a named subagent. Compatibility alias of subagent({agent, task}).",
		PromptSnippet: promptSnippet,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent":      map[string]any{"type": "string"},
				"task":       map[string]any{"type": "string"},
				"async":      map[string]any{"type": "boolean"},
				"model":      map[string]any{"type": "string"},
				"thinking":   map[string]any{"type": "string"},
				"timeoutMs":  map[string]any{"type": "integer"},
				"output":     map[string]any{"type": "string"},
				"cwd":        map[string]any{"type": "string"},
				"context":    map[string]any{"type": "string"},
				"label":      map[string]any{"type": "string"},
				"mode":       map[string]any{"type": "string"},
			},
		},
		Execute: executeLeanSubagent,
	})

	e.Command("run-chain", "Run a .chain.md chain: /run-chain <chain> <task> (Go port addition)", runChainCommand)
	e.Command("subagents-fleet", "Show the subagent fleet inspector (Go port: the original's SubagentFleetComponent; its text view without a UI): /subagents-fleet", fleetCommand)

	// completion notices render in the transcript as one compact ● line (notify.go)
	e.MessageRenderer(subagentNotifyType, notifyRenderer)

	e.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		// The original asks git for the repository root while it starts (recovery of its worktrees); the port probes the
		// same way and has no worktrees to recover.
		_, _ = ctx.Exec("git", []string{"-C", ctx.Cwd(), "rev-parse", "--show-toplevel"})
		_ = ctx.SetWidget(asyncWidget, nil)
		// the async agents view: the registry's runs as the `subagent-async` widget rows, live while children run
		dir := ""
		if f, err := ctx.GetSessionFile(); err == nil && f != nil {
			dir, _ = ctx.SessionManager().GetSessionDir()
		}
		setChildSessionDir(dir)
		id := ""
		if sid, err := ctx.SessionManager().GetSessionID(); err == nil {
			id = sid
			setParentSessionID(id)
			startSessionLink(id) // this session's children talk to it over the parent link (link.go)
		}
		if parent := os.Getenv("PIG_PARENT_SESSION"); parent != "" {
			// this process is a delegated child: serve the parent link's operations on its own session
			go serveParentLink(parent, parentSessionIDFor(), func(op string, req map[string]any) error {
				switch op {
				case "steer":
					message, _ := req["message"].(string)
					return ctx.SendUserMessage(message, "steer") // the host queues it at the turn's next safe point
				case "event":
					// a parent's bridge event (event_bridge.go): re-emit it on this session's bus. An event that names no
					// channel, or one this bus refuses, is dropped like every bridge event that cannot be delivered.
					channel, _ := req["channel"].(string)
					if channel == "" {
						return nil
					}
					return ctx.Events().Emit(channel, req["data"])
				default:
					return fmt.Errorf("unknown link operation %q", op)
				}
			})
		}
		// The event bridge (event_bridge.go): this session's two bus channels — the ones carrying a contained event
		// for the session across the link — and the bus a child's pushed event is re-emitted on.
		bindBridgeListeners(ctx)
		setBridgeEmitter(func(channel string, data any) error { return ctx.Events().Emit(channel, data) })
		setCompletionSender(func(content string, display bool, details any) error {
			// gentle-agents.result carries details.gentleAgents so GPUI draws its agent card.
			return ctx.SendMessage(subagentNotifyType, content, display, sdk.SendMessageOptions{TriggerTurn: sdk.Bool(true), Details: details})
		})
		setQuestionSender(func(content string, display bool) error {
			// a child's parked question wakes the session the same way (contact.go)
			return ctx.SendMessage(subagentQuestionType, content, display, sdk.SendMessageOptions{TriggerTurn: sdk.Bool(true)})
		})
		fleet.reset()
		// The fleet this session had re-attaches from its sidecar (sidecar.go): the runs it showed before the process
		// exited, a run that had not finished paused — and from here every transition is written back to it.
		fleet.restore(dir, id)
		fleet.bindPersist(dir, id)
		fleet.setSink(func(rows []string) {
			_ = ctx.SetWidget(asyncWidget, rows)
			_ = ctx.SetWidget("gentle-agents", []string{activityJSONFromRuns(fleet.snapshot(), fleetNow())})
			_ = ctx.Events().Emit("pi-subagents:changed", map[string]any{})
		})
		if controlUnsubscribe != nil {
			controlUnsubscribe()
		}
		controlUnsubscribe, _ = ctx.Events().On("pi-subagents:control", func(c sdk.Context, data any) error {
			m, _ := data.(map[string]any)
			op, _ := m["op"].(string)
			id, _ := m["id"].(string)
			if controlRun(id, op) {
				_ = c.Events().Emit("pi-subagents:changed", map[string]any{})
			}
			return nil
		})
		return nil, nil
	})
	e.OnEvent(sdk.EventSessionShutdown, func(ctx sdk.Context, _ map[string]any) (any, error) {
		// the last snapshot of the session's fleet — a run still going is recorded paused — before stopAll cancels
		// its child; it also silences every later write, so those cancellations cannot rewrite it as `stopped`
		fleet.finalizePersist()
		fleet.stopAll()
		setChildSessionDir("")
		setParentSessionID("")
		closeSessionLink()
		setCompletionSender(nil)
		setQuestionSender(nil)
		setBridgeEmitter(nil)    // a child's push arriving now is refused, never emitted into a dead session's bus
		releaseBridgeListeners() // the pair this session bound at start
		closeInspectTempFiles()  // the inspect snapshots' blocking handles close, then the copies are removed
		if controlUnsubscribe != nil {
			controlUnsubscribe()
			controlUnsubscribe = nil
		}
		fleet.setSink(nil)
		_ = ctx.SetWidget(asyncWidget, nil)
		_ = ctx.SetWidget("gentle-agents", nil)
		return nil, nil
	})
	for _, hook := range extensionHooks {
		hook(e)
	}
	return e
}

// executeSubagent runs a management action (list, get) or one agent; every other input is refused (refuse.go).
func executeSubagent(ctx sdk.Context, params map[string]any) (any, error) {
	action := ""
	if v := params["action"]; v != nil {
		s, isString := v.(string)
		if !isString || jsTrim(s) == "" {
			return nil, sdk.NewToolError("action must be a non-empty management/control action, or omit action and use workflowScript.")
		}
		action = jsTrim(s)
	}
	if msg := refuseUnsupported(params, action); msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	if action == "" {
		return runOne(ctx, params)
	}
	return actions[action].run(ctx, params)
}

// explicitOK is a successful result that says so (the original's tool results carry isError: false).
type explicitOK struct {
	Content string
	Details any
}

func (r explicitOK) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Content string `json:"content"`
		Details any    `json:"details,omitempty"`
		IsError bool   `json:"is_error"`
	}{r.Content, r.Details, false})
}

// cancellation closes when the request is cancelled or the run is aborted (the user pressed Escape, the session ended):
// a child still running then is stopped.
func cancellation(ctx sdk.Context) (<-chan struct{}, func()) {
	var run <-chan struct{}
	if sig := ctx.Signal(); sig != nil {
		run = sig.Done()
	}
	return eitherDone(ctx.Done(), run)
}

// findChain returns the chain called name; of several with that name (user, then project) the last one wins.
func findChain(chains []ChainConfig, name string) *ChainConfig {
	var found *ChainConfig
	for i := range chains {
		if chains[i].Name == name || chains[i].LocalName == name {
			found = &chains[i]
		}
	}
	return found
}

// runOne is the single-agent run: {agent, task}, the original's one-child form.
func runOne(ctx sdk.Context, params map[string]any) (any, error) {
	if params["agent"] == nil && params["task"] == nil {
		return nil, sdk.NewToolError("Execution requires either { agent, task? } for one child, a named workflow resource, or a non-empty workflowScript or workflowScriptPath for orchestration.")
	}
	name, _ := params["agent"].(string)
	name = jsTrim(name)
	if name == "" {
		return nil, sdk.NewToolError("Structured single-child execution requires agent to be a non-empty string.")
	}
	task, taskIsString := params["task"].(string)
	if params["task"] != nil && !taskIsString {
		return nil, sdk.NewToolError("Structured single-child task must be a string when provided.")
	}
	if task == "" {
		return nil, sdk.NewToolError(refusal("a run without `task`"))
	}
	// The launch deadline resolves before the agent does (the original's resolveSingleAgentLaunchTimeout runs in
	// execute, above the single-agent dispatch); `checkpointBeforeDeadlineMs` is validated with it, and `output` needs
	// the agent's own default, so it is resolved below with the run.
	timeoutMs, msg := runTimeoutParam(params)
	if msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	checkpointMs, msg := checkpointParam(params)
	if msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	if msg := nestedBlocked(os.Getenv); msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	scope := ResolveExecutionAgentScope(params["agentScope"])
	d := DiscoverAgents(ctx.Cwd(), scope)
	a, msg := ResolveAgentName(name, d.Agents)
	if a == nil {
		if diag := blockingDiagnostic(name, nil, d.Diagnostics); diag != nil {
			msg = fmt.Sprintf("Agent '%s' has invalid configuration: %s", name, diag.Error)
		} else if msg == "" {
			msg = fmt.Sprintf("Unknown agent '%s'. Available: %s.", name, strings.Join(sortedNames(d.Agents), ", "))
		}
		return nil, sdk.NewToolError(msg)
	}
	defaults, err := subagentSettingsFor(ctx.Cwd(), scope)
	if err != nil {
		return nil, sdk.NewToolError(err.Error())
	}
	withDefaults := defaults.apply(*a)
	withDefaults = applyProfileOverride(withDefaults)
	a = &withDefaults
	requested, _ := params["cwd"].(string)
	cwd, err := resolveRunCwd(ctx.Cwd(), requested)
	if err != nil {
		return nil, sdk.NewToolError(err.Error())
	}
	if w := noExtensionsWarning(a); w != "" {
		ctx.Notify(w, "warning")
	}
	model, _ := params["model"].(string)
	includeProgress, msg := includeProgressParam(params)
	if msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	async, msg := asyncParam(params)
	if msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	if !async {
		// the original steers the pre-deadline checkpoint on async single runs only
		checkpointMs = 0
	}
	outputFile, msg := outputParam(params, a.Output)
	if msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	contextMode, msg := contextParam(params)
	if msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	outputMode, msg := outputModeParam(params)
	if msg != "" {
		return nil, sdk.NewToolError(msg)
	}
	if params["outputMode"] == nil && a.OutputMode != "" {
		outputMode = a.OutputMode // the agent's frontmatter default, between the call and "inline"
	}
	var forkID string
	if contextMode == "fork" || (params["context"] == nil && a.DefaultContext == "fork") {
		// explicit fork is strict with the original's errors; the agent's implicit `defaultContext: fork` prefers a
		// branch and falls back to fresh when the parent session cannot make one (the original's canUseImplicitFork)
		id, ferr := forkParentSession(ctx, childSessionDirFor())
		switch {
		case ferr == nil:
			forkID = id
		case params["context"] != nil:
			return nil, sdk.NewToolError(ferr.Error())
		}
	}
	run := fleet.beginRun("single", a.Name, task, cwd)
	run.setOutputMode(outputMode)
	if forkID != "" {
		run.setForkID(forkID)
	}
	outputPath := singleOutputPath(outputFile, run.id, childSessionDirFor())
	run.setLaunchOptions(timeoutMs, checkpointMs, outputPath) // the child's prompt gets the output instruction (run.go)
	if async {
		startAsyncRunOn(run, cwd, a, task, model)
		details := map[string]any{"mode": "single", "results": []any{}, "asyncId": run.id, "gentleAgents": map[string]any{"agent": a.Name, "taskId": run.id, "status": "running"}}
		if includeProgress {
			details["progress"] = []any{detachedProgressRecord(a, task, model)}
		}
		return explicitOK{Content: asyncStartedMessage(a.Name, run.id), Details: details}, nil
	}
	done, stop := cancellation(ctx)
	defer stop()
	out, st, err := runAgent(done, cwd, a, task, model, paneHostFor(ctx, defaults), run)
	if err != nil {
		return nil, sdk.NewToolError(err.Error())
	}
	details := map[string]any{"mode": "single", "agent": a.Name}
	if includeProgress {
		details["progress"] = []any{progressRecordOf(st, 0, fleetNow(), effectiveModel(a, model))}
	}
	return explicitOK{Content: out, Details: details}, nil
}

// includeProgressParam reads `includeProgress`: set, the result carries the run's full progress record (the original's
// AgentProgress; its subagent-executor.ts adds details.progress only when the flag is set, default false).
func includeProgressParam(params map[string]any) (bool, string) {
	v, ok := params["includeProgress"]
	if !ok || v == nil {
		return false, ""
	}
	if b, isBool := v.(bool); isBool {
		return b, ""
	}
	return false, "includeProgress must be a boolean when provided."
}

// runChainCommand is `/run-chain <chain> <task>`: the chain files are the original's format; running them this way is an
// addition (the original runs chains through its scripted workflows).
func runChainCommand(ctx sdk.Context, args string) error {
	fields := strings.SplitN(jsTrim(args), " ", 2)
	if fields[0] == "" || len(fields) < 2 || jsTrim(fields[1]) == "" {
		ctx.Notify("Usage: /run-chain <chain> <task>", "error")
		return nil
	}
	if msg := nestedBlocked(os.Getenv); msg != "" {
		ctx.Notify(msg, "error")
		return nil
	}
	d := DiscoverAgentsAll(ctx.Cwd())
	chain := findChain(d.Chains, fields[0])
	if chain == nil {
		ctx.Notify(fmt.Sprintf("Unknown chain '%s'.", fields[0]), "error")
		return nil
	}
	defaults, err := subagentSettingsFor(ctx.Cwd(), ScopeBoth)
	if err != nil {
		ctx.Notify(err.Error(), "error")
		return nil
	}
	agents := MergeAgentsForScope(ScopeBoth, d.User, d.Project, d.Builtin, d.Package)
	for i := range agents {
		agents[i] = defaults.apply(agents[i])
	}
	for _, s := range chain.Steps {
		if a, _ := ResolveAgentName(s.Agent, agents); a != nil {
			if w := noExtensionsWarning(a); w != "" {
				ctx.Notify(w, "warning")
			}
		}
	}
	done, stop := cancellation(ctx)
	defer stop()
	out, err := runChain(done, ctx.Cwd(), chain, agents, jsTrim(fields[1]), func(s string) { ctx.Notify(s, "info") }, paneHostFor(ctx, defaults))
	if err != nil {
		ctx.Notify(err.Error(), "error")
		return nil
	}
	ctx.Notify(out, "info")
	return nil
}

// paneHostFor is the pane runner for this session, or nil when children run hidden (the settings, the terminal's
// environment, the platform). An in-memory parent session has no directory, so the runner uses a temporary one.
func paneHostFor(ctx sdk.Context, s subagentSettings) paneRunner {
	herdr, rex := panesEnabled(s, os.Getenv, runtime.GOOS), rexPanesEnabled(s, os.Getenv, runtime.GOOS)
	if !herdr && !rex {
		return nil
	}
	dir := ""
	if f, err := ctx.GetSessionFile(); err == nil && f != nil {
		dir, _ = ctx.SessionManager().GetSessionDir()
	}
	if herdr {
		return &paneHost{socket: os.Getenv("HC_TERMINAL_SOCKET"), parent: os.Getenv("HC_TERMINAL_ID"), sessionDir: dir, notify: ctx.Notify}
	}
	return &rexHost{bin: rexBinary(os.Getenv), session: os.Getenv("REX_SESSION"), parent: os.Getenv("REX_BLOCK"), sessionDir: dir, notify: ctx.Notify}
}

// executeLeanSubagent folds the small schema into the engine's fields and runs it.
func executeLeanSubagent(ctx sdk.Context, params map[string]any) (any, error) {
	fields := map[string]any{}
	if input, ok := params["input"].(string); ok && strings.HasPrefix(strings.TrimSpace(input), "{") {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(input), &parsed); err == nil {
			for k, v := range parsed {
				fields[k] = v
			}
		}
	}
	for k, v := range params {
		if k == "input" || k == "help" {
			continue
		}
		fields[k] = v
	}
	if help, _ := params["help"].(bool); help || fields["action"] == "help" {
		return sdk.ToolResult{Content: leanHelpText(), Details: map[string]any{}}, nil
	}
	return executeSubagent(ctx, fields)
}

func leanHelpText() string {
	return strings.Join([]string{
		"subagent — delegate to a specialist agent.",
		"",
		"Common calls:",
		"  {action:\"list\", capabilities:true}          the agents you can run",
		"  {agent:\"scout\", task:\"...\"}               run one child and return its answer",
		"  {agent:\"scout\", task:\"...\", async:true}    run detached",
		"  {action:\"status\", id}                       one run's state",
		"  {action:\"steer\", id, message}               message a running child",
		"  {action:\"stop\", id}                         stop a run",
		"  {action:\"resume\", id, message}              continue a finished child's session",
		"  {action:\"guide\", topic:\"workflows\"}         how the port's advanced features work",
		"",
		"Lean fields: action, agent, task, async, model, thinking, timeoutMs, output,",
		"agentScope, capabilities, cwd, context, id, message, topic, input, help.",
		"For any other field of the full port (workflow scripts, worktree, acceptance,",
		"agentContract, missions, …) pass a JSON object in `input`.",
		"The Go port refuses what it has not ported, naming the original package.",
	}, "\n")
}
