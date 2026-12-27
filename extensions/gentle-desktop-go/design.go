package gentledesktopgo

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// gentle_design / gentle_design_comments: the design canvas tools, a Go port of
// gentle-pi's gentle-design.ts + design-comments.ts + design-handoffs.ts +
// design-canvas-server.ts. The canvas server here is a static file server over
// design/ (the TS inspector overlay is not ported); comments and handoffs use
// the same design/<slug>/comments.json and handoffs.json formats so both
// implementations can share a project.

const (
	designToolName          = "gentle_design"
	designCommentsToolName  = "gentle_design_comments"
	designManifestFile      = "design.json"
	designCommentsFile      = "comments.json"
	designHandoffsFile      = "handoffs.json"
	designNoteLimit         = 500
	designHandoffNoteLimit  = 1000
	designPreviewURLLimit   = 2048
	designArtboardSideLimit = 4096
	designManifestBytes     = 1024 * 1024
	designSlugRe            = `^[a-z0-9][a-z0-9-]*$`
	designFeaturePathRe     = `^odd/tasks/[A-Za-z0-9][A-Za-z0-9._-]*\.md$`
)

var (
	designSlugPattern    = regexp.MustCompile(designSlugRe)
	designFeaturePattern = regexp.MustCompile(designFeaturePathRe)
)

// designCanvas holds the running canvas server (one per session).
var designCanvas = struct {
	sync.Mutex
	srv  *http.Server
	url  string
	slug string
}{}

type designArtboard struct {
	File     string `json:"file"`
	Title    string `json:"title"`
	Tradeoff string `json:"tradeoff,omitempty"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

type designManifest struct {
	Slug      string           `json:"slug"`
	Title     string           `json:"title"`
	Brief     string           `json:"brief,omitempty"`
	Artboards []designArtboard `json:"artboards"`
	Feature   string           `json:"feature,omitempty"`
}

type designComment struct {
	ID         string `json:"id"`
	File       string `json:"file"`
	Selector   string `json:"selector,omitempty"`
	Excerpt    string `json:"excerpt,omitempty"`
	Comment    string `json:"comment"`
	CreatedAt  string `json:"createdAt"`
	Status     string `json:"status"`
	SentAt     any    `json:"sentAt"`
	ResolvedAt any    `json:"resolvedAt"`
	Resolution string `json:"resolution,omitempty"`
}

type designCommentsDoc struct {
	Version  int             `json:"version"`
	Comments []designComment `json:"comments"`
}

type designHandoff struct {
	Status        string  `json:"status"`
	Queued        bool    `json:"queued"`
	SentAt        string  `json:"sentAt"`
	StartedAt     *string `json:"startedAt"`
	ImplementedAt *string `json:"implementedAt"`
	Feature       string  `json:"feature,omitempty"`
	Note          string  `json:"note,omitempty"`
	PreviewURL    string  `json:"previewUrl,omitempty"`
}

type designHandoffsDoc struct {
	Version  int                       `json:"version"`
	Chosen   *string                   `json:"chosen"`
	Handoffs map[string]designHandoff  `json:"handoffs"`
}

func designRoot(cwd string) string { return filepath.Join(cwd, "design") }

func designManifestPath(root, slug string) (string, error) {
	if !designSlugPattern.MatchString(slug) {
		return "", fmt.Errorf("invalid design slug %q", slug)
	}
	dir := filepath.Join(root, slug)
	realRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	realDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(realDir+string(os.PathSeparator), realRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("design %q escapes design/", slug)
	}
	return filepath.Join(realDir, designManifestFile), nil
}

func readDesignManifest(root, slug string) (designManifest, error) {
	path, err := designManifestPath(root, slug)
	if err != nil {
		return designManifest{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return designManifest{}, fmt.Errorf("No design %q in design/.", slug)
		}
		return designManifest{}, err
	}
	if info.Size() > designManifestBytes {
		return designManifest{}, fmt.Errorf("design/%s/design.json is too large", slug)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return designManifest{}, err
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return designManifest{}, fmt.Errorf("design/%s/design.json is invalid: design.json is not valid JSON", slug)
	}
	title := slug
	if t, ok := v["title"].(string); ok && strings.TrimSpace(t) != "" {
		title = strings.TrimSpace(t)
	}
	manifest := designManifest{Slug: slug, Title: title}
	if b, ok := v["brief"].(string); ok {
		manifest.Brief = strings.TrimSpace(b)
	}
	boards, ok := v["artboards"].([]any)
	if !ok {
		return designManifest{}, fmt.Errorf("design/%s/design.json is invalid: artboards must be an array", slug)
	}
	for i, b := range boards {
		bm, ok := b.(map[string]any)
		if !ok {
			return designManifest{}, fmt.Errorf("design/%s/design.json is invalid: artboards[%d] must be an object", slug, i)
		}
		file, _ := bm["file"].(string)
		if file == "" || strings.Contains(file, "..") || strings.HasPrefix(file, "/") || !strings.HasSuffix(strings.ToLower(file), ".html") {
			return designManifest{}, fmt.Errorf("design/%s/design.json is invalid: artboards[%d].file must be a relative .html path inside the design", slug, i)
		}
		ab := designArtboard{File: file, Title: file}
		if t, ok := bm["title"].(string); ok && strings.TrimSpace(t) != "" {
			ab.Title = strings.TrimSpace(t)
		}
		if t, ok := bm["tradeoff"].(string); ok {
			ab.Tradeoff = strings.TrimSpace(t)
		}
		ab.Width = intOf(bm["width"])
		ab.Height = intOf(bm["height"])
		manifest.Artboards = append(manifest.Artboards, ab)
	}
	if f, ok := v["feature"].(string); ok && designFeaturePattern.MatchString(f) {
		manifest.Feature = f
	}
	return manifest, nil
}

func intOf(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return 0
}

func listDesignSlugs(cwd string) []string {
	root := designRoot(cwd)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	type item struct {
		slug string
		mod  time.Time
	}
	var items []item
	for _, e := range entries {
		if !e.IsDir() || !designSlugPattern.MatchString(e.Name()) {
			continue
		}
		p := filepath.Join(root, e.Name(), designManifestFile)
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		items = append(items, item{e.Name(), info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].mod.Equal(items[j].mod) {
			return items[i].mod.After(items[j].mod)
		}
		return items[i].slug < items[j].slug
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.slug
	}
	return out
}

// designSources lists the project's design sources (tailwind config, token
// files, theme stylesheets), sorted, for the list action.
func designSources(cwd string) []string {
	skip := map[string]bool{"node_modules": true, "dist": true, "build": true, "out": true, "coverage": true, ".git": true}
	tailwind := regexp.MustCompile(`^tailwind\.config\.(?:js|cjs|mjs|ts)$`)
	token := regexp.MustCompile(`(?i)^(?:.*[.\-_])?tokens(?:[.\-_].*)?\.(?:json|js|ts|css)$`)
	test := regexp.MustCompile(`(?i)\.(?:test|spec)\.[^.]+$`)
	theme := regexp.MustCompile(`^theme\.(?:js|ts)$`)
	var found []string
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		if depth > 6 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") || skip[name] {
				continue
			}
			if e.IsDir() {
				if rel == "" && name == "design" {
					continue
				}
				next := name
				if rel != "" {
					next = rel + "/" + name
				}
				walk(filepath.Join(dir, name), next, depth+1)
				continue
			}
			path := filepath.Join(dir, name)
			relPath := name
			if rel != "" {
				relPath = rel + "/" + name
			}
			isSrc := false
			if tailwind.MatchString(name) || (token.MatchString(name) && !test.MatchString(name)) {
				isSrc = true
			} else if strings.HasSuffix(strings.ToLower(name), ".css") || strings.HasSuffix(strings.ToLower(name), ".scss") || strings.HasSuffix(strings.ToLower(name), ".pcss") {
				if raw, err := os.ReadFile(path); err == nil {
					css := string(raw)
					if strings.Contains(css, "@theme") || regexp.MustCompile(`(?::root|\[data-theme[^\]]*\])\s*\{[^}]*--[\w-]+\s*:`).MatchString(css) {
						isSrc = true
					}
				}
			} else if theme.MatchString(name) {
				if raw, err := os.ReadFile(path); err == nil {
					s := string(raw)
					if (strings.Contains(s, "export") || strings.Contains(s, "module.exports")) && regexp.MustCompile(`(?i)\bcolou?rs\s*[:=]`).MatchString(s) {
						isSrc = true
					}
				}
			}
			if isSrc {
				found = append(found, relPath)
			}
		}
	}
	walk(cwd, "", 0)
	sort.Strings(found)
	return found
}

func designCommentDocPath(root, slug string) (string, error) {
	if !designSlugPattern.MatchString(slug) {
		return "", fmt.Errorf("invalid design slug %q", slug)
	}
	dir := filepath.Join(root, slug)
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("No design %q in design/.", slug)
		}
		return "", err
	}
	return filepath.Join(dir, designCommentsFile), nil
}

func readDesignComments(root, slug string) (designCommentsDoc, error) {
	path, err := designCommentDocPath(root, slug)
	if err != nil {
		return designCommentsDoc{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return designCommentsDoc{Version: 1}, nil
		}
		return designCommentsDoc{}, err
	}
	var doc designCommentsDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return designCommentsDoc{}, fmt.Errorf("comments.json is not valid JSON")
	}
	if doc.Version != 1 {
		return designCommentsDoc{}, fmt.Errorf("comments.json version must be 1")
	}
	return doc, nil
}

func writeDesignComments(root, slug string, doc designCommentsDoc) error {
	path, err := designCommentDocPath(root, slug)
	if err != nil {
		return err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func designNoteProblem(value string) string {
	if len([]rune(value)) > designNoteLimit {
		return fmt.Sprintf("note must have at most %d characters", designNoteLimit)
	}
	return ""
}

func normalizeDesignNote(value string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n"))
}

func readDesignHandoffs(root, slug string) (designHandoffsDoc, error) {
	if !designSlugPattern.MatchString(slug) {
		return designHandoffsDoc{}, fmt.Errorf("invalid design slug %q", slug)
	}
	dir := filepath.Join(root, slug)
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return designHandoffsDoc{}, fmt.Errorf("No design %q in design/.", slug)
		}
		return designHandoffsDoc{}, err
	}
	path := filepath.Join(dir, designHandoffsFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return designHandoffsDoc{Version: 1, Handoffs: map[string]designHandoff{}}, nil
		}
		return designHandoffsDoc{}, err
	}
	var doc designHandoffsDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return designHandoffsDoc{}, fmt.Errorf("handoffs.json is not valid JSON")
	}
	if doc.Version != 1 {
		return designHandoffsDoc{}, fmt.Errorf("handoffs.json version must be 1")
	}
	if doc.Handoffs == nil {
		doc.Handoffs = map[string]designHandoff{}
	}
	return doc, nil
}

func writeDesignHandoffs(root, slug string, doc designHandoffsDoc) error {
	dir := filepath.Join(root, slug)
	path := filepath.Join(dir, designHandoffsFile)
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func previewURLProblem(value string) string {
	if value == "" {
		return "previewUrl must be a non-empty string"
	}
	if len(value) > designPreviewURLLimit {
		return fmt.Sprintf("previewUrl must have at most %d characters", designPreviewURLLimit)
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return "previewUrl must not contain whitespace or control characters"
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return "previewUrl must be an absolute URL"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "previewUrl must use http or https"
	}
	if u.User != nil {
		return "previewUrl must not carry credentials"
	}
	host := u.Hostname()
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return "previewUrl must point at localhost, 127.0.0.1 or [::1]"
	}
	return ""
}

// startDesignCanvas serves design/ statically on a loopback port and returns
// the URL. The TS canvas adds an inspector overlay; this server keeps the
// basic open/stop contract and the same loopback-only rule.
func startDesignCanvas(cwd, slug string) (string, error) {
	root := designRoot(cwd)
	if _, err := os.Stat(root); err != nil {
		return "", fmt.Errorf("no design/ folder in %s", cwd)
	}
	designCanvas.Lock()
	defer designCanvas.Unlock()
	if designCanvas.srv != nil {
		designCanvas.slug = slug
		return designCanvas.url, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(root)))
	srv := &http.Server{Handler: mux}
	url := "http://" + ln.Addr().String() + "/"
	designCanvas.srv = srv
	designCanvas.url = url
	designCanvas.slug = slug
	go func() { _ = srv.Serve(ln) }()
	return url, nil
}

func stopDesignCanvas() bool {
	designCanvas.Lock()
	defer designCanvas.Unlock()
	if designCanvas.srv == nil {
		return false
	}
	_ = designCanvas.srv.Close()
	designCanvas.srv = nil
	designCanvas.url = ""
	designCanvas.slug = ""
	return true
}

func designCanvasURL() string {
	designCanvas.Lock()
	defer designCanvas.Unlock()
	return designCanvas.url
}

func designImplementMessage(cwd, slug string, artboard designArtboard, feature string, systemTokens bool) string {
	path := fmt.Sprintf("design/%s/%s", slug, artboard.File)
	lines := []string{
		fmt.Sprintf("Implement the design %s in the project's real stack.", path),
		"",
		"Steps:",
		"1. Read the artboard HTML and its design tokens" + map[bool]string{true: " (design/system.md)", false: " (design/system.md if present)"}[systemTokens] + ".",
		"2. Build it with the project's existing components and styles; do not add a new framework.",
		"3. Keep the design files untouched; they are the reference.",
		fmt.Sprintf("Report progress with the %s tool: action \"handoff\", target \"%s/%s\", status \"in_progress\" when you start; status \"implemented\" when it is done, with previewUrl set to the running app's loopback URL (localhost, 127.0.0.1 or [::1]) when one is running, so the canvas can compare it with the artboard.", designToolName, slug, artboard.File),
	}
	if feature != "" {
		lines = append(lines, fmt.Sprintf("This design belongs to an ODD feature: track this implementation in %s (add or reopen its task there and log this handoff).", feature))
	}
	lines = append(lines, "This handoff itself commits nothing.")
	return strings.Join(lines, "\n")
}

func resolveDesignTarget(cwd, target, verb string) (string, designArtboard, error) {
	root := designRoot(cwd)
	parts := strings.SplitN(strings.TrimSpace(target), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", designArtboard{}, fmt.Errorf("target must be <slug>/<artboard>, such as login/01-split.html")
	}
	slug, file := parts[0], parts[1]
	manifest, err := readDesignManifest(root, slug)
	if err != nil {
		return "", designArtboard{}, err
	}
	for _, ab := range manifest.Artboards {
		if ab.File == file {
			return slug, ab, nil
		}
	}
	return "", designArtboard{}, fmt.Errorf("design/%s has no artboard %q; artboards: %s", slug, file, strings.Join(artboardFiles(manifest), ", "))
}

func artboardFiles(m designManifest) []string {
	out := make([]string, 0, len(m.Artboards))
	for _, ab := range m.Artboards {
		out = append(out, ab.File)
	}
	return out
}

func registerDesignTools(ext *sdk.Extension) {
	ext.Tool(designCommentsToolName, "List open canvas comments (design/<slug>/comments.json) or mark resolved with a one-line note shown on the canvas.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"action"},
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"list", "resolve"}},
				"slug":   map[string]any{"type": "string"},
				"file":   map[string]any{"type": "string"},
				"ids":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 500},
				"note":   map[string]any{"type": "string", "maxLength": designNoteLimit},
			},
		}, func(ctx sdk.Context, params map[string]any) (any, error) {
			cwd := ctx.Cwd()
			root := designRoot(cwd)
			action, _ := params["action"].(string)
			if action == "resolve" {
				slug, _ := params["slug"].(string)
				if slug == "" {
					return nil, fmt.Errorf("resolve needs the design slug.")
				}
				var ids []string
				if raw, ok := params["ids"].([]any); ok {
					for _, v := range raw {
						if s, ok := v.(string); ok {
							ids = append(ids, s)
						}
					}
				}
				if len(ids) == 0 {
					return nil, fmt.Errorf("resolve needs at least one comment id in ids.")
				}
				var note string
				hasNote := false
				if n, ok := params["note"].(string); ok {
					hasNote = true
					if p := designNoteProblem(n); p != "" {
						return nil, fmt.Errorf("%s", p)
					}
					note = normalizeDesignNote(n)
				}
				doc, err := readDesignComments(root, slug)
				if err != nil {
					return nil, fmt.Errorf("design/%s/comments.json cannot be read: %v. Fix the file by hand; it is never overwritten.", slug, err)
				}
				wanted := map[string]bool{}
				for _, id := range ids {
					wanted[id] = true
				}
				var resolved []string
				now := nowISO()
				for i := range doc.Comments {
					c := &doc.Comments[i]
					if !wanted[c.ID] {
						continue
					}
					if c.Status != "resolved" {
						c.Status = "resolved"
						c.ResolvedAt = now
					}
					if hasNote {
						c.Resolution = note
					}
					resolved = append(resolved, c.ID)
				}
				if err := writeDesignComments(root, slug, doc); err != nil {
					return nil, fmt.Errorf("design/%s/comments.json cannot be written: %v", slug, err)
				}
				found := map[string]bool{}
				for _, id := range resolved {
					found[id] = true
				}
				var unknown []string
				for _, id := range ids {
					if !found[id] {
						unknown = append(unknown, id)
					}
				}
				lines := []string{fmt.Sprintf("Resolved %d comment%s in design/%s%s.", len(resolved), pluralS(len(resolved)), slug, map[bool]string{true: ": " + strings.Join(resolved, ", "), false: ""}[len(resolved) > 0])}
				if len(unknown) > 0 {
					lines = append(lines, "Unknown ids: "+strings.Join(unknown, ", ")+".")
				}
				return sdk.ToolResult{Content: strings.Join(lines, "\n"), Details: map[string]any{"slug": slug, "resolved": resolved, "unknown": unknown}}, nil
			}
			// list
			slug, _ := params["slug"].(string)
			file, _ := params["file"].(string)
			var slugs []string
			if slug != "" {
				slugs = []string{slug}
			} else {
				slugs = listDesignSlugs(cwd)
			}
			var found []designComment
			var problems []string
			for _, s := range slugs {
				doc, err := readDesignComments(root, s)
				if err != nil {
					if slug != "" {
						return nil, fmt.Errorf("design/%s/comments.json cannot be read: %v. Fix the file by hand; it is never overwritten.", s, err)
					}
					problems = append(problems, fmt.Sprintf("design/%s/comments.json: %v", s, err))
					continue
				}
				for _, c := range doc.Comments {
					if c.Status != "open" {
						continue
					}
					if file != "" && c.File != file {
						continue
					}
					found = append(found, c)
				}
			}
			scope := "design/"
			if slug != "" {
				scope = "design/" + slug
				if file != "" {
					scope += "/" + file
				}
			}
			var lines []string
			if len(found) == 0 {
				lines = append(lines, fmt.Sprintf("No open comments in %s.", scope))
			} else {
				lines = append(lines, fmt.Sprintf("Open design comments in %s (%d):", scope, len(found)))
				for _, c := range found {
					lines = append(lines, fmt.Sprintf("- %s %s: %s", c.ID, c.File, c.Comment))
				}
				lines = append(lines, "", fmt.Sprintf("After applying a comment, resolve it with %s (action \"resolve\", slug, ids, note); the note is one line on what you changed, shown next to the comment.", designCommentsToolName))
			}
			if len(problems) > 0 {
				lines = append(lines, "", "Unreadable comment files:")
				for _, p := range problems {
					lines = append(lines, "- "+p)
				}
			}
			return sdk.ToolResult{Content: strings.Join(lines, "\n"), Details: map[string]any{"comments": found}}, nil
		})

	ext.Tool(designToolName, "Drive the gentle-design canvas. list (call first): design sources, design/system.md stale state, designs/artboards, canvas URL. open (slug?, default latest) or refresh; stop; implement (target <slug>/<artboard>): returns handoff instructions + records chosen artboard; handoff (status in_progress|implemented, previewUrl?, part?): progress on artboard or one part only. Briefs/design-system sync follow the gentle-design skill.",
		sdk.Schema{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"action"},
			"properties": map[string]any{
				"action":     map[string]any{"type": "string", "enum": []string{"list", "open", "stop", "implement", "handoff"}},
				"slug":       map[string]any{"type": "string"},
				"target":     map[string]any{"type": "string"},
				"status":     map[string]any{"type": "string", "enum": []string{"in_progress", "implemented"}},
				"note":       map[string]any{"type": "string", "maxLength": designHandoffNoteLimit},
				"previewUrl": map[string]any{"type": "string", "maxLength": designPreviewURLLimit},
				"part":       map[string]any{"type": "string", "maxLength": 32},
			},
		}, func(ctx sdk.Context, params map[string]any) (any, error) {
			cwd := ctx.Cwd()
			root := designRoot(cwd)
			action, _ := params["action"].(string)
			switch action {
			case "stop":
				stopped := stopDesignCanvas()
				emitDesignCanvas(ctx, "stop")
				msg := "No design canvas is running."
				if stopped {
					msg = "Design canvas stopped."
				}
				return sdk.ToolResult{Content: msg, Details: map[string]any{"stopped": stopped}}, nil
			case "refresh":
				fallthrough
			case "open":
				slug, _ := params["slug"].(string)
				if slug == "" {
					slugs := listDesignSlugs(cwd)
					if len(slugs) > 0 {
						slug = slugs[0]
					}
				}
				u, err := startDesignCanvas(cwd, slug)
				if err != nil {
					return nil, err
				}
				emitDesignCanvas(ctx, action)
				return sdk.ToolResult{Content: "Design canvas running at " + u, Details: map[string]any{"url": u, "opened": true}}, nil
			case "handoff":
				status, _ := params["status"].(string)
				if status != "in_progress" && status != "implemented" {
					return nil, fmt.Errorf("handoff needs status \"in_progress\" or \"implemented\".")
				}
				target, _ := params["target"].(string)
				slug, artboard, err := resolveDesignTarget(cwd, target, "report on")
				if err != nil {
					return nil, err
				}
				note, _ := params["note"].(string)
				if len([]rune(note)) > designHandoffNoteLimit {
					return nil, fmt.Errorf("note must have at most %d characters", designHandoffNoteLimit)
				}
				preview, _ := params["previewUrl"].(string)
				if preview != "" {
					if p := previewURLProblem(preview); p != "" {
						return nil, fmt.Errorf("%s", p)
					}
				}
				doc, err := readDesignHandoffs(root, slug)
				if err != nil {
					return nil, fmt.Errorf("design/%s/handoffs.json cannot be read: %v. Fix the file by hand; it is never overwritten.", slug, err)
				}
				entry, ok := doc.Handoffs[artboard.File]
				if !ok {
					return nil, fmt.Errorf("design/%s/%s has no handoff yet; call %s with action \"implement\" first.", slug, artboard.File, designToolName)
				}
				now := nowISO()
				entry.Status = status
				if status == "in_progress" && entry.StartedAt == nil {
					entry.StartedAt = &now
				}
				if status == "implemented" {
					entry.ImplementedAt = &now
				}
				entry.Note = normalizeDesignNote(note)
				entry.PreviewURL = preview
				doc.Handoffs[artboard.File] = entry
				if err := writeDesignHandoffs(root, slug, doc); err != nil {
					return nil, fmt.Errorf("design/%s/handoffs.json cannot be written: %v", slug, err)
				}
				path := fmt.Sprintf("design/%s/%s", slug, artboard.File)
				lines := []string{fmt.Sprintf("Handoff of %s: %s.", path, map[string]string{"in_progress": "in progress", "implemented": "implemented"}[status])}
				if doc.Chosen != nil && *doc.Chosen == artboard.File {
					lines[0] += fmt.Sprintf(" It is the chosen artboard of design/%s.", slug)
				}
				if preview != "" {
					lines = append(lines, fmt.Sprintf("Preview: %s%s.", preview, map[bool]string{true: " (the canvas offers Compare)", false: ""}[status == "implemented"]))
				}
				return sdk.ToolResult{Content: strings.Join(lines, "\n"), Details: map[string]any{"target": slug + "/" + artboard.File, "handoff": entry}}, nil
			case "implement":
				target, _ := params["target"].(string)
				slug, artboard, err := resolveDesignTarget(cwd, target, "implement")
				if err != nil {
					return nil, err
				}
				manifest, err := readDesignManifest(root, slug)
				if err != nil {
					return nil, err
				}
				doc, err := readDesignHandoffs(root, slug)
				if err != nil {
					return nil, fmt.Errorf("design/%s/handoffs.json cannot be read: %v. Fix the file by hand; it is never overwritten.", slug, err)
				}
				now := nowISO()
				doc.Handoffs[artboard.File] = designHandoff{
					Status: "sent", Queued: false, SentAt: now,
					Feature: manifest.Feature,
				}
				doc.Chosen = &artboard.File
				if err := writeDesignHandoffs(root, slug, doc); err != nil {
					return nil, fmt.Errorf("design/%s/handoffs.json cannot be written: %v", slug, err)
				}
				msg := designImplementMessage(cwd, slug, artboard, manifest.Feature, hasDesignSystem(root))
				return sdk.ToolResult{Content: msg, Details: map[string]any{"target": slug + "/" + artboard.File}}, nil
			}
			// list
			slugs := listDesignSlugs(cwd)
			lines := []string{"No designs in design/ yet."}
			if len(slugs) > 0 {
				lines = []string{fmt.Sprintf("Designs in design/ (%d):", len(slugs))}
			}
			for _, s := range slugs {
				manifest, err := readDesignManifest(root, s)
				if err != nil {
					lines = append(lines, fmt.Sprintf("- %s: %s (design.json cannot be read: %v)", s, s, err))
					continue
				}
				lines = append(lines, fmt.Sprintf("- %s: %s", s, manifest.Title))
				doc, _ := readDesignHandoffs(root, s)
				if doc.Chosen != nil {
					lines = append(lines, fmt.Sprintf("  Chosen: %s (the other artboards are alternatives)", *doc.Chosen))
				}
				for _, ab := range manifest.Artboards {
					extra := ""
					if h, ok := doc.Handoffs[ab.File]; ok {
						st := h.Status
						if st == "in_progress" {
							st = "in progress"
						}
						extra = fmt.Sprintf(" (handoff %s%s)", st, map[bool]string{true: "; preview " + h.PreviewURL, false: ""}[h.PreviewURL != ""])
					}
					lines = append(lines, fmt.Sprintf("  - %s: %s%s", ab.File, ab.Title, extra))
				}
			}
			if hasDesignSystem(root) {
				lines = append(lines, "System board: design/system.html (shown first on the canvas).")
			} else {
				lines = append(lines, "No system board (design/system.html).")
			}
			sources := designSources(cwd)
			if len(sources) == 0 {
				lines = append(lines, "Design sources: none detected.")
			} else {
				shown := sources
				if len(shown) > 20 {
					shown = shown[:20]
				}
				suffix := ""
				if len(sources) > len(shown) {
					suffix = fmt.Sprintf(", … %d more", len(sources)-len(shown))
				}
				lines = append(lines, fmt.Sprintf("Design sources (%d): %s%s", len(sources), strings.Join(shown, ", "), suffix))
			}
			if !hasDesignSystem(root) {
				extra := ""
				if len(sources) > 0 {
					extra = " Run the skill's Design system sync before designing."
				}
				lines = append(lines, "Design system: no design/system.md."+extra)
			} else {
				lines = append(lines, "Design system: design/system.md is present.")
			}
			if u := designCanvasURL(); u != "" {
				lines = append(lines, "Canvas: running at "+u)
			} else {
				lines = append(lines, "Canvas: not running.")
			}
			return sdk.ToolResult{Content: strings.Join(lines, "\n"), Details: map[string]any{"designs": slugs}}, nil
		})
}

func hasDesignSystem(root string) bool {
	info, err := os.Stat(filepath.Join(root, "system.md"))
	return err == nil && !info.IsDir()
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}


// emitDesignCanvas reports the canvas transition to GPUI (design_canvas event).
func emitDesignCanvas(ctx sdk.Context, transition string) {
	if desktopState == nil {
		return
	}
	designCanvas.Lock()
	running := designCanvas.srv != nil
	slug := designCanvas.slug
	url := designCanvas.url
	designCanvas.Unlock()
	data := map[string]any{"transition": transition, "running": running, "slug": nil, "connectedClients": 0}
	if slug != "" {
		data["slug"] = slug
	}
	if url != "" && transition != "stop" {
		data["url"] = url
	}
	designs := []map[string]any{}
	if entries, err := os.ReadDir(designRoot(ctx.Cwd())); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() || !designSlugPattern.MatchString(ent.Name()) {
				continue
			}
			mp := filepath.Join(designRoot(ctx.Cwd()), ent.Name(), designManifestFile)
			info, err := os.Stat(mp)
			if err != nil {
				continue
			}
			title := ent.Name()
			if raw, err := os.ReadFile(mp); err == nil {
				var v map[string]any
				if json.Unmarshal(raw, &v) == nil {
					if t, ok := v["title"].(string); ok && strings.TrimSpace(t) != "" {
						title = strings.TrimSpace(t)
					}
				}
			}
			designs = append(designs, map[string]any{"slug": ent.Name(), "title": title, "mtime": float64(info.ModTime().UnixMilli())})
		}
	}
	data["designs"] = designs
	desktopState.emitEvent(ctx, "design_canvas", data)
}
