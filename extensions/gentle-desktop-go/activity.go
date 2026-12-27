package gentledesktopgo

import "sync"

// Session activity as GPUI's desktop feed reports it: what the turn is doing
// now, so the activity line, the sidebar dot and the server's session state
// (which the phone's notifications follow) see working / blocked / idle.
type sessionActivity struct {
	mu          sync.Mutex
	state       string // idle | working | waiting | blocked | error
	streaming   bool
	blocked     bool
	blockedText string
}

var activity = &sessionActivity{state: "idle"}
var lastToolName string

func (a *sessionActivity) set(state string, streaming bool) {
	a.mu.Lock()
	a.state, a.streaming = state, streaming
	a.blocked = state == "blocked" || state == "waiting"
	if state == "idle" || state == "working" {
		a.blockedText = ""
	}
	a.mu.Unlock()
}

func activityWorking() { activity.set("working", false) }
func activityStreaming() { activity.set("working", true) }
func activityBlocked(label string) {
	activity.mu.Lock()
	activity.state, activity.streaming, activity.blocked, activity.blockedText = "blocked", false, true, label
	activity.mu.Unlock()
}
func activityIdle()  { activity.set("idle", false) }
func activityError() { activity.set("error", false) }

// activitySection is the get_snapshot `activity` section.
func activitySection() map[string]any {
	activity.mu.Lock()
	defer activity.mu.Unlock()
	label := "Idle"
	switch activity.state {
	case "working":
		label = "Working"
	case "waiting":
		label = "Waiting"
	case "blocked":
		label = "Waiting"
	case "error":
		label = "Stopped"
	}
	var phaseLabels, blockedLabel any
	var phase any
	switch lastToolName {
	case "todo":
		phase, phaseLabels = "planning", "planning…"
	case "edit", "write", "apply_patch":
		phase, phaseLabels = "implementing", "implementing…"
	case "subagent_run":
		phase, phaseLabels = "checking", "checking…"
	case "read", "grep", "find", "ls", "web_access", "web_enable", "source_check", "fetch_content":
		phase, phaseLabels = "exploring", "exploring…"
	case "bash", "bash_background", "screen", "browser":
		phase, phaseLabels = "working", "working…"
	}
	if activity.blockedText != "" {
		blockedLabel = activity.blockedText
		phaseLabels = activity.blockedText
	}
	agents := 0
	if sc := subagentSidecarFor(); sc != nil {
		for _, run := range sc.Runs {
			if status, _ := sidecarRunStatus(run); status == "running" || status == "queued" {
				agents++
			}
		}
	}
	return map[string]any{
		"state": activity.state, "streaming": activity.streaming,
		"phase": phase, "phaseLabel": phaseLabels, "blockedLabel": blockedLabel,
		"agents": agents, "jobs": 0, "label": label,
	}
}
