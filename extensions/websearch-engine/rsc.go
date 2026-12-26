package websearch

import (
	"encoding/json"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Port of rsc-extract.ts: extract readable markdown from Next.js RSC flight payloads embedded in
// <script>self.__next_f.push([1,"..."])</script> tags.

type rscResult struct {
	Title   string
	Content string
}

var (
	rscScriptRE = regexp.MustCompile(`(?s)<script>self\.__next_f\.push\(\[1,"(.*?)"\]\)</script>`)
	rscRefRE    = regexp.MustCompile(`^\$L([0-9a-fA-F]+)$`)
	rscIDRE     = regexp.MustCompile(`^[0-9a-fA-F]+$`)
	rscCommentRE = regexp.MustCompile(`<[^>]+>`)
)

type rscExtractor struct {
	chunks  map[string]string
	parsed  map[string]any
	visited map[string]bool
}

type rscCtx struct {
	inTable bool
	inCode  bool
}

func extractRSCContent(pageHTML string) *rscResult {
	if !strings.Contains(pageHTML, "self.__next_f.push") {
		return nil
	}
	x := &rscExtractor{chunks: map[string]string{}, parsed: map[string]any{}, visited: map[string]bool{}}
	for _, match := range rscScriptRE.FindAllStringSubmatch(pageHTML, -1) {
		if len(match) < 2 {
			continue
		}
		var content string
		if err := json.Unmarshal([]byte(`"`+match[1]+`"`), &content); err != nil {
			continue
		}
		for _, line := range strings.Split(content, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			colon := strings.Index(line, ":")
			if colon <= 0 || colon > 4 {
				continue
			}
			id := line[:colon]
			if !rscIDRE.MatchString(id) {
				continue
			}
			payload := line[colon+1:]
			if payload == "" {
				continue
			}
			if existing, ok := x.chunks[id]; !ok || len(payload) > len(existing) {
				x.chunks[id] = payload
			}
		}
	}
	if len(x.chunks) == 0 {
		return nil
	}
	title := ""
	if m := regexp.MustCompile(`<title[^>]*>([^<]+)</title>`).FindStringSubmatch(pageHTML); len(m) > 1 {
		title = strings.TrimSpace(strings.Split(m[1], "|")[0])
		title = html.UnescapeString(title)
	}
	if main, ok := x.parsedChunk("23"); ok {
		content := x.extractNode(main, rscCtx{})
		if len(strings.TrimSpace(content)) > 100 {
			return &rscResult{Title: title, Content: cleanRSCText(content)}
		}
	}
	type part struct {
		order int
		text  string
	}
	var parts []part
	for id := range x.chunks {
		if id == "23" {
			continue
		}
		parsed, ok := x.parsedChunk(id)
		if !ok {
			continue
		}
		x.visited = map[string]bool{}
		text := strings.TrimSpace(x.extractNode(parsed, rscCtx{}))
		if len(text) > 50 && !strings.Contains(text, "page was not found") && !strings.Contains(text, "404") {
			order, _ := strconv.ParseInt(id, 16, 64)
			parts = append(parts, part{order: int(order), text: text})
		}
	}
	if len(parts) == 0 {
		return nil
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].order < parts[j].order })
	seen := map[string]bool{}
	var unique []string
	for _, p := range parts {
		key := p.text
		if len(key) > 150 {
			key = key[:150]
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, p.text)
	}
	content := cleanRSCText(strings.Join(unique, "\n\n"))
	if len(content) <= 100 {
		return nil
	}
	return &rscResult{Title: title, Content: content}
}

func cleanRSCText(s string) string {
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

func (x *rscExtractor) parsedChunk(id string) (any, bool) {
	if v, ok := x.parsed[id]; ok {
		if v == nil {
			return nil, false
		}
		return v, true
	}
	chunk, ok := x.chunks[id]
	if !ok || !strings.HasPrefix(chunk, "[") {
		x.parsed[id] = nil
		return nil, false
	}
	var v any
	if err := json.Unmarshal([]byte(chunk), &v); err != nil {
		x.parsed[id] = nil
		return nil, false
	}
	x.parsed[id] = v
	return v, true
}

func (x *rscExtractor) resolveRef(id string, ctx rscCtx) string {
	if x.visited[id] {
		return ""
	}
	x.visited[id] = true
	defer delete(x.visited, id)
	if v, ok := x.parsedChunk(id); ok {
		return x.extractNode(v, ctx)
	}
	return ""
}

func (x *rscExtractor) extractNode(node any, ctx rscCtx) string {
	if node == nil {
		return ""
	}
	switch v := node.(type) {
	case string:
		if m := rscRefRE.FindStringSubmatch(v); m != nil {
			return x.resolveRef(m[1], ctx)
		}
		if !ctx.inCode && (v == "$undefined" || v == "$" || (strings.HasPrefix(v, "$") && len(v) > 1 && v[1] >= 'A' && v[1] <= 'Z')) {
			return ""
		}
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return ""
	case []any:
		if len(v) >= 2 {
			if tag, ok := v[0].(string); ok && tag == "$" {
				if tagName, ok := v[1].(string); ok {
					return x.extractElement(tagName, v, ctx)
				}
			}
		}
		var b strings.Builder
		for _, child := range v {
			b.WriteString(x.extractNode(child, ctx))
		}
		return b.String()
	}
	return ""
}

func (x *rscExtractor) extractElement(tag string, node []any, ctx rscCtx) string {
	props, _ := node[3].(map[string]any)
	if props == nil {
		props = map[string]any{}
	}
	switch tag {
	case "script", "style", "svg", "path", "circle", "link", "meta", "template", "button", "input", "nav", "footer", "aside":
		return ""
	}
	if strings.HasPrefix(tag, "$L") {
		refID := tag[2:]
		if _, hasBase := props["baseId"]; hasBase && props["children"] != nil {
			return "## " + jsString(props["children"]) + "\n\n"
		}
		if x.visited[refID] {
			return ""
		}
		if refNode, ok := x.parsedChunk(refID); ok {
			x.visited[refID] = true
			res := x.extractNode(refNode, ctx)
			delete(x.visited, refID)
			return res
		}
		if props["children"] != nil {
			return x.extractNode(props["children"], ctx)
		}
		return ""
	}
	children := props["children"]
	content := ""
	if children != nil {
		content = x.extractNode(children, ctx)
	}
	trim := strings.TrimSpace(content)
	switch tag {
	case "h1":
		return "# " + trim + "\n\n"
	case "h2":
		return "## " + trim + "\n\n"
	case "h3":
		return "### " + trim + "\n\n"
	case "h4":
		return "#### " + trim + "\n\n"
	case "h5":
		return "##### " + trim + "\n\n"
	case "h6":
		return "###### " + trim + "\n\n"
	case "p":
		if ctx.inTable {
			return content
		}
		return trim + "\n\n"
	case "code":
		code := ""
		if children != nil {
			code = x.extractNode(children, rscCtx{inTable: ctx.inTable, inCode: true})
		}
		if ctx.inCode {
			return code
		}
		return "`" + code + "`"
	case "pre":
		pre := ""
		if children != nil {
			pre = x.extractNode(children, rscCtx{inTable: ctx.inTable, inCode: true})
		}
		return "```\n" + pre + "\n```\n\n"
	case "strong", "b":
		return "**" + content + "**"
	case "em", "i":
		return "*" + content + "*"
	case "li":
		return "- " + trim + "\n"
	case "ul", "ol":
		return content + "\n"
	case "blockquote":
		return "> " + trim + "\n\n"
	case "table":
		return x.extractTable(node) + "\n"
	case "thead", "tbody", "tr", "th", "td":
		return content
	case "div":
		if role, _ := props["role"].(string); role == "alert" {
			return "> " + trim + "\n\n"
		}
		if slot, _ := props["data-slot"].(string); slot == "alert" {
			return "> " + trim + "\n\n"
		}
		return content
	case "a":
		if href, ok := props["href"].(string); ok && href != "" && !strings.HasPrefix(href, "#") {
			return "[" + content + "](" + href + ")"
		}
		return content
	default:
		return content
	}
}

func (x *rscExtractor) extractTable(tableNode []any) string {
	props, _ := tableNode[3].(map[string]any)
	var rows [][]string
	headerRowCount := 0
	var walkTable func(node any, isHeader bool)
	var walkCells func(node any, cells *[]string)
	walkCells = func(node any, cells *[]string) {
		if node == nil {
			return
		}
		if s, ok := node.(string); ok {
			if m := rscRefRE.FindStringSubmatch(s); m != nil && !x.visited[m[1]] {
				x.visited[m[1]] = true
				if ref, ok := x.parsedChunk(m[1]); ok {
					walkCells(ref, cells)
				}
				delete(x.visited, m[1])
			}
			return
		}
		arr, ok := node.([]any)
		if !ok {
			return
		}
		if len(arr) >= 2 {
			if tag, ok := arr[0].(string); ok && tag == "$" {
				if tagName, ok := arr[1].(string); ok {
					if tagName == "td" || tagName == "th" {
						cellProps, _ := arr[3].(map[string]any)
						text := strings.TrimSpace(x.extractNode(cellProps["children"], rscCtx{inTable: true}))
						text = strings.ReplaceAll(strings.ReplaceAll(text, "\n", " "), "|", "\\|")
						*cells = append(*cells, text)
						return
					}
					if strings.HasPrefix(tagName, "$L") {
						refID := tagName[2:]
						if !x.visited[refID] {
							x.visited[refID] = true
							if ref, ok := x.parsedChunk(refID); ok {
								walkCells(ref, cells)
							}
							delete(x.visited, refID)
						}
						return
					}
				}
			}
		}
		for _, child := range arr {
			walkCells(child, cells)
		}
	}
	walkTable = func(node any, isHeader bool) {
		if node == nil {
			return
		}
		if s, ok := node.(string); ok {
			if m := rscRefRE.FindStringSubmatch(s); m != nil && !x.visited[m[1]] {
				x.visited[m[1]] = true
				if ref, ok := x.parsedChunk(m[1]); ok {
					walkTable(ref, isHeader)
				}
				delete(x.visited, m[1])
			}
			return
		}
		arr, ok := node.([]any)
		if !ok {
			return
		}
		if len(arr) >= 2 {
			if tag, ok := arr[0].(string); ok && tag == "$" {
				if tagName, ok := arr[1].(string); ok {
					props, _ := arr[3].(map[string]any)
					if strings.HasPrefix(tagName, "$L") {
						refID := tagName[2:]
						if !x.visited[refID] {
							x.visited[refID] = true
							if ref, ok := x.parsedChunk(refID); ok {
								walkTable(ref, isHeader)
							}
							delete(x.visited, refID)
						}
						return
					}
					switch tagName {
					case "thead":
						walkTable(props["children"], true)
					case "tbody":
						walkTable(props["children"], false)
					case "tr":
						var cells []string
						walkCells(props["children"], &cells)
						if len(cells) > 0 {
							rows = append(rows, cells)
							if isHeader {
								headerRowCount++
							}
						}
					default:
						walkTable(props["children"], isHeader)
					}
					return
				}
			}
		}
		for _, child := range arr {
			walkTable(child, isHeader)
		}
	}
	if props != nil {
		walkTable(props["children"], false)
	}
	if len(rows) == 0 {
		return ""
	}
	cols := 0
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	var b strings.Builder
	for i, row := range rows {
		for len(row) < cols {
			row = append(row, "")
		}
		b.WriteString("| " + strings.Join(row, " | ") + " |\n")
		if i == headerRowCount-1 || (headerRowCount == 0 && i == 0) {
			sep := make([]string, cols)
			for j := range sep {
				sep[j] = "---"
			}
			b.WriteString("| " + strings.Join(sep, " | ") + " |\n")
		}
	}
	return b.String()
}

var _ = rscCommentRE
