package pi_subagents

import (
	"encoding/json"
	"strings"
	"time"
)

// GPUI's Agents panel/Activity understands the legacy gentle-agents activity
// widget (schema gentle-agents.activity/v1) and the structured desktop methods.
// This bridge emits both: the widget gives immediate live rows, and the
// pi-subagents:changed event wakes gentle-desktop-go's agents_update push.

func activityStatusOf(state runState) string {
	switch state {
	case stateRunning:
		return "running"
	case stateQueued:
		return "queued"
	case stateComplete:
		return "completed"
	case stateFailed:
		return "failed"
	case statePaused, stateStopped:
		return "cancelled"
	default:
		return "queued"
	}
}

func stepLastState(r *runRecord) runState {
	if len(r.steps) == 0 {
		return stateQueued
	}
	return r.steps[len(r.steps)-1].state
}

func msMillis(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	return uint64(t.UnixMilli())
}

func shortLabel(task string) string {
	t := strings.TrimSpace(strings.Split(task, "\n")[0])
	if len([]rune(t)) > 80 {
		t = string([]rune(t)[:80])
	}
	if t == "" {
		t = "subagent task"
	}
	return t
}

func activityJSONFromRuns(runs []*runRecord, now time.Time) string {
	type taskSummary struct {
		ID             string `json:"id"`
		Agent          string `json:"agent"`
		Label          string `json:"label,omitempty"`
		Prompt         string `json:"prompt,omitempty"`
		Status         string `json:"status"`
		CreatedAt      uint64 `json:"createdAt,omitempty"`
		StartedAt      uint64 `json:"startedAt,omitempty"`
		EndedAt        uint64 `json:"endedAt,omitempty"`
		LastStep       string `json:"lastStep,omitempty"`
		LastActivityAt uint64 `json:"lastActivityAt,omitempty"`
		Turns          uint64 `json:"turns"`
		ToolCalls      uint64 `json:"toolCalls"`
		Error          string `json:"error,omitempty"`
	}
	type threadItem struct {
		Kind string `json:"kind"`
		Text string `json:"text,omitempty"`
	}
	type thread struct {
		Dropped uint64       `json:"dropped"`
		Items   []threadItem `json:"items"`
	}
	type task struct {
		Summary taskSummary `json:"summary"`
		Thread  thread      `json:"thread"`
	}
	type doc struct {
		Schema  string         `json:"schema"`
		Summary map[string]int `json:"summary"`
		Tasks   []task         `json:"tasks"`
	}
	out := doc{Schema: "gentle-agents.activity/v1", Summary: map[string]int{"running": 0, "queued": 0, "waiting": 0, "finished": 0}, Tasks: []task{}}
	for _, r := range runs {
		st := r.state()
		status := activityStatusOf(st)
		switch status {
		case "running":
			out.Summary["running"]++
		case "queued":
			out.Summary["queued"]++
		case "waiting":
			out.Summary["waiting"]++
		default:
			out.Summary["finished"]++
		}
		agent := r.name
		var lastStep string
		var errText string
		var items []threadItem
		for _, s := range r.steps {
			if agent == "" {
				agent = s.agent
			}
			if s.err != "" {
				errText = s.err
			}
			if s.output != "" {
				items = append(items, threadItem{Kind: "text", Text: s.output})
			}
		}
		if agent == "" {
			agent = "subagent"
		}
		switch status {
		case "running":
			lastStep = "running"
		case "queued":
			lastStep = "queued"
		case "completed":
			lastStep = "completed"
		case "failed":
			lastStep = "failed"
		case "cancelled":
			lastStep = "cancelled"
		}
		ended := r.endedAt
		if ended.IsZero() {
			for _, s := range r.steps {
				if s.endedAt.After(ended) {
					ended = s.endedAt
				}
			}
		}
		started := r.startedAt
		if started.IsZero() {
			for _, s := range r.steps {
				if !s.startedAt.IsZero() && (started.IsZero() || s.startedAt.Before(started)) {
					started = s.startedAt
				}
			}
		}
		lastActivity := time.Time{}
		for _, s := range r.steps {
			if s.lastActivity.After(lastActivity) {
				lastActivity = s.lastActivity
			}
		}
		if lastActivity.IsZero() {
			lastActivity = started
		}
		out.Tasks = append(out.Tasks, task{
			Summary: taskSummary{
				ID: r.id, Agent: agent, Label: shortLabel(r.task), Prompt: r.task, Status: status,
				CreatedAt: msMillis(r.startedAt), StartedAt: msMillis(started), EndedAt: msMillis(ended),
				LastStep: lastStep, LastActivityAt: msMillis(lastActivity), Turns: 0, ToolCalls: 0, Error: errText,
			},
			Thread: thread{Dropped: 0, Items: items},
		})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// controlRun applies a control event from gentle-desktop-go (cancel stop button).
func controlRun(id, op string) bool {
	r := fleet.findLive(id)
	if r == nil {
		return false
	}
	switch op {
	case "cancel", "stop":
		r.terminate(stateStopped)
		return true
	case "interrupt":
		r.terminate(statePaused)
		return true
	}
	return false
}
