package gentledesktopgo

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// canvas_read / canvas_edit / canvas_shot: the tools an agent opened beside a
// canvas tab gets (GENTLE_CANVAS_FILE). Each call drops a request in the
// canvas' .agent folder and waits for the open canvas to answer. A Go port of
// gentle-canvas.ts; without GENTLE_CANVAS_FILE nothing is registered.

const canvasAnswerMS = 10 * time.Second

func canvasInbox() string {
	f := os.Getenv("GENTLE_CANVAS_FILE")
	if f == "" {
		return ""
	}
	return strings.TrimSuffix(f, filepath.Ext(f)) + ".agent"
}

func registerCanvasTools(ext *sdk.Extension) {
	inbox := canvasInbox()
	if inbox == "" {
		return
	}
	ext.Tool("canvas_read", "Read the canvas (whiteboard) the user has open beside you: every shape back to front with its id, type, geometry, text and style, and `view`, the page area the user sees.",
		sdk.Schema{"type": "object", "additionalProperties": false}, func(ctx sdk.Context, params map[string]any) (any, error) {
			json, err := canvasAsk(inbox, map[string]any{"action": "read"})
			if err != nil {
				return nil, err
			}
			return sdk.ToolResult{Content: json}, nil
		})
	ext.Tool("canvas_edit", "Add, change, move, restyle, reorder or delete shapes on the canvas the user has open beside you, as one undoable step.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"ops"},
			"properties": map[string]any{
				"ops": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": true}},
			},
		}, func(ctx sdk.Context, params map[string]any) (any, error) {
			ops := params["ops"]
			if s, ok := ops.(string); ok {
				var parsed any
				if json.Unmarshal([]byte(s), &parsed) == nil {
					ops = parsed
				}
			}
			json, err := canvasAsk(inbox, map[string]any{"action": "edit", "ops": ops})
			if err != nil {
				return nil, err
			}
			return sdk.ToolResult{Content: json}, nil
		})
	ext.Tool("canvas_shot", "See part of the canvas as a picture (shapes on the page color, no grid or selection): what the user sees (default), all of it, or a page area {x, y, w, h}.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"area": map[string]any{},
			},
		}, func(ctx sdk.Context, params map[string]any) (any, error) {
			area := params["area"]
			if area == nil {
				area = "view"
			}
			text, err := canvasAsk(inbox, map[string]any{"action": "shot", "area": area})
			if err != nil {
				return nil, err
			}
			var ans map[string]any
			if json.Unmarshal([]byte(text), &ans) != nil {
				return nil, fmt.Errorf("the canvas sent no picture")
			}
			img, _ := ans["image"].(string)
			if img == "" {
				return nil, fmt.Errorf("the canvas sent no picture")
			}
			data, err := os.ReadFile(img)
			if err != nil {
				return nil, err
			}
			_ = os.Remove(img)
			return sdk.ToolResult{
				Content: fmt.Sprintf("The canvas, page area %v.", mustJSON(ans["area"])),
				Images:  []sdk.ImageContent{{Data: base64.StdEncoding.EncodeToString(data), MimeType: "image/png"}},
			}, nil
		})
}

// canvasAsk hands one request to the open canvas and waits for its answer.
func canvasAsk(inbox string, request map[string]any) (string, error) {
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		return "", err
	}
	id := fmt.Sprintf("%d-%d", time.Now().UnixMilli(), time.Now().UnixNano()%1e8)
	reqPath := filepath.Join(inbox, id+".req.json")
	resPath := filepath.Join(inbox, id+".res.json")
	tmp := filepath.Join(inbox, id+".tmp")
	payload, _ := json.Marshal(request)
	if err := os.WriteFile(tmp, payload, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, reqPath); err != nil {
		return "", err
	}
	deadline := time.Now().Add(canvasAnswerMS)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(resPath); err == nil {
			_ = os.Remove(resPath)
			var ans map[string]any
			if json.Unmarshal(raw, &ans) != nil {
				return "", fmt.Errorf("the canvas sent an unreadable answer")
			}
			if ok, has := ans["ok"].(bool); has && !ok {
				msg, _ := ans["error"].(string)
				if msg == "" {
					msg = "the canvas refused the request"
				}
				return "", fmt.Errorf("%s", msg)
			}
			return string(raw), nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	_ = os.Remove(reqPath)
	return "", fmt.Errorf("The canvas didn't answer: its tab must be open in the Gentle Shell app (a closed tab can be reopened with ⌥⌘T).")
}
