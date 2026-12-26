// websearch-pig: the websearch engine of @pi-in-go/pigpen-websearch
// (a Go port of pi-web-access) behind one small tool, `web_access`.
//
// The full port registers four tools whose combined schema costs about 1,100
// tokens of every request. This extension folds them into one:
//
//	web_access({ input: "some query" })              search
//	web_access({ input: "https://example.com/" })    fetch that page
//	web_access({ input: "{\"op\":\"search\",...}" })   explicit operation
//
// The engine is reused as-is (github.com/MichaelKinsy/pigpen/websearch), so
// search, fetch, stored content and source checks behave exactly as there.
package websearchpig

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
	ws "github.com/MichaelKinsy/pigpen/websearch"
)

// Extension is the factory PiG loads.
func Extension() *sdk.Extension {
	e := sdk.New("websearch-pig")
	host := &sdkHost{}
	rt, err := ws.NewRuntime(host)
	if err != nil || rt == nil {
		reason := "web_access: web-search.json is not readable"
		if err != nil {
			reason = "web_access: " + err.Error()
		}
		e.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
			ctx.Notify(reason, "warning")
			return nil, nil
		})
		return e
	}

	e.RegisterTool(sdk.ToolDefinition{
		Name:          "web_access",
		Label:         "Web Access",
		Description:   "Search the web or fetch a page. `input` is a query, a URL (or local PDF path), a claim (op check), or a responseId (op get). Pass a JSON object string for advanced parameters: {\"op\":\"search|check|fetch|get\", ...}. Call with {\"op\":\"help\"} (or help: true) for the full operations and fields.",
		PromptSnippet: "Search and fetch the web: one tool, input is the query or URL; op=help for details.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"input": map[string]any{"type": "string", "description": "Query, URL, local PDF path, claim, responseId, or a JSON object string with op and fields."},
				"op":    map[string]any{"type": "string", "enum": []string{"search", "check", "fetch", "get", "help"}},
				"help":  map[string]any{"type": "boolean"},
			},
		},
		Execute: func(ctx sdk.Context, params map[string]any) (any, error) {
			host.set(ctx)
			cctx, cancel := bridgeContext(ctx)
			defer cancel()
			out, err := run(rt, cctx, params, func(partial ws.ToolOutput) {})
			if err != nil {
				return nil, err
			}
			return toToolResult(out), nil
		},
	})
	return e
}

// run dispatches one web_access call onto the engine's four tools.
func run(rt *ws.Runtime, ctx context.Context, params map[string]any, update func(ws.ToolOutput)) (ws.ToolOutput, error) {
	op, _ := params["op"].(string)
	input, _ := params["input"].(string)
	help, _ := params["help"].(bool)
	op = strings.ToLower(strings.TrimSpace(op))
	input = strings.TrimSpace(input)

	// `input` may itself be a JSON object string with op and fields.
	fields := map[string]any{}
	if strings.HasPrefix(input, "{") {
		if parsed, ok := parseObject(input); ok {
			for k, v := range parsed {
				fields[k] = v
			}
			if op == "" {
				op, _ = fields["op"].(string)
				op = strings.ToLower(strings.TrimSpace(op))
			}
			if s, ok := fields["input"].(string); ok {
				input = strings.TrimSpace(s)
			} else {
				input = ""
			}
		}
	}
	for k, v := range params {
		if k == "input" || k == "op" || k == "help" {
			continue
		}
		fields[k] = v
	}
	if help || op == "help" {
		return helpOutput(rt, ctx), nil
	}
	if op == "" {
		op = infer(input, fields)
	}
	if input != "" {
		switch op {
		case "search":
			if _, ok := fields["query"]; !ok {
				fields["query"] = input
			}
		case "check":
			if _, ok := fields["claim"]; !ok {
				fields["claim"] = input
			}
		case "fetch":
			if _, has := fields["url"]; !has && input != "" {
				fields["url"] = input
			}
		case "get":
			if _, ok := fields["responseId"]; !ok {
				fields["responseId"] = input
			}
		}
	}
	switch op {
	case "search":
		spec := rt.Tool(nameOf(rt, "web_search", "web_search"))
		if spec == nil {
			return ws.ToolOutput{}, fmt.Errorf("web_access: web_search is disabled in web-search.json")
		}
		return spec.Execute(ctx, fields, update)
	case "check":
		spec := rt.Tool(nameOf(rt, "source_check", "source_check"))
		if spec == nil {
			return ws.ToolOutput{}, fmt.Errorf("web_access: source_check is disabled in web-search.json")
		}
		return spec.Execute(ctx, fields, update)
	case "fetch":
		spec := rt.Tool(nameOf(rt, "fetch_content", "fetch_content"))
		if spec == nil {
			return ws.ToolOutput{}, fmt.Errorf("web_access: fetch_content is disabled in web-search.json")
		}
		if _, ok := fields["url"]; !ok {
			if _, list := fields["urls"]; !list {
				return textOut("Error: no URL given. Pass a URL as input, or urls: [...]."), nil
			}
		}
		return spec.Execute(ctx, fields, update)
	case "get":
		if _, ok := fields["responseId"]; !ok {
			return textOut("Error: get needs a responseId (from a previous search or fetch)."), nil
		}
		spec := rt.Tool(nameOf(rt, "get_search_content", "get_search_content"))
		if spec == nil {
			return ws.ToolOutput{}, fmt.Errorf("web_access: get_search_content is disabled in web-search.json")
		}
		return spec.Execute(ctx, fields, update)
	default:
		return textOut("Error: could not tell what to do. Pass op: search|check|fetch|get, or help: true."), nil
	}
}

func nameOf(rt *ws.Runtime, want, fallback string) string {
	if rt.Tool(want) != nil {
		return want
	}
	return fallback
}

// infer picks the operation from the input alone.
func infer(input string, fields map[string]any) string {
	if _, ok := fields["responseId"]; ok {
		return "get"
	}
	if _, ok := fields["url"]; ok {
		return "fetch"
	}
	if _, ok := fields["claim"]; ok {
		return "check"
	}
	if _, ok := fields["query"]; ok {
		return "search"
	}
	if _, ok := fields["queries"]; ok {
		return "search"
	}
	lower := strings.ToLower(input)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		return "fetch"
	case strings.HasPrefix(lower, "file://"):
		return "fetch"
	case strings.HasSuffix(lower, ".pdf") || strings.HasPrefix(lower, "/") || (len(input) > 2 && input[1] == ':'):
		return "fetch"
	}
	return "search"
}

func parseObject(text string) (map[string]any, bool) {
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, false
	}
	return out, true
}

// helpOutput lists the operations without costing any context until asked.
func helpOutput(rt *ws.Runtime, _ context.Context) ws.ToolOutput {
	var b strings.Builder
	b.WriteString("web_access — one tool for the web.\n\n")
	b.WriteString("Arguments:\n")
	b.WriteString("  input  (string)  a query, a URL or local PDF path, a claim, a responseId, or a JSON object string.\n")
	b.WriteString("  op     (string)  search | check | fetch | get | help (inferred from input when omitted).\n")
	b.WriteString("  help   (boolean) show this help.\n\n")
	b.WriteString("Operations:\n")
	b.WriteString("  search\n")
	b.WriteString("    input: a query. JSON extras: queries (2-4 varied angles), numResults (1-20),\n")
	b.WriteString("    includeContent, recencyFilter (day|week|month|year), domainFilter, provider, workflow.\n")
	b.WriteString("    Returns sources and a responseId for later content.\n    Providers include tavily/exa/brave/perplexity/kagi/searxng/bocha/jina/linkup/keenable/firecrawl/gemini/anysearch.\n")
	b.WriteString("  fetch\n")
	b.WriteString("    input: http(s) URL or a local PDF path(s). JSON extras: urls, mode\n")
	b.WriteString("    (readable|raw), prompt, frames, timestamp, proxy.\n    Specialized: local PDFs and PDF URLs (local text, Gemini fallback), GitHub repos (local git clone + README/files, or REST for issue/PR), YouTube videos (captions), Bilibili/Douyin/Vimeo via yt-dlp if installed, RSS/Atom/RSSHub feeds -> Markdown.\n    Custom fetch providers: add customFetchProviders in web-search.json and put \"custom:<name>\" in fetchRouting.providers.\n")
	b.WriteString("  get\n")
	b.WriteString("    input: responseId from a search or fetch. JSON extras: query, queryIndex, url,\n")
	b.WriteString("    urlIndex, offset, limit, findText, findMode (exact|case-insensitive|fuzzy).\n")
	b.WriteString("  check\n")
	b.WriteString("    input: a claim to gather sources for. JSON extras: queries, numResults,\n")
	b.WriteString("    fetchContent, recencyFilter, domainFilter, provider.\n\n")
	b.WriteString("Examples:\n")
	b.WriteString("  web_access({ input: \"React 19 release notes\" })\n")
	b.WriteString("  web_access({ input: \"https://example.com/guide\" })\n")
	b.WriteString("  web_access({ op: \"get\", input: \"my1abc...\", findText: \"install\" })\n")
	b.WriteString("  web_access({ input: \"{\\\"op\\\":\\\"search\\\",\\\"queries\\\":[\\\"a\\\",\\\"b\\\"]}\" })\n")
	_ = rt
	return textOut(b.String())
}

func textOut(text string) ws.ToolOutput {
	return ws.ToolOutput{Content: []ws.ContentBlock{{Type: "text", Text: text}}, Details: map[string]any{}}
}

func toToolResult(o ws.ToolOutput) sdk.ToolResult {
	var texts []string
	var images []sdk.ImageContent
	for _, b := range o.Content {
		switch b.Type {
		case "text":
			texts = append(texts, b.Text)
		case "image":
			images = append(images, sdk.ImageContent{Data: b.Data, MimeType: b.MimeType})
		}
	}
	res := sdk.ToolResult{Content: strings.Join(texts, "\n\n"), Images: images, IsError: o.IsError}
	if o.Details != nil {
		res.Details = o.Details
	}
	return res
}

func bridgeContext(ctx sdk.Context) (context.Context, context.CancelFunc) {
	c, cancel := context.WithCancel(context.Background())
	done := ctx.Done()
	if done == nil {
		return c, cancel
	}
	go func() {
		select {
		case <-done:
			cancel()
		case <-c.Done():
		}
	}()
	return c, cancel
}

type sdkHost struct {
	mu   sync.Mutex
	ctx  sdk.Context
	have bool
}

func (h *sdkHost) set(ctx sdk.Context) {
	h.mu.Lock()
	h.ctx, h.have = ctx, true
	h.mu.Unlock()
}

func (h *sdkHost) get() (sdk.Context, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ctx, h.have
}

func (h *sdkHost) AppendEntry(customType string, data any) {
	if ctx, ok := h.get(); ok {
		_ = ctx.AppendEntry(customType, data)
	}
}

func (h *sdkHost) SendMessage(customType, content string, triggerTurn bool) {
	if ctx, ok := h.get(); ok {
		_ = ctx.SendMessage(customType, content, true, sdk.SendMessageOptions{TriggerTurn: &triggerTurn})
	}
}

func (h *sdkHost) AllToolNames() []string {
	ctx, ok := h.get()
	if !ok {
		return nil
	}
	tools, err := ctx.GetAllTools()
	if err != nil {
		return nil
	}
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	return names
}

func (h *sdkHost) ActiveToolNames() []string {
	ctx, ok := h.get()
	if !ok {
		return nil
	}
	names, _ := ctx.GetActiveTools()
	return names
}

func (h *sdkHost) SetActiveTools(names []string) error {
	if ctx, ok := h.get(); ok {
		ctx.SetActiveTools(names)
	}
	return nil
}

func (h *sdkHost) HasUI() bool {
	ctx, ok := h.get()
	return !ok || ctx.HasUI()
}
