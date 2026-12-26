package gentledesktopgo

import (
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// readAgentFrontmatter extracts the fields GPUI's agent-definition lists show
// from an agent Markdown file's YAML frontmatter.
func readAgentFrontmatter(path string) map[string]any {
	out := map[string]any{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return out
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return out
	}
	block := rest[:end]
	var tools []string
	inTools := false
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && inTools {
			tools = append(tools, strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), `"'`))
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		inTools = false
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		switch key {
		case "description":
			if val != "" {
				out["description"] = val
			}
		case "model":
			if val != "" && val != "inherit" {
				out["model"] = val
			}
		case "thinking":
			if val != "" {
				if val == "off" || val == "false" {
					out["thinking"] = false
				} else {
					out["thinking"] = val
				}
			}
		case "mode":
			if val != "" {
				out["mode"] = val
			}
		case "tools":
			inTools = true
			if val != "" {
				val = strings.Trim(val, "[]")
				for _, t := range strings.Split(val, ",") {
					if t = strings.Trim(strings.TrimSpace(t), `"'`); t != "" {
						tools = append(tools, t)
					}
				}
				inTools = false
			}
		}
	}
	if len(tools) > 0 {
		out["tools"] = tools
	}
	return out
}

// gitNumstat returns per-path added/deleted line counts against HEAD.
func gitNumstat(cwd string) map[string][2]int {
	out := map[string][2]int{}
	cmd := exec.Command("git", "-C", cwd, "diff", "--numstat", "HEAD")
	data, err := cmd.Output()
	if err != nil {
		// No HEAD (unborn branch): diff the working tree against the index.
		cmd = exec.Command("git", "-C", cwd, "diff", "--numstat")
		data, _ = cmd.Output()
	}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		add, _ := strconv.Atoi(parts[0])
		del, _ := strconv.Atoi(parts[1])
		out[parts[2]] = [2]int{add, del}
	}
	return out
}

// unwrapEventData converts a ctx.Events value into a string map.
func eventDataMap(data any) map[string]any {
	if m, ok := data.(map[string]any); ok {
		return m
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}
