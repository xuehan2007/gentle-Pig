package gentledesktopgo

import (
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// gentle_guide: the guided tour of Gentle Shell, one step per turn. A Go port
// of gentle-pi's gentle-guide.ts (the headless branch the agent drives; the
// TUI popover does not apply to the PiG backend).

const guideToolName = "gentle_guide"

type guideStep struct {
	ID    string
	Title string
	Text  string
}

var guideSteps = []guideStep{
	{"welcome", "Welcome to Gentle Shell", "Gentle Shell is your coding workspace: a chat with coding agents, files, terminal, and git in one window."},
	{"prompt", "The prompt", "Type what you want done in the box at the bottom. Use @ to reference files and / for commands."},
	{"palette", "Command palette", "Press the command palette shortcut to search every command, workspace, tab, file and branch."},
	{"keymaps", "Keymaps", "Shortcuts can be changed in Configuration."},
	{"models", "Models and profiles", "Pick the model and effort in the composer; profiles route several agents at once."},
	{"agents", "Subagents", "Agents can delegate work to subagents; their status is in the sidebar."},
	{"todos", "Task list", "The agent keeps a task list; it shows above the composer."},
	{"jobs", "Background jobs", "Long-running commands run as background jobs with output tails."},
	{"changes", "Changes", "Uncommitted changes are listed with diffs; you can review before committing."},
	{"design", "Design canvas", "Design HTML artboards with any model and open them on the local canvas."},
	{"voice", "Voice", "Dictate into the composer with the microphone."},
	{"music", "Music", "Play generated music with gentle-stream."},
	{"customize", "Customize", "Configuration holds appearance, permissions, notifications and more."},
	{"permissions", "Permissions", "Choose how the agent asks before acting: normal, auto, yolo, super-yolo."},
	{"memory", "Memory", "The agent can search and recall project memory."},
	{"usage", "Usage", "See subscription usage and local usage stats."},
	{"diagnostics", "Diagnostics", "Run the doctor to check the installation."},
	{"end", "That's the tour", "That's the guided tour of Gentle Shell. Ask anything to go deeper."},
}

type guideSession struct {
	index int
	live  bool
}

var guide = guideSession{}

func guideStepText(i int) string {
	s := guideSteps[i]
	return s.Title + "\n" + s.Text
}

func guideStepIndex(id string) int {
	for i, s := range guideSteps {
		if s.ID == id {
			return i
		}
	}
	return -1
}

func registerGuideTool(ext *sdk.Extension) {
	ext.Tool(guideToolName, "Show the Gentle Shell guided tour, one step at a time.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"action"},
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"start", "next", "previous", "show", "end"}},
				"step":   map[string]any{"type": "string"},
			},
		}, func(ctx sdk.Context, params map[string]any) (any, error) {
			action, _ := params["action"].(string)
			switch action {
			case "start":
				guide = guideSession{index: 0, live: true}
				titles := make([]string, 0, len(guideSteps))
				for _, s := range guideSteps {
					titles = append(titles, s.Title)
				}
				return sdk.ToolResult{Content: guideStepText(0) + "\nTour steps: " + strings.Join(titles, ", "), Details: map[string]any{}}, nil
			case "end":
				guide.live = false
				return sdk.ToolResult{Content: "Tour ended.", Details: map[string]any{}}, nil
			}
			if !guide.live {
				return sdk.ToolResult{Content: "No tour is running. Call " + guideToolName + " with action \"start\".", Details: map[string]any{}}, nil
			}
			switch action {
			case "show":
				step, _ := params["step"].(string)
				i := guideStepIndex(step)
				if i < 0 {
					ids := make([]string, 0, len(guideSteps))
					for _, s := range guideSteps {
						ids = append(ids, s.ID)
					}
					return sdk.ToolResult{Content: "Unknown step \"" + step + "\". Steps: " + strings.Join(ids, ", "), Details: map[string]any{}}, nil
				}
				guide.index = i
			case "next":
				if guide.index >= len(guideSteps)-1 {
					return sdk.ToolResult{Content: "This was the last step. Call " + guideToolName + " with action \"end\".", Details: map[string]any{}}, nil
				}
				guide.index++
			case "previous":
				if guide.index <= 0 {
					return sdk.ToolResult{Content: "This is the first step.\n" + guideStepText(guide.index), Details: map[string]any{}}, nil
				}
				guide.index--
			}
			return sdk.ToolResult{Content: guideStepText(guide.index), Details: map[string]any{}}, nil
		})
}
