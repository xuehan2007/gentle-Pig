package websearch

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// YouTube extraction without an API key: watch page metadata + caption tracks (timedtext XML),
// with an optional yt-dlp fallback when installed.

var (
	ytTextRE   = regexp.MustCompile(`(?s)<text start="([0-9.]+)" dur="([0-9.]*)"[^>]*>(.*?)</text>`)
	ytTagRE    = regexp.MustCompile(`<[^>]+>`)
	ytTrackRE  = regexp.MustCompile(`"baseUrl":"([^"]+)"`)
	ytVTTTime  = regexp.MustCompile(`\d{2}:\d{2}:\d{2}\.\d{3} -->`)
	ytVTTTagRE = regexp.MustCompile(`<[^>]+>`)
)

type ytPlayerResponse struct {
	PlayabilityStatus struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"playabilityStatus"`
	VideoDetails struct {
		Title          string `json:"title"`
		Author         string `json:"author"`
		ShortDesc      string `json:"shortDescription"`
		LengthSeconds  string `json:"lengthSeconds"`
		ViewCount      string `json:"viewCount"`
	} `json:"videoDetails"`
	Captions struct {
		Tracklist struct {
			CaptionTracks []struct {
				BaseURL      string `json:"baseUrl"`
				LanguageCode string `json:"languageCode"`
				Kind         string `json:"kind"`
			} `json:"captionTracks"`
		} `json:"playerCaptionsTracklistRenderer"`
	} `json:"captions"`
}

func ytFormatTime(seconds float64) string {
	s := int(seconds)
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

func ytDuration(sec string) string {
	if sec == "" {
		return ""
	}
	n, err := strconv.ParseFloat(sec, 64)
	if err != nil {
		return sec
	}
	return fmt.Sprintf("%d:%02d", int(n)/60, int(n)%60)
}

func ytExtractJSONObject(page, marker string) string {
	idx := strings.Index(page, marker)
	if idx < 0 {
		return ""
	}
	eq := strings.Index(page[idx:], "=")
	if eq < 0 {
		return ""
	}
	rest := page[idx+eq+1:]
	start := strings.Index(rest, "{")
	if start < 0 {
		return ""
	}
	rest = rest[start:]
	depth := 0
	inStr := false
	escaped := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if inStr {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return rest[:i+1]
			}
		}
	}
	return ""
}

func ytFetchHTML(ctx context.Context, rawURL string) (string, error) {
	headers := http.Header{
		"User-Agent":      {"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"},
		"Accept":          {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		"Accept-Language": {"en-US,en;q=0.9,zh-CN;q=0.8"},
	}
	resp, err := FetchWithCredentialRedirects(ctx, rawURL, RequestInit{Method: "GET", Header: headers}, nil)
	if err != nil {
		return "", err
	}
	body, err := readBody(resp)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("HTTP %d fetching YouTube page", resp.StatusCode)
	}
	return body, nil
}

func ytParseXMLCaptions(xmlText string) string {
	matches := ytTextRE.FindAllStringSubmatch(xmlText, -1)
	if len(matches) == 0 {
		return ""
	}
	var lines []string
	var prev string
	for _, m := range matches {
		start, _ := strconv.ParseFloat(m[1], 64)
		text := html.UnescapeString(ytTagRE.ReplaceAllString(m[3], " "))
		text = collapseWS(text)
		if text == "" || text == prev {
			continue
		}
		prev = text
		lines = append(lines, "["+ytFormatTime(start)+"] "+text)
		if len(lines) >= 4000 {
			break
		}
	}
	return strings.Join(lines, "\n")
}

func ytParseVTTCaptions(vtt string) string {
	var lines []string
	var prev string
	for _, line := range strings.Split(vtt, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "WEBVTT") || strings.HasPrefix(t, "NOTE") ||
			strings.HasPrefix(t, "Kind:") || strings.HasPrefix(t, "Language:") ||
			strings.HasPrefix(t, "STYLE") || strings.HasPrefix(t, "REGION") ||
			strings.Contains(t, "-->") || ytVTTTime.MatchString(t) {
			continue
		}
		text := collapseWS(html.UnescapeString(ytVTTTagRE.ReplaceAllString(t, " ")))
		if text == "" || text == prev {
			continue
		}
		prev = text
		lines = append(lines, text)
		if len(lines) >= 4000 {
			break
		}
	}
	return strings.Join(lines, "\n")
}

func ytDlpTranscript(ctx context.Context, videoID string) string {
	bin, err := exec.LookPath("yt-dlp")
	if err != nil {
		return ""
	}
	tmp, err := os.MkdirTemp("", "websearch-yt-")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(tmp)
	cctx, cancel := context.WithTimeout(ctx, 80*time.Second)
	defer cancel()
	watchURL := "https://www.youtube.com/watch?v=" + videoID
	cmd := exec.CommandContext(cctx, bin, "--no-warnings", "--skip-download", "--write-subs", "--write-auto-subs",
		"--sub-langs", "en.*,zh.*,zh-Hans.*,zh-Hant.*", "--sub-format", "vtt",
		"-o", filepath.Join(tmp, "%(id)s.%(ext)s"), watchURL)
	out, _ := cmd.CombinedOutput()
	matches, _ := filepath.Glob(filepath.Join(tmp, "*.vtt"))
	if len(matches) == 0 {
		_ = out
		return ""
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		return ""
	}
	return ytParseVTTCaptions(string(data))
}

func extractYouTubeContent(ctx context.Context, rawURL string) *ExtractedContent {
	id := ""
	if m := youtubeRE.FindStringSubmatch(rawURL); m != nil {
		id = m[1]
	}
	if id == "" {
		return &ExtractedContent{URL: rawURL, Error: errp("Could not determine YouTube video ID")}
	}
	watchURL := "https://www.youtube.com/watch?v=" + id
	page, pageErr := ytFetchHTML(ctx, watchURL+"&hl=en")
	var pr ytPlayerResponse
	parsedPlayer := false
	if pageErr == nil {
		if raw := ytExtractJSONObject(page, "ytInitialPlayerResponse"); raw != "" {
			if json.Unmarshal([]byte(raw), &pr) == nil {
				parsedPlayer = true
			}
		}
	}
	title := pr.VideoDetails.Title
	author := pr.VideoDetails.Author
	desc := pr.VideoDetails.ShortDesc
	dur := pr.VideoDetails.LengthSeconds
	// oEmbed fallback for title/author if the watch page could not be parsed.
	if title == "" {
		if resp, err := FetchWithCredentialRedirects(ctx, "https://www.youtube.com/oembed?format=json&url="+url.QueryEscape(watchURL), RequestInit{Method: "GET", Header: http.Header{"Accept": {"application/json"}}}, nil); err == nil {
			if body, err := readBody(resp); err == nil && resp.StatusCode >= 200 && resp.StatusCode <= 299 {
				var oe struct {
					Title        string `json:"title"`
					AuthorName   string `json:"author_name"`
					ThumbnailURL string `json:"thumbnail_url"`
				}
				if json.Unmarshal([]byte(body), &oe) == nil {
					title = oe.Title
					if author == "" {
						author = oe.AuthorName
					}
				}
			}
		}
	}
	transcript := ""
	if parsedPlayer && len(pr.Captions.Tracklist.CaptionTracks) > 0 {
		tracks := pr.Captions.Tracklist.CaptionTracks
		pick := 0
		for i, tr := range tracks {
			lang := strings.ToLower(tr.LanguageCode)
			if (strings.HasPrefix(lang, "en") || strings.HasPrefix(lang, "zh")) && tr.Kind != "asr" {
				pick = i
				break
			}
		}
		captionURL := tracks[pick].BaseURL
		if strings.HasPrefix(captionURL, "http") {
			if resp, err := FetchWithCredentialRedirects(ctx, captionURL, RequestInit{Method: "GET", Header: http.Header{"Accept": {"application/xml,text/xml,*/*"}}}, nil); err == nil {
				if body, err := readBody(resp); err == nil && resp.StatusCode >= 200 && resp.StatusCode <= 299 {
					transcript = ytParseXMLCaptions(body)
				}
			}
		}
	}
	if transcript == "" {
		transcript = ytDlpTranscript(ctx, id)
	}
	if title == "" && transcript == "" {
		msg := "Could not extract YouTube video content"
		if pageErr != nil {
			msg += ": " + pageErr.Error()
		}
		msg += ". Options: install yt-dlp, configure a proxy, or provide GEMINI_API_KEY for model-side video analysis."
		return &ExtractedContent{URL: rawURL, Error: errp(msg)}
	}
	if title == "" {
		title = "YouTube video " + id
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "URL: %s\n", rawURL)
	if author != "" {
		fmt.Fprintf(&b, "Channel: %s\n", author)
	}
	if dur != "" {
		fmt.Fprintf(&b, "Duration: %s\n", ytDuration(dur))
	}
	if strings.TrimSpace(desc) != "" {
		b.WriteString("\n## Description\n\n")
		b.WriteString(strings.TrimSpace(desc))
		b.WriteString("\n")
	}
	b.WriteString("\n## Transcript\n\n")
	if transcript != "" {
		b.WriteString(transcript)
	} else {
		b.WriteString("_No captions available for this video (and yt-dlp fallback returned nothing)._")
	}
	return &ExtractedContent{URL: rawURL, Title: title, Content: b.String()}
}
