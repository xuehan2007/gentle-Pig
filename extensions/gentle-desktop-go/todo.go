package gentledesktopgo

import (
	"encoding/json"
	"os"
	"strings"
	"sync"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// Gentle Todo: the task list the model keeps while it works. A Go port of
// gentle-pi's extensions/gentle-todo.ts: same tool name ("todo"), same
// actions (write/add/update/clear/list), same statuses, and the same state
// the app's todo island reads from get_snapshot's `todo` section.

const todoToolName = "todo"

var todoStatuses = []string{"pending", "in_progress", "blocked", "done", "dropped"}

type todoTask struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

var (
	todoMu     sync.Mutex
	todoTasks  = []todoTask{}
	todoNextID = 1
)

const todoReminderAfterTurns = 4

const todoReminder = "The todo plan has not been reviewed during several tool-use turns. Check whether it still matches the work performed and update tasks where needed. Do not mark work done without verification."

var todoClearNextTurn bool
var todoTurnHadTool bool

var (
	todoTurnsMu    sync.Mutex
	todoTurnsSince int
	todoReminded   bool
)

// todoToolDone resets the reminder counter whenever the todo tool runs.
func todoToolDone() {
	todoTurnsMu.Lock()
	todoTurnsSince, todoReminded = 0, false
	todoTurnsMu.Unlock()
}

// todoOtherToolDone counts one tool-use turn; after a few the model is reminded
// once to review a plan that still has open tasks.
func todoOtherToolDone(ctx sdk.Context) {
	todoTurnsMu.Lock()
	todoTurnsSince++
	due := todoTurnsSince >= todoReminderAfterTurns && !todoReminded
	if due {
		todoReminded = true
	}
	todoTurnsMu.Unlock()
	if !due {
		return
	}
	todoMu.Lock()
	actionable := false
	for _, task := range todoTasks {
		if task.Status == "pending" || task.Status == "in_progress" {
			actionable = true
			break
		}
	}
	todoMu.Unlock()
	if !actionable {
		return
	}
	off := false
	_ = ctx.SendMessage("gentle-todo-reminder", todoReminder, false, sdk.SendMessageOptions{TriggerTurn: &off})
}

// registerTodoEvents wires the reminder to the session's tool turns.
func registerTodoEvents(ext *sdk.Extension, state *rpcState) {
	ext.OnEvent(sdk.EventToolExecutionEnd, func(ctx sdk.Context, data map[string]any) (any, error) {
		name, _ := data["toolName"].(string)
		if name == todoToolName {
			todoToolDone()
			if state != nil {
				state.pushSessionSnapshot(ctx, map[string]any{"todo": todoSection()})
			}
			return nil, nil
		}
		todoTurnHadTool = true
		return nil, nil
	})
	ext.OnEvent(sdk.EventTurnEnd, func(ctx sdk.Context, _ map[string]any) (any, error) {
		if todoTurnHadTool {
			todoTurnHadTool = false
			todoOtherToolDone(ctx)
		}
		return nil, nil
	})
	ext.OnEvent(sdk.EventAgentEnd, func(_ sdk.Context, _ map[string]any) (any, error) {
		todoTurnsMu.Lock()
		todoTurnsSince, todoReminded = 0, false
		todoTurnsMu.Unlock()
		// All done: the finished list clears when the next turn starts, as gentle-pi does.
		todoMu.Lock()
		if len(todoTasks) > 0 {
			open := 0
			for _, task := range todoTasks {
				if task.Status != "done" && task.Status != "dropped" {
					open++
				}
			}
			todoClearNextTurn = open == 0
		}
		todoMu.Unlock()
		return nil, nil
	})
	ext.OnEvent(sdk.EventMessageStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		cleared := false
		todoMu.Lock()
		if todoClearNextTurn {
			todoTasks = []todoTask{}
			todoClearNextTurn = false
			cleared = true
		}
		todoMu.Unlock()
		if cleared && state != nil {
			state.pushSessionSnapshot(ctx, map[string]any{"todo": todoSection()})
		}
		return nil, nil
	})
}

func registerTodoTool(ext *sdk.Extension) {
	ext.RegisterTool(sdk.ToolDefinition{
		Name:          todoToolName,
		Label:         "Todo",
		Description:   "Plan and track multi-step work. write=set whole list, update=move one task, add=new task, clear=reset, list=read back.",
		PromptSnippet: "Track multi-step work; rewrite the whole list as the plan changes",
		PromptGuidelines: []string{
			"Use todo only for large tracked work or when the user asks for one; small tasks need none.",
			"Mark a task in_progress before starting it and done right after finishing it; keep exactly one task in_progress.",
			"Prefer write with the complete list whenever the plan changes; keep ids of tasks that already exist.",
			"Never mark a task done while tests fail or the work is partial; add a task for the blocker instead.",
			"Mark a task blocked with a note naming what it waits for only when that is outside the list; a prerequisite in the list is ordering, so keep the task pending.",
			"When the plan changes, mark tasks it made obsolete dropped, never done; dropped tasks no longer count as open.",
		},
		Parameters: sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"action"},
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"write", "add", "update", "clear", "list"}},
				"tasks": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type":                 "object",
						"additionalProperties": false,
						"required":             []string{"title"},
						"properties": map[string]any{
							"id":     map[string]any{"type": "integer"},
							"title":  map[string]any{"type": "string"},
							"status": map[string]any{"type": "string", "enum": todoStatuses},
							"note":   map[string]any{"type": "string"},
						},
					},
				},
				"id":     map[string]any{"type": "integer"},
				"title":  map[string]any{"type": "string"},
				"status": map[string]any{"type": "string", "enum": todoStatuses},
				"note":   map[string]any{"type": "string"},
			},
		},
		Execute: func(ctx sdk.Context, params map[string]any) (any, error) {
			res, err := applyTodoTool(ctx, params)
			if err == nil {
				if tr, ok := res.(sdk.ToolResult); ok && !tr.IsError {
					if action, _ := params["action"].(string); action != "list" {
						sendTodoState(ctx)
					}
				}
			}
			return res, err
		},
	})
}

func todoStatusOf(v any) string {
	s, _ := v.(string)
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "", "pending":
		return "pending"
	case "in_progress", "in-progress", "in progress":
		return "in_progress"
	case "blocked":
		return "blocked"
	case "done", "completed":
		return "done"
	case "dropped":
		return "dropped"
	}
	return ""
}

func todoSummaryText(tasks []todoTask) string {
	done, inProgress, blocked, dropped := 0, 0, 0, 0
	for _, t := range tasks {
		switch t.Status {
		case "done":
			done++
		case "in_progress":
			inProgress++
		case "blocked":
			blocked++
		case "dropped":
			dropped++
		}
	}
	total := len(tasks)
	noun := "tasks"
	if total == 1 {
		noun = "task"
	}
	text := plural(total, noun) + " · " + plural(done, "done") + " · " + plural(inProgress, "in progress")
	if blocked > 0 {
		text += " · " + plural(blocked, "blocked")
	}
	if dropped > 0 {
		text += " · " + plural(dropped, "dropped")
	}
	return text
}

func plural(n int, word string) string {
	return strings.TrimSpace(strings.Join([]string{itoa(n), word}, " "))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func applyTodoTool(_ sdk.Context, params map[string]any) (any, error) {
	action, _ := params["action"].(string)
	todoMu.Lock()
	defer todoMu.Unlock()
	fail := func(msg string) (any, error) {
		return sdk.ToolResult{Content: "Error: " + msg, Details: map[string]any{"error": msg}, IsError: true}, nil
	}
	switch action {
	case "write":
		todoToolDone()
		raw, _ := params["tasks"].([]any)
		tasks := make([]todoTask, 0, len(raw))
		next := todoNextID
		for _, r := range raw {
			m, _ := r.(map[string]any)
			title, _ := m["title"].(string)
			if strings.TrimSpace(title) == "" {
				return fail("title is required")
			}
			status := todoStatusOf(m["status"])
			if status == "" {
				return fail("unknown status (use pending, in_progress, blocked, done, dropped)")
			}
			note, _ := m["note"].(string)
			if status == "blocked" && strings.TrimSpace(note) == "" {
				return fail("blocked needs a note")
			}
			id := 0
			if f, ok := m["id"].(float64); ok && f > 0 && int(f) == int(f) {
				id = int(f)
			}
			if id == 0 {
				id = next
				next++
			}
			if id >= next {
				next = id + 1
			}
			tasks = append(tasks, todoTask{ID: id, Title: strings.TrimSpace(title), Status: status, Note: strings.TrimSpace(note)})
		}
		todoTasks = tasks
		todoNextID = next
		return sdk.ToolResult{Content: "Todo list written: " + todoSummaryText(todoTasks), Details: todoDetails(todoTasks)}, nil
	case "add":
		todoToolDone()
		title, _ := params["title"].(string)
		if strings.TrimSpace(title) == "" {
			return fail("title is required")
		}
		status := todoStatusOf(params["status"])
		if status == "" {
			return fail("unknown status")
		}
		note, _ := params["note"].(string)
		if status == "blocked" && strings.TrimSpace(note) == "" {
			return fail("blocked needs a note")
		}
		t := todoTask{ID: todoNextID, Title: strings.TrimSpace(title), Status: status, Note: strings.TrimSpace(note)}
		todoNextID++
		todoTasks = append(todoTasks, t)
		return sdk.ToolResult{Content: "Added #" + itoa(t.ID) + " " + t.Title + " (" + t.Status + ")", Details: todoDetails(todoTasks)}, nil
	case "update":
		todoToolDone()
		var target *todoTask
		if f, ok := params["id"].(float64); ok {
			for i := range todoTasks {
				if todoTasks[i].ID == int(f) {
					target = &todoTasks[i]
					break
				}
			}
		}
		if target == nil {
			return fail("no such task")
		}
		if params["status"] != nil {
			status := todoStatusOf(params["status"])
			if status == "" {
				return fail("unknown status")
			}
			target.Status = status
		}
		if s, ok := params["title"].(string); ok && strings.TrimSpace(s) != "" {
			target.Title = strings.TrimSpace(s)
		}
		if s, ok := params["note"].(string); ok {
			target.Note = strings.TrimSpace(s)
		}
		if target.Status == "blocked" && target.Note == "" {
			return fail("blocked needs a note")
		}
		return sdk.ToolResult{Content: "#" + itoa(target.ID) + " " + target.Title + " " + target.Status, Details: todoDetails(todoTasks)}, nil
	case "clear":
		n := len(todoTasks)
		todoTasks = []todoTask{}
		return sdk.ToolResult{Content: "Cleared " + plural(n, "tasks"), Details: todoDetails(todoTasks)}, nil
	case "list":
		if len(todoTasks) == 0 {
			return sdk.ToolResult{Content: "No tasks.", Details: todoDetails(todoTasks)}, nil
		}
		var lines []string
		for _, t := range todoTasks {
			line := "[" + t.Status + "] #" + itoa(t.ID) + " " + t.Title
			if t.Note != "" {
				line += " — " + t.Note
			}
			lines = append(lines, line)
		}
		return sdk.ToolResult{Content: strings.Join(lines, "\n"), Details: todoDetails(todoTasks)}, nil
	}
	return fail("unknown action")
}

// todoDetails is the tool result details: the list itself, plus the
// gentleTodo.tasks shape the app reads when it rebuilds the list from history.
func todoDetails(tasks []todoTask) map[string]any {
	return map[string]any{"tasks": tasks, "gentleTodo": map[string]any{"tasks": tasks}}
}

// todoSection is the get_snapshot `todo` section built from the tool state.
func todoSection() map[string]any {
	todoMu.Lock()
	defer todoMu.Unlock()
	items := make([]map[string]any, 0, len(todoTasks))
	done, dropped := 0, 0
	var current any
	for _, t := range todoTasks {
		if t.Status == "done" {
			done++
		}
		if t.Status == "dropped" {
			dropped++
		}
		if t.Status == "in_progress" && current == nil {
			current = t.Title
		}
		var note any
		if t.Note != "" {
			note = t.Note
		}
		items = append(items, map[string]any{"id": t.ID, "title": t.Title, "state": t.Status, "note": note})
	}
	return map[string]any{
		"items":     items,
		"progress":  map[string]any{"done": done, "total": len(todoTasks), "open": len(todoTasks) - done - dropped},
		"current":   current,
		"truncated": false,
	}
}

// todoSectionIfAny returns the section only when there are tasks. An absent
// section keeps GPUI's history/tool-result paths alive (the session feed's
// null todo means "no feed list"), instead of pinning an empty list forever.
func todoSectionIfAny() (map[string]any, bool) {
	todoMu.Lock()
	n := len(todoTasks)
	todoMu.Unlock()
	if n == 0 {
		return nil, false
	}
	return todoSection(), true
}


// replayTodoFromSessionFile restores the last todo list from the session JSONL
// on session start/resume, like gentle-pi's replayTodo. A finished list is
// history and starts empty.
func replayTodoFromSessionFile() {
	path := sessionFilePath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var lastTasks []todoTask
	var scan func(v any)
	scan = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if g, ok := x["gentleTodo"].(map[string]any); ok {
				if arr, ok := g["tasks"].([]any); ok {
					var tasks []todoTask
					for _, raw := range arr {
						m, _ := raw.(map[string]any)
						if m == nil {
							continue
						}
						title, _ := m["title"].(string)
						status := todoStatusOf(m["status"])
						if strings.TrimSpace(title) == "" || status == "" {
							continue
						}
						id := 0
						if f, ok := m["id"].(float64); ok {
							id = int(f)
						}
						note, _ := m["note"].(string)
						tasks = append(tasks, todoTask{ID: id, Title: strings.TrimSpace(title), Status: status, Note: strings.TrimSpace(note)})
					}
					lastTasks = tasks
				}
			}
			for _, child := range x {
				scan(child)
			}
		case []any:
			for _, child := range x {
				scan(child)
			}
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var v any
		if json.Unmarshal([]byte(line), &v) == nil {
			scan(v)
		}
	}
	if len(lastTasks) == 0 {
		return
	}
	open := 0
	maxID := 0
	for _, task := range lastTasks {
		if task.Status != "done" && task.Status != "dropped" {
			open++
		}
		if task.ID > maxID {
			maxID = task.ID
		}
	}
	todoMu.Lock()
	defer todoMu.Unlock()
	if open == 0 {
		todoTasks = []todoTask{}
		todoClearNextTurn = false
		return
	}
	for i := range lastTasks {
		if lastTasks[i].ID == 0 {
			maxID++
			lastTasks[i].ID = maxID
		}
	}
	todoTasks = lastTasks
	if maxID+1 > todoNextID || todoNextID == 1 {
		todoNextID = maxID + 1
	}
	todoClearNextTurn = false
}


func sendTodoState(ctx sdk.Context) {
	todoMu.Lock()
	open := 0
	var lines []string
	for i, task := range todoTasks {
		if task.Status != "done" && task.Status != "dropped" { open++ }
		note := ""
		if task.Note != "" { note = " — " + task.Note }
		lines = append(lines, itoa(i+1)+". ["+task.Status+"] "+task.Title+note)
	}
	todoMu.Unlock()
	if sid, err := ctx.GetSessionID(); err == nil {
		todoMu.Lock()
		done, total := 0, len(todoTasks)
		var current any
		for _, task := range todoTasks {
			if task.Status == "done" { done++ }
			if task.Status == "in_progress" && current == nil { current = task.Title }
		}
		todoMu.Unlock()
		_ = ctx.Events().Emit("gentle-pi:todo:progress", map[string]any{"sessionId": sid, "done": done, "total": total, "current": current})
	}
	content := "Current todo list: no open tasks."
	if open > 0 { content = "Current todo list:\n" + strings.Join(lines, "\n") }
	off := false
	_ = ctx.SendMessage("gentle-todo-state", content, false, sdk.SendMessageOptions{TriggerTurn: &off})
}
