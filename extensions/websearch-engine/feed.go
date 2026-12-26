package websearch

import (
	"encoding/xml"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"
)

// RSS/Atom/RDF feed to Markdown extraction (works with RSSHub and normal feed URLs).

var feedTagRE = regexp.MustCompile(`<[^>]+>`)

type feedItem struct {
	Title   string
	Link    string
	Date    string
	Snippet string
}

func feedStripHTML(s string) string {
	s = html.UnescapeString(feedTagRE.ReplaceAllString(s, " "))
	return collapseWS(s)
}

func feedFormatDate(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822, time.RFC3339, "2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02")
		}
	}
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func feedLooksLike(s string) bool {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<") {
		return false
	}
	lower := strings.ToLower(t[:minInt(len(t), 512)])
	return strings.Contains(lower, "<rss") || strings.Contains(lower, "<feed") || strings.Contains(lower, "<rdf:rdf")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func renderFeed(title, desc string, items []feedItem) *ExtractedContent {
	if len(items) == 0 && title == "" {
		return nil
	}
	var b strings.Builder
	if title != "" {
		fmt.Fprintf(&b, "# %s\n\n", title)
	}
	if desc != "" {
		fmt.Fprintf(&b, "> %s\n\n", desc)
	}
	if len(items) > 50 {
		items = items[:50]
	}
	for _, it := range items {
		t := it.Title
		if t == "" {
			t = it.Link
		}
		if it.Link != "" {
			fmt.Fprintf(&b, "- [%s](%s)", t, it.Link)
		} else {
			fmt.Fprintf(&b, "- %s", t)
		}
		if it.Date != "" {
			fmt.Fprintf(&b, " — %s", it.Date)
		}
		b.WriteString("\n")
		if it.Snippet != "" {
			sn := it.Snippet
			if len([]rune(sn)) > 300 {
				sn = string([]rune(sn)[:300]) + "…"
			}
			fmt.Fprintf(&b, "  %s\n", sn)
		}
	}
	return &ExtractedContent{Title: title, Content: strings.TrimSpace(b.String())}
}

// extractFeedContent parses RSS 2.0, RSS 1.0/RDF and Atom feeds into Markdown.
func extractFeedContent(text string) *ExtractedContent {
	if !feedLooksLike(text) {
		return nil
	}
	// RSS 2.0
	var rss struct {
		XMLName xml.Name `xml:"rss"`
		Channel struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			Items       []struct {
				Title       string `xml:"title"`
				Link        string `xml:"link"`
				Description string `xml:"description"`
				PubDate     string `xml:"pubDate"`
				Date        string `xml:"date"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal([]byte(text), &rss); err == nil && len(rss.Channel.Items) > 0 {
		var items []feedItem
		for _, it := range rss.Channel.Items {
			items = append(items, feedItem{
				Title:   strings.TrimSpace(it.Title),
				Link:    strings.TrimSpace(it.Link),
				Date:    feedFormatDate(firstNonEmpty(it.PubDate, it.Date)),
				Snippet: feedStripHTML(it.Description),
			})
		}
		return renderFeed(strings.TrimSpace(rss.Channel.Title), feedStripHTML(rss.Channel.Description), items)
	}
	// RSS 1.0 / RDF
	var rdf struct {
		XMLName xml.Name `xml:"RDF"`
		Channel struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
		} `xml:"channel"`
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			Date        string `xml:"date"`
		} `xml:"item"`
	}
	if err := xml.Unmarshal([]byte(text), &rdf); err == nil && len(rdf.Items) > 0 {
		var items []feedItem
		for _, it := range rdf.Items {
			items = append(items, feedItem{
				Title:   strings.TrimSpace(it.Title),
				Link:    strings.TrimSpace(it.Link),
				Date:    feedFormatDate(it.Date),
				Snippet: feedStripHTML(it.Description),
			})
		}
		return renderFeed(strings.TrimSpace(rdf.Channel.Title), feedStripHTML(rdf.Channel.Description), items)
	}
	// Atom
	var atom struct {
		XMLName xml.Name `xml:"feed"`
		Title   string   `xml:"title"`
		Subtitle string  `xml:"subtitle"`
		Entries []struct {
			Title     string `xml:"title"`
			Summary   string `xml:"summary"`
			Content   string `xml:"content"`
			Updated   string `xml:"updated"`
			Published string `xml:"published"`
			Links     []struct {
				Href string `xml:"href,attr"`
				Rel  string `xml:"rel,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal([]byte(text), &atom); err == nil && len(atom.Entries) > 0 {
		var items []feedItem
		for _, e := range atom.Entries {
			link := ""
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = l.Href
					break
				}
			}
			if link == "" && len(e.Links) > 0 {
				link = e.Links[0].Href
			}
			sn := e.Summary
			if strings.TrimSpace(sn) == "" {
				sn = e.Content
			}
			items = append(items, feedItem{
				Title:   strings.TrimSpace(e.Title),
				Link:    strings.TrimSpace(link),
				Date:    feedFormatDate(firstNonEmpty(e.Published, e.Updated)),
				Snippet: feedStripHTML(sn),
			})
		}
		return renderFeed(strings.TrimSpace(atom.Title), feedStripHTML(atom.Subtitle), items)
	}
	// Empty but valid feed: still return channel title if present.
	if err := xml.Unmarshal([]byte(text), &rss); err == nil && strings.TrimSpace(rss.Channel.Title) != "" {
		return renderFeed(strings.TrimSpace(rss.Channel.Title), feedStripHTML(rss.Channel.Description), nil)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
