package websearch

import (
	"encoding/json"
	"strings"

	"golang.org/x/net/html"
)

// Defuddle-style secondary extractor: JSON-LD Article/BlogPosting/WebPage articleBody and a
// conservative <article>/<main> text fallback for pages the readability pass rejected.

func extractSecondaryHTML(doc *html.Node, pageTitle string) *ExtractedContent {
	if doc == nil {
		return nil
	}
	title := ""
	body := ""
	// Search JSON-LD blocks.
	var walkJSON func(n *html.Node)
	walkJSON = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "script" {
			typ := ""
			for _, a := range n.Attr {
				if strings.EqualFold(a.Key, "type") {
					typ = strings.ToLower(a.Val)
				}
			}
			if strings.Contains(typ, "ld+json") && n.FirstChild != nil {
				var root any
				if json.Unmarshal([]byte(n.FirstChild.Data), &root) == nil {
					collectJSONLD(root, &title, &body)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkJSON(c)
		}
	}
	walkJSON(doc)
	if len([]rune(strings.TrimSpace(body))) > 200 {
		if title == "" {
			title = pageTitle
		}
		return &ExtractedContent{Title: strings.TrimSpace(title), Content: strings.TrimSpace(body)}
	}
	// Conservative article/main fallback.
	var find func(n *html.Node) *html.Node
	find = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && (n.Data == "article" || n.Data == "main") {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if r := find(c); r != nil {
				return r
			}
		}
		return nil
	}
	container := find(doc)
	if container == nil {
		return nil
	}
	var text strings.Builder
	collectText(container, &text)
	content := collapseLines(text.String())
	if len([]rune(content)) < 200 {
		return nil
	}
	if title == "" {
		title = pageTitle
	}
	return &ExtractedContent{Title: strings.TrimSpace(title), Content: content}
}

func collectJSONLD(v any, title, body *string) {
	switch x := v.(type) {
	case map[string]any:
		if t := jsonLDType(x["@type"]); isArticleType(t) {
			if *title == "" {
				if s, ok := x["headline"].(string); ok {
					*title = strings.TrimSpace(s)
				} else if s, ok := x["name"].(string); ok {
					*title = strings.TrimSpace(s)
				}
			}
			if *body == "" {
				if s, ok := x["articleBody"].(string); ok {
					*body = strings.TrimSpace(s)
				}
			}
			if *body == "" {
				if s, ok := x["description"].(string); ok && len([]rune(s)) > 200 {
					*body = strings.TrimSpace(s)
				}
			}
		}
		for _, child := range x {
			collectJSONLD(child, title, body)
		}
	case []any:
		for _, child := range x {
			collectJSONLD(child, title, body)
		}
	}
}

func jsonLDType(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func isArticleType(types []string) bool {
	for _, t := range types {
		switch strings.ToLower(strings.TrimPrefix(t, "schema:")) {
		case "article", "newsarticle", "blogposting", "webpage", "reportagenewsarticle", "analysisnewsarticle":
			return true
		}
	}
	return false
}

func collectText(n *html.Node, b *strings.Builder) {
	if n.Type == html.ElementNode {
		switch n.Data {
		case "script", "style", "svg", "nav", "footer", "aside", "noscript", "form", "button":
			return
		}
	}
	if n.Type == html.TextNode {
		t := strings.TrimSpace(n.Data)
		if t != "" {
			b.WriteString(t)
			b.WriteString("\n")
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectText(c, b)
	}
}

func collapseLines(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	for _, l := range lines {
		t := collapseWS(l)
		if t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n\n")
}
