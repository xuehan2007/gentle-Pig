package gentledesktopgo

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// childStats reads a child session's JSONL and returns the fields the Agents
// panel shows: its last model, how many assistant turns it took, how many
// tool calls it made, and the summed usage.
func childStats(path string) (model string, turns int, toolCalls int, usage map[string]any) {
	usage = map[string]any{"total": 0, "cost": 0.0}
	f, err := os.Open(path)
	if err != nil {
		return "", 0, 0, usage
	}
	defer f.Close()
	var input, output, cacheRead, cacheWrite, total int64
	var cost float64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec struct {
			Message *struct {
				Role    string          `json:"role"`
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
				Usage   *struct {
					Input      int64 `json:"input"`
					Output     int64 `json:"output"`
					CacheRead  int64 `json:"cacheRead"`
					CacheWrite int64 `json:"cacheWrite"`
					Total      int64 `json:"totalTokens"`
					Cost       *struct {
						Total float64 `json:"total"`
					} `json:"cost"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Message == nil || rec.Message.Role != "assistant" {
			continue
		}
		turns++
		if rec.Message.Model != "" {
			model = rec.Message.Model
		}
		var blocks []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(rec.Message.Content, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "toolCall" {
					toolCalls++
				}
			}
		}
		if u := rec.Message.Usage; u != nil {
			input += u.Input
			output += u.Output
			cacheRead += u.CacheRead
			cacheWrite += u.CacheWrite
			total += u.Total
			if u.Cost != nil {
				cost += u.Cost.Total
			}
		}
	}
	usage["total"] = total
	usage["cost"] = cost
	if input > 0 {
		usage["input"] = input
	}
	if output > 0 {
		usage["output"] = output
	}
	if cacheRead > 0 {
		usage["cache"] = cacheRead
	}
	return model, turns, toolCalls, usage
}

// childSessionPath finds a step's child session file: its recorded path, or
// a file named for its session id in the pinned directory or the parent's.
func childSessionPath(session, dir, id, parentDir string) string {
	if session != "" {
		if _, err := os.Stat(session); err == nil {
			return session
		}
	}
	if id == "" {
		return ""
	}
	for _, d := range []string{dir, parentDir} {
		if d == "" {
			continue
		}
		if files, _ := filepath.Glob(filepath.Join(d, "*_"+id+".jsonl")); len(files) > 0 {
			return files[len(files)-1]
		}
		if files, _ := filepath.Glob(filepath.Join(d, "*"+id+"*.jsonl")); len(files) > 0 {
			return files[len(files)-1]
		}
	}
	return ""
}

func parentSessionDir() string {
	if p := sessionFilePath(); p != "" {
		return filepath.Dir(p)
	}
	return ""
}

var _ = strings.TrimSpace
