package gentledesktopgo

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// browser and screen: the app's own tools. Agents drive pages in the app's
// browser and desktop apps on its screen through the app executable
// (`--browser --json <op>` and `--screen --json <op>`), which answers one JSON
// object. A Go port of gentle-pi's gentle-browser.ts and gentle-screen.ts.

const (
	genuiAppExe = `D:\Gentle Shell Gpui\app\gentle-shell-gpui.exe`
)

func appExe() string {
	if v := os.Getenv("GENTLE_SHELL_GPUI_EXE"); v != "" {
		return v
	}
	return genuiAppExe
}

var browserActions = []string{"click", "fill", "type", "press", "select", "check", "uncheck", "hover", "focus", "scroll"}
var browserOps = []string{
	"open", "tabs", "goto", "back", "forward", "reload", "state", "eval", "snapshot",
	"click", "fill", "type", "press", "select", "check", "uncheck", "hover", "focus", "scroll",
	"wait", "screenshot", "pick", "close", "release",
}

func genuiRunApp(flag string, op map[string]any, maxBuffer int) (map[string]any, error) {
	payload, _ := json.Marshal(op)
	cmd := exec.Command(appExe(), flag, "--json", string(payload))
	out, err := cmd.Output()
	text := strings.TrimSpace(string(out))
	if text != "" {
		var answer map[string]any
		if json.Unmarshal([]byte(text), &answer) == nil && answer != nil {
			return answer, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("gentle-browser gave no answer: %v", err)
	}
	return nil, fmt.Errorf("gentle-browser gave no answer")
}

func registerBrowserTool(ext *sdk.Extension) {
	ext.Tool("browser",
		"Drive a web page in the Gentle Shell app's browser, watched by the user. ops: open {url, name?, profile?, hidden?}; tabs; snapshot {tab, textOnly?, root?, nodes?} (outline with refs e12); click/hover/focus/check/uncheck {tab, target}; fill {tab, target, text}; type {tab, target?, text}; select {tab, target, text}; press {tab, text}; scroll {tab, target?, dy?}; wait {tab, target, gone?, timeout?}; goto {tab, url}; back/forward/reload/state {tab}; eval {tab, js}; screenshot {tab}; pick {tab}; release {tab}; close {tab}. target: ref e12, text/<text>, aria/[role/]<name>, xpath/<path> or CSS.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"op"},
			"properties": map[string]any{
				"op":       map[string]any{"type": "string", "enum": browserOps},
				"tab":      map[string]any{"type": "string"},
				"url":      map[string]any{"type": "string"},
				"name":     map[string]any{"type": "string"},
				"profile":  map[string]any{"type": "string"},
				"hidden":   map[string]any{"type": "boolean"},
				"target":   map[string]any{"type": "string"},
				"text":     map[string]any{"type": "string"},
				"textOnly": map[string]any{"type": "boolean"},
				"js":       map[string]any{"type": "string"},
				"dy":       map[string]any{"type": "number"},
				"gone":     map[string]any{"type": "boolean"},
				"timeout":  map[string]any{"type": "number"},
				"root":     map[string]any{"type": "string"},
				"nodes":    map[string]any{"type": "number"},
			},
		}, browserExecute)
}

func browserExecute(ctx sdk.Context, p map[string]any) (any, error) {
	opName, _ := p["op"].(string)
	op := map[string]any{}
	for k, v := range p {
		op[k] = v
	}
	op["op"] = opName
	if genuiContains(browserActions, opName) {
		op = map[string]any{"op": "act", "action": opName, "tab": p["tab"], "target": p["target"], "text": p["text"], "dy": p["dy"]}
	} else if opName == "open" {
		show := true
		if h, ok := p["hidden"].(bool); ok && h {
			show = false
		}
		op = map[string]any{"op": "open", "url": p["url"], "name": p["name"], "profile": p["profile"], "show": show}
	} else if opName == "snapshot" {
		textOnly, _ := p["textOnly"].(bool)
		op = map[string]any{"op": "snapshot", "tab": p["tab"], "root": p["root"], "nodes": p["nodes"], "text": textOnly}
	}
	delete(op, "hidden")
	answer, err := genuiRunApp("--browser", op, 32<<20)
	if err != nil {
		return nil, err
	}
	if e, ok := answer["error"]; ok && e != nil {
		b, _ := json.Marshal(e)
		return nil, fmt.Errorf("%s", string(b))
	}
	okMap, _ := answer["ok"].(map[string]any)
	if opName == "screenshot" {
		if path, ok := okMap["path"].(string); ok && path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			_ = os.Remove(path)
			return sdk.ToolResult{
				Content: fmt.Sprintf("Screenshot of %v (%v×%v)", p["tab"], okMap["width"], okMap["height"]),
				Images:  []sdk.ImageContent{{Data: base64.StdEncoding.EncodeToString(data), MimeType: "image/png"}},
			}, nil
		}
	}
	if s, ok := answer["ok"].(string); ok {
		return sdk.ToolResult{Content: s}, nil
	}
	b, _ := json.MarshalIndent(answer["ok"], "", " ")
	return sdk.ToolResult{Content: string(b)}, nil
}

var screenOps = []string{"launch", "windows", "screenshot", "click", "type", "key", "scroll", "quit"}

func registerScreenTool(ext *sdk.Extension) {
	ext.Tool("screen",
		"Launch a desktop app, look at its windows and use it. ops: launch {command:[program,...args], app?, cwd?, wait?}; windows {app?, pid?}; screenshot {window|app|pid}; click {window,x,y,button?,count?}; type {window,text,per_key?}; key {window,keys}; scroll {window,dy,x?,y?}; quit {pid}. Input only reaches apps launched here.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"op"},
			"properties": map[string]any{
				"op":         map[string]any{"type": "string", "enum": screenOps},
				"command":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"app":        map[string]any{"type": "string"},
				"cwd":        map[string]any{"type": "string"},
				"wait":       map[string]any{"type": "number"},
				"pid":        map[string]any{"type": "number"},
				"window":     map[string]any{"type": "number"},
				"x":          map[string]any{"type": "number"},
				"y":          map[string]any{"type": "number"},
				"button":     map[string]any{"type": "string", "enum": []string{"left", "right", "middle"}},
				"count":      map[string]any{"type": "number"},
				"text":       map[string]any{"type": "string"},
				"keys":       map[string]any{"type": "string"},
				"dy":         map[string]any{"type": "number"},
				"foreground": map[string]any{"type": "boolean"},
				"screenshot": map[string]any{"type": "boolean"},
				"per_key":    map[string]any{"type": "boolean"},
			},
		}, screenExecute)
}

func screenExecute(ctx sdk.Context, p map[string]any) (any, error) {
	opName, _ := p["op"].(string)
	op := map[string]any{}
	for k, v := range p {
		op[k] = v
	}
	op["op"] = opName
	answer, err := genuiRunApp("--screen", op, 8<<20)
	if err != nil {
		return nil, err
	}
	if e, ok := answer["error"]; ok && e != nil {
		b, _ := json.Marshal(e)
		return nil, fmt.Errorf("%s", string(b))
	}
	okMap, _ := answer["ok"].(map[string]any)
	// A screenshot, or an input's (screenshot: true) beside done.
	var shot map[string]any
	if opName == "screenshot" {
		shot = okMap
	} else if s, ok := okMap["screenshot"].(map[string]any); ok {
		shot = s
	}
	if shot != nil {
		if path, ok := shot["path"].(string); ok && path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				if opName == "screenshot" {
					return nil, err
				}
				answer := map[string]any{"done": true, "mode": okMap["mode"], "screenshot_error": "the screenshot could not be read: " + err.Error()}
				b, _ := json.MarshalIndent(answer, "", " ")
				return sdk.ToolResult{Content: string(b)}, nil
			}
			_ = os.Remove(path)
			what := "the screen"
			if w, ok := shot["window"]; ok && w != nil {
				what = fmt.Sprintf("window %v", w)
			}
			done := ""
			if opName != "screenshot" {
				done = fmt.Sprintf("%s done (mode %v). ", opName, okMap["mode"])
			}
			mime := "image/png"
			if m, ok := shot["mime"].(string); ok && m != "" {
				mime = m
			}
			return sdk.ToolResult{
				Content: fmt.Sprintf("%sScreenshot of %s (%v×%v; click in these pixels)", done, what, shot["width"], shot["height"]),
				Images:  []sdk.ImageContent{{Data: base64.StdEncoding.EncodeToString(data), MimeType: mime}},
			}, nil
		}
	}
	b, _ := json.MarshalIndent(okMap, "", " ")
	return sdk.ToolResult{Content: string(b)}, nil
}
