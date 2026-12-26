package websearch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Extra search providers ported from pi-web-access v0.49:
// SearXNG, Bocha, Jina Search, Linkup, Keenable, Firecrawl (search).

const (
	searxngTimeout    = 30 * time.Second
	bochaTimeout      = 60 * time.Second
	jinaSearchTimeout = 60 * time.Second
	linkupTimeout     = 60 * time.Second
	keenableTimeout   = 60 * time.Second
	extraSearchLimit  = 20
)

func extraBase(configKey, envKey, def string) (string, error) {
	base, err := apiBase(configKey, envKey, def)
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", nil
	}
	return strings.TrimRight(base, "/"), nil
}

func postJSONResponse(ctx context.Context, parent context.Context, apiURL, apiKey string, body any, headers http.Header, secretHeader []string) (string, int, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return "", 0, err
	}
	h := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}}
	for k, vs := range headers {
		h[k] = vs
	}
	resp, err := FetchWithCredentialRedirects(ctx, apiURL, RequestInit{Method: "POST", Header: h, Body: payload}, secretHeader)
	if err != nil {
		return "", 0, redactErr(timeoutFix(parent, ctx, err), apiKey)
	}
	text, err := readBody(resp)
	if err != nil {
		return "", resp.StatusCode, redactErr(timeoutFix(parent, ctx, err), apiKey)
	}
	return text, resp.StatusCode, nil
}

// ---------------------------------------------------------------- SearXNG

func searxngBaseURL() (string, error) {
	base, err := extraBase("searxngBaseUrl", "SEARXNG_BASE_URL", "")
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", nil
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", nil
	}
	return base, nil
}

// IsSearXNGAvailable reports whether a SearXNG base URL is configured.
func IsSearXNGAvailable() bool {
	base, err := searxngBaseURL()
	return err == nil && base != ""
}

func buildSearXNGQuery(query string, f domainFilters) string {
	parts := []string{query}
	if len(f.allowed) == 1 {
		parts = append(parts, "site:"+f.allowed[0])
	} else if len(f.allowed) > 1 {
		sites := make([]string, len(f.allowed))
		for i, d := range f.allowed {
			sites[i] = "site:" + d
		}
		parts = append(parts, strings.Join(sites, " OR "))
	}
	for _, d := range f.blocked {
		parts = append(parts, "-site:"+d)
	}
	return strings.Join(parts, " ")
}

// SearchWithSearXNG queries a SearXNG instance's JSON API.
func SearchWithSearXNG(ctx context.Context, query string, o SearchOptions) (*SearchResponse, error) {
	base, err := searxngBaseURL()
	if err != nil {
		return nil, err
	}
	if base == "" {
		return nil, fmt.Errorf("SearXNG base URL is invalid or missing. Either:\n  1. Create %s with { \"searxngBaseUrl\": \"https://search.example.com\" }\n  2. Set SEARXNG_BASE_URL to an HTTP(S) URL", ConfigPath())
	}
	numResults := NormalizeSearchResultCount(o.NumResults)
	filters := normalizeDomainFilters(o.DomainFilter)
	q := buildSearXNGQuery(query, filters)
	params := url.Values{}
	params.Set("q", q)
	params.Set("format", "json")
	switch o.RecencyFilter {
	case "day", "week", "month", "year":
		params.Set("time_range", o.RecencyFilter)
	}
	headers := http.Header{"Accept": {"application/json"}}
	if raw, ok := configAny("searxngHeaders").(map[string]any); ok {
		for k, v := range raw {
			if s, ok := v.(string); ok {
				headers.Set(k, s)
			}
		}
	}
	tctx, cancel := withTimeout(ctx, searxngTimeout)
	defer cancel()
	resp, err := FetchWithCredentialRedirects(tctx, base+"/search?"+params.Encode(), RequestInit{Method: "GET", Header: headers}, nil)
	if err != nil {
		return nil, timeoutFix(ctx, tctx, err)
	}
	body, err := readBody(resp)
	if err != nil {
		return nil, timeoutFix(ctx, tctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("SearXNG search error %d: %s", resp.StatusCode, slice300(body))
	}
	var data struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
		Answers []any `json:"answers"`
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		return nil, fmt.Errorf("SearXNG returned invalid JSON: %v", err)
	}
	results := []SearchResult{}
	for _, item := range data.Results {
		if item.URL == "" || !filters.matches(item.URL) {
			continue
		}
		title := item.Title
		if title == "" {
			title = item.URL
		}
		results = append(results, SearchResult{Title: title, URL: item.URL, Snippet: item.Content})
		if len(results) >= numResults {
			break
		}
	}
	answers := []string{}
	for _, a := range data.Answers {
		if s, ok := a.(string); ok && strings.TrimSpace(s) != "" {
			answers = append(answers, strings.TrimSpace(s))
		}
	}
	answers = append(answers, sourceLines(results))
	return &SearchResponse{Answer: strings.Join(answers, "\n\n"), Results: results}, nil
}

// ---------------------------------------------------------------- Bocha

// IsBochaAvailable reports whether a Bocha credential source is configured.
func IsBochaAvailable() bool {
	return hasProviderCredential("Bocha", "bochaApiKey", "BOCHA_API_KEY")
}

// SearchWithBocha queries the Bocha (Chinese web) search API.
func SearchWithBocha(ctx context.Context, query string, o SearchOptions) (*SearchResponse, error) {
	base, err := extraBase("bochaBaseUrl", "BOCHA_BASE_URL", "https://api.bochaai.com/v1/web-search")
	if err != nil {
		return nil, err
	}
	apiKey, err := resolveProviderCredential(ctx, "Bocha", "bochaApiKey", "BOCHA_API_KEY")
	if err != nil {
		return nil, err
	}
	if apiKey == "" {
		return nil, fmt.Errorf("Bocha API key not found. Either:\n  1. Create %s with { \"bochaApiKey\": \"your-key\" }\n  2. Set BOCHA_API_KEY environment variable", ConfigPath())
	}
	numResults := NormalizeSearchResultCount(o.NumResults)
	if numResults > extraSearchLimit {
		numResults = extraSearchLimit
	}
	freshness := map[string]string{"day": "oneDay", "week": "oneWeek", "month": "oneMonth", "year": "oneYear"}[o.RecencyFilter]
	if freshness == "" {
		freshness = "noLimit"
	}
	body := map[string]any{"query": query, "count": numResults, "freshness": freshness, "summary": true}
	tctx, cancel := withTimeout(ctx, bochaTimeout)
	defer cancel()
	text, status, err := postJSONResponse(tctx, ctx, base, apiKey, body, http.Header{"Authorization": {"Bearer " + apiKey}}, []string{"Authorization"})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("Bocha API error %d: %s", status, slice300(RedactCredential(text, apiKey)))
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		return nil, fmt.Errorf("Bocha API returned invalid JSON: %v", err)
	}
	if code, ok := env["code"]; ok && fmt.Sprint(code) != "200" {
		msg, _ := env["msg"].(string)
		if msg == "" {
			msg = "unknown error"
		}
		return nil, fmt.Errorf("Bocha API returned invalid response: code %v: %s", code, msg)
	}
	data, _ := env["data"].(map[string]any)
	pages, _ := data["webPages"].(map[string]any)
	items, ok := pages["value"].([]any)
	if !ok {
		return nil, fmt.Errorf("Bocha API returned invalid response: missing data.webPages.value array")
	}
	filters := normalizeDomainFilters(o.DomainFilter)
	results := []SearchResult{}
	for _, raw := range items {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		str := func(keys ...string) string {
			for _, k := range keys {
				if s, ok := entry[k].(string); ok && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
			return ""
		}
		u := str("url", "link", "href")
		if u == "" || !filters.matches(u) {
			continue
		}
		title := str("title", "name")
		if title == "" {
			title = u
		}
		results = append(results, SearchResult{Title: title, URL: u, Snippet: str("summary", "snippet", "description", "content")})
		if len(results) >= numResults {
			break
		}
	}
	return &SearchResponse{Answer: sourceLines(results), Results: results}, nil
}

// ---------------------------------------------------------------- Jina Search

// IsJinaSearchAvailable reports whether a Jina credential source is configured.
func IsJinaSearchAvailable() bool {
	return hasProviderCredential("Jina Search", "jinaApiKey", "JINA_API_KEY")
}

// SearchWithJina queries Jina Search (s.jina.ai).
func SearchWithJina(ctx context.Context, query string, o SearchOptions) (*SearchResponse, error) {
	base, err := extraBase("jinaSearchBaseUrl", "JINA_SEARCH_BASE_URL", "https://s.jina.ai/")
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	apiKey, err := resolveProviderCredential(ctx, "Jina Search", "jinaApiKey", "JINA_API_KEY")
	if err != nil {
		return nil, err
	}
	if apiKey == "" {
		return nil, fmt.Errorf("Jina Search API key not found. Either:\n  1. Create %s with { \"jinaApiKey\": \"your-key\" }\n  2. Set JINA_API_KEY environment variable\nGet a key at https://jina.ai/api-dashboard", ConfigPath())
	}
	numResults := NormalizeSearchResultCount(o.NumResults)
	filters := normalizeDomainFilters(o.DomainFilter)
	recency := ""
	if o.RecencyFilter != "" {
		recency = " published in the past " + o.RecencyFilter
	}
	exclusions := ""
	for _, d := range filters.blocked {
		exclusions += " -site:" + d
	}
	constrained := strings.TrimSpace(query + exclusions + recency)
	if constrained == "." || constrained == ".." {
		return nil, fmt.Errorf("Jina Search query must not be a dot path segment")
	}
	params := url.Values{}
	params.Set("count", strconv.Itoa(numResults))
	for _, d := range filters.allowed {
		params.Add("site", d)
	}
	requestURL := base + url.PathEscape(constrained) + "?" + params.Encode()
	headers := http.Header{
		"Accept":          {"application/json"},
		"Authorization":   {"Bearer " + apiKey},
		"User-Agent":      {"pi-web-access"},
		"X-Respond-With":  {"no-content"},
		"X-Retain-Images": {"none"},
	}
	if o.IncludeContent {
		headers.Set("X-Respond-With", "content")
	}
	tctx, cancel := withTimeout(ctx, jinaSearchTimeout)
	defer cancel()
	resp, err := FetchWithCredentialRedirects(tctx, requestURL, RequestInit{Method: "GET", Header: headers}, []string{"Authorization"})
	if err != nil {
		return nil, redactErr(timeoutFix(ctx, tctx, err), apiKey)
	}
	body, err := readBody(resp)
	if err != nil {
		return nil, redactErr(timeoutFix(ctx, tctx, err), apiKey)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("Jina Search API error %d: %s", resp.StatusCode, slice300(RedactCredential(body, apiKey)))
	}
	var raw any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		return nil, fmt.Errorf("Jina Search API returned invalid JSON")
	}
	var items []any
	switch v := raw.(type) {
	case []any:
		items = v
	case map[string]any:
		if code, ok := v["code"].(float64); ok && code != 200 {
			return nil, fmt.Errorf("Jina Search API error %v: response envelope reported failure", code)
		}
		arr, ok := v["data"].([]any)
		if !ok {
			return nil, fmt.Errorf("Jina Search API returned invalid response: expected data array")
		}
		items = arr
	default:
		return nil, fmt.Errorf("Jina Search API returned invalid response: expected an object or array")
	}
	results := []SearchResult{}
	seen := map[string]bool{}
	resp2 := &SearchResponse{Results: results}
	for _, rawItem := range items {
		item, _ := rawItem.(map[string]any)
		if item == nil {
			continue
		}
		u, _ := item["url"].(string)
		u = strings.TrimSpace(u)
		if u == "" || seen[u] || !filters.matches(u) {
			continue
		}
		seen[u] = true
		title, _ := item["title"].(string)
		if strings.TrimSpace(title) == "" {
			title = "Source " + strconv.Itoa(len(resp2.Results)+1)
		}
		snippet, _ := item["description"].(string)
		resp2.Results = append(resp2.Results, SearchResult{Title: strings.TrimSpace(title), URL: u, Snippet: collapseWS(snippet)})
		if content, _ := item["content"].(string); o.IncludeContent && strings.TrimSpace(content) != "" {
			resp2.InlineContent = append(resp2.InlineContent, ExtractedContent{URL: u, Title: title, Content: strings.TrimSpace(content)})
		}
		if len(resp2.Results) >= numResults {
			break
		}
	}
	resp2.Answer = sourceLines(resp2.Results)
	return resp2, nil
}

// ---------------------------------------------------------------- Linkup

// IsLinkupAvailable reports whether a Linkup credential source is configured.
func IsLinkupAvailable() bool {
	return hasProviderCredential("Linkup", "linkupApiKey", "LINKUP_API_KEY")
}

// SearchWithLinkup queries Linkup's search API.
func SearchWithLinkup(ctx context.Context, query string, o SearchOptions) (*SearchResponse, error) {
	base, err := extraBase("linkupBaseUrl", "LINKUP_BASE_URL", "https://api.linkup.so/v1/search")
	if err != nil {
		return nil, err
	}
	apiKey, err := resolveProviderCredential(ctx, "Linkup", "linkupApiKey", "LINKUP_API_KEY")
	if err != nil {
		return nil, err
	}
	if apiKey == "" {
		return nil, fmt.Errorf("Linkup API key not found. Set linkupApiKey in %s or LINKUP_API_KEY. Get a key at https://app.linkup.so", ConfigPath())
	}
	depth := "fast"
	if d, ok := configAny("linkupDepth").(string); ok {
		switch d {
		case "fast", "standard", "deep":
			depth = d
		default:
			return nil, fmt.Errorf("linkupDepth in %s must be one of: fast, standard, deep", ConfigPath())
		}
	}
	numResults := NormalizeSearchResultCount(o.NumResults)
	filters := normalizeDomainFilters(o.DomainFilter)
	if len(filters.allowed) > 100 || len(filters.blocked) > 100 {
		return nil, fmt.Errorf("Linkup domainFilter must contain at most 100 included and 100 excluded domains")
	}
	body := map[string]any{"q": query, "depth": depth, "outputType": "searchResults", "maxResults": numResults}
	switch o.RecencyFilter {
	case "day", "week", "month", "year":
		days := map[string]int{"day": 1, "week": 7, "month": 30, "year": 365}[o.RecencyFilter]
		body["fromDate"] = time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	}
	if len(filters.allowed) > 0 {
		body["includeDomains"] = filters.allowed
	}
	if len(filters.blocked) > 0 {
		body["excludeDomains"] = filters.blocked
	}
	tctx, cancel := withTimeout(ctx, linkupTimeout)
	defer cancel()
	text, status, err := postJSONResponse(tctx, ctx, base, apiKey, body, http.Header{"Authorization": {"Bearer " + apiKey}}, []string{"Authorization"})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("Linkup error %d: %s", status, slice300(RedactCredential(text, apiKey)))
	}
	var envelope struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		return nil, fmt.Errorf("Linkup returned invalid JSON: %v", err)
	}
	if envelope.Results == nil {
		return nil, fmt.Errorf("Linkup returned invalid response: expected results array")
	}
	results := []SearchResult{}
	resp := &SearchResponse{}
	seen := map[string]bool{}
	for _, entry := range envelope.Results {
		if typ, _ := entry["type"].(string); typ != "text" {
			continue
		}
		u, _ := entry["url"].(string)
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || seen[u] {
			continue
		}
		if !filters.matches(u) {
			continue
		}
		seen[u] = true
		title, _ := entry["name"].(string)
		title = collapseWS(title)
		if title == "" {
			title = "Source " + strconv.Itoa(len(results)+1)
		}
		content, _ := entry["content"].(string)
		content = strings.TrimSpace(content)
		snippet := textLimit(collapseWS(content), 500)
		results = append(results, SearchResult{Title: title, URL: parsed.String(), Snippet: snippet})
		if o.IncludeContent && content != "" {
			resp.InlineContent = append(resp.InlineContent, ExtractedContent{URL: parsed.String(), Title: title, Content: textLimit(content, 4000)})
		}
		if len(results) >= numResults {
			break
		}
	}
	resp.Results = results
	resp.Answer = sourceLines(results)
	return resp, nil
}

func textLimit(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// ---------------------------------------------------------------- Keenable

// IsKeenableAvailable is always true: its public endpoint needs no key.
func IsKeenableAvailable() bool { return true }

// SearchWithKeenable queries Keenable's search API (public keyless endpoint or keyed endpoint).
func SearchWithKeenable(ctx context.Context, query string, o SearchOptions) (*SearchResponse, error) {
	apiKey, err := resolveProviderCredential(ctx, "Keenable", "keenableApiKey", "KEENABLE_API_KEY")
	if err != nil {
		return nil, err
	}
	def := "https://api.keenable.ai/v1/search/public"
	if apiKey != "" {
		def = "https://api.keenable.ai/v1/search"
	}
	base, err := extraBase("keenableBaseUrl", "KEENABLE_BASE_URL", def)
	if err != nil {
		return nil, err
	}
	if apiKey == "" && base == def {
		// keep the public endpoint unless a custom base URL was configured
		base = "https://api.keenable.ai/v1/search/public"
	}
	numResults := NormalizeSearchResultCount(o.NumResults)
	filters := normalizeDomainFilters(o.DomainFilter)
	site := ""
	if len(filters.allowed) == 1 {
		site = filters.allowed[0]
	}
	parts := []string{query}
	if site == "" && len(filters.allowed) > 1 {
		sites := make([]string, len(filters.allowed))
		for i, d := range filters.allowed {
			sites[i] = "site:" + d
		}
		parts = append(parts, "("+strings.Join(sites, " OR ")+")")
	}
	for _, d := range filters.blocked {
		parts = append(parts, "-site:"+d)
	}
	maxResults := numResults
	if len(filters.allowed) > 1 || len(filters.blocked) > 0 {
		if maxResults+5 < extraSearchLimit {
			maxResults += 5
		}
	}
	body := map[string]any{
		"query":               strings.Join(parts, " "),
		"max_results":         maxResults,
		"snippet_max_length":  2000,
	}
	if site != "" {
		body["site"] = site
	}
	if o.RecencyFilter != "" {
		if days, ok := map[string]int{"day": 1, "week": 7, "month": 30, "year": 365}[o.RecencyFilter]; ok {
			body["published_after"] = time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
		}
	}
	headers := http.Header{
		"Accept":           {"application/json"},
		"Content-Type":     {"application/json"},
		"X-Keenable-Title": {"pi-web-access"},
	}
	if apiKey != "" {
		headers.Set("X-API-Key", apiKey)
	}
	tctx, cancel := withTimeout(ctx, keenableTimeout)
	defer cancel()
	text, status, err := postJSONResponse(tctx, ctx, base, apiKey, body, headers, []string{"X-API-Key"})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		hint := ""
		if status == 429 && apiKey == "" {
			hint = " (keyless rate limit; set keenableApiKey or KEENABLE_API_KEY to raise it)"
		}
		return nil, fmt.Errorf("Keenable error %d: %s%s", status, slice300(RedactCredential(text, apiKey)), hint)
	}
	var envelope struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		return nil, fmt.Errorf("Keenable returned invalid JSON: %v", err)
	}
	if envelope.Results == nil {
		return nil, fmt.Errorf("Keenable returned invalid response: expected results array")
	}
	results := []SearchResult{}
	seen := map[string]bool{}
	for _, entry := range envelope.Results {
		u, _ := entry["url"].(string)
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || seen[u] || !filters.matches(u) {
			continue
		}
		seen[u] = true
		str := func(k string) string { s, _ := entry[k].(string); return collapseWS(s) }
		snippet := str("snippet")
		if snippet == "" {
			snippet = str("description")
		}
		title := str("title")
		if title == "" {
			title = "Source " + strconv.Itoa(len(results)+1)
		}
		results = append(results, SearchResult{Title: title, URL: u, Snippet: textLimit(snippet, 2000)})
		if len(results) >= numResults {
			break
		}
	}
	return &SearchResponse{Answer: sourceLines(results), Results: results}, nil
}

// ---------------------------------------------------------------- Firecrawl (search + fetch)

func IsFirecrawlAvailable() bool {
	base, err := extraBase("firecrawlBaseUrl", "FIRECRAWL_BASE_URL", "")
	return err == nil && base != ""
}

func firecrawlConfig() (base, version, apiKey string, fresh bool, err error) {
	base, err = extraBase("firecrawlBaseUrl", "FIRECRAWL_BASE_URL", "")
	if err != nil {
		return
	}
	version = "v2"
	if v, ok := os.LookupEnv("FIRECRAWL_API_VERSION"); ok && strings.TrimSpace(v) != "" {
		version = strings.ToLower(strings.TrimSpace(v))
	} else if v, ok := configAny("firecrawlApiVersion").(string); ok && strings.TrimSpace(v) != "" {
		version = strings.ToLower(strings.TrimSpace(v))
	}
	if version != "v1" && version != "v2" {
		err = fmt.Errorf("Unsupported Firecrawl API version %q. Supported versions: v1, v2", version)
		return
	}
	if v, ok := os.LookupEnv("FIRECRAWL_FRESH_SCRAPE"); ok {
		fresh = v == "1" || strings.EqualFold(v, "true")
	} else if b, ok := configAny("firecrawlFreshScrape").(bool); ok {
		fresh = b
	}
	if env := strings.TrimSpace(os.Getenv("FIRECRAWL_API_KEY")); env != "" {
		apiKey = env
	} else {
		apiKey, _ = resolveProviderCredential(context.Background(), "Firecrawl", "firecrawlApiKey", "FIRECRAWL_API_KEY")
	}
	return
}

func firecrawlRequest(ctx context.Context, parent context.Context, apiKey, base, version, endpoint string, body map[string]any) (map[string]any, error) {
	if base == "" {
		return nil, fmt.Errorf("Firecrawl base URL not configured. Either:\n  1. Set firecrawlBaseUrl in %s\n  2. Set FIRECRAWL_BASE_URL environment variable", ConfigPath())
	}
	headers := http.Header{}
	if apiKey != "" {
		headers.Set("Authorization", "Bearer "+apiKey)
	}
	tctx, cancel := withTimeout(ctx, 60*time.Second)
	defer cancel()
	text, status, err := postJSONResponse(tctx, parent, base+"/"+version+"/"+endpoint, apiKey, body, headers, []string{"Authorization"})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("Firecrawl %s error %d: %s", endpoint, status, slice300(RedactCredential(text, apiKey)))
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		return nil, fmt.Errorf("Firecrawl %s returned invalid JSON: %v", endpoint, err)
	}
	if ok, present := env["success"].(bool); present && !ok {
		reason, _ := env["error"].(string)
		if strings.TrimSpace(reason) == "" {
			reason = "unknown error"
		}
		return nil, fmt.Errorf("Firecrawl %s unsuccessful: %s", endpoint, RedactCredential(reason, apiKey))
	} else if !present {
		return nil, fmt.Errorf("Firecrawl %s returned an unexpected response shape", endpoint)
	}
	return env, nil
}

// SearchWithFirecrawl queries Firecrawl's search endpoint.
func SearchWithFirecrawl(ctx context.Context, query string, o SearchOptions) (*SearchResponse, error) {
	base, version, apiKey, fresh, err := firecrawlConfig()
	if err != nil {
		return nil, err
	}
	numResults := NormalizeSearchResultCount(o.NumResults)
	filters := normalizeDomainFilters(o.DomainFilter)
	body := map[string]any{"query": query, "limit": numResults, "sources": []string{"web"}}
	if len(filters.allowed) > 0 {
		body["includeDomains"] = filters.allowed
	} else if len(filters.blocked) > 0 {
		body["excludeDomains"] = filters.blocked
	}
	if tbs := map[string]string{"day": "qdr:d", "week": "qdr:w", "month": "qdr:m", "year": "qdr:y"}[o.RecencyFilter]; tbs != "" {
		body["tbs"] = tbs
	}
	if o.IncludeContent {
		scrape := map[string]any{"formats": []string{"markdown"}, "onlyMainContent": true}
		if !fresh {
			scrape["lockdown"] = true
		}
		body["scrapeOptions"] = scrape
	}
	env, err := firecrawlRequest(ctx, ctx, apiKey, base, version, "search", body)
	if err != nil {
		return nil, err
	}
	data := env["data"]
	web, _ := data.(map[string]any)["web"].([]any)
	if web == nil {
		if arr, ok := data.([]any); ok {
			web = arr
		} else {
			return nil, fmt.Errorf("Firecrawl search returned an unexpected web result shape")
		}
	}
	results := []SearchResult{}
	resp := &SearchResponse{}
	seen := map[string]bool{}
	for _, raw := range web {
		item, _ := raw.(map[string]any)
		if item == nil {
			continue
		}
		str := func(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }
		meta, _ := item["metadata"].(map[string]any)
		u := str(item["url"])
		if u == "" && meta != nil {
			u = str(meta["sourceURL"])
			if u == "" {
				u = str(meta["url"])
			}
		}
		if u == "" || seen[u] || !filters.matches(u) {
			continue
		}
		seen[u] = true
		title := str(item["title"])
		if title == "" && meta != nil {
			title = str(meta["title"])
		}
		if title == "" {
			title = u
		}
		snippet := str(item["description"])
		if snippet == "" {
			snippet = str(item["snippet"])
		}
		if snippet == "" && meta != nil {
			snippet = str(meta["description"])
		}
		results = append(results, SearchResult{Title: title, URL: u, Snippet: snippet})
		if md := str(item["markdown"]); md != "" {
			resp.InlineContent = append(resp.InlineContent, ExtractedContent{URL: u, Title: title, Content: md})
		}
		if len(results) >= numResults {
			break
		}
	}
	resp.Results = results
	resp.Answer = sourceLines(results)
	if !o.IncludeContent {
		resp.InlineContent = nil
	}
	return resp, nil
}

func firecrawlExtract(ctx context.Context, rawURL string, timeoutMs int64, o ExtractOptions) (*ExtractedContent, error) {
	base, version, apiKey, fresh, err := firecrawlConfig()
	if err != nil {
		return nil, err
	}
	if base == "" {
		return nil, fmt.Errorf("Firecrawl base URL not configured")
	}
	body := map[string]any{"url": rawURL, "formats": []string{"markdown"}, "onlyMainContent": true}
	if !fresh {
		body["lockdown"] = true
	}
	env, err := firecrawlRequest(ctx, ctx, apiKey, base, version, "scrape", body)
	if err != nil {
		return nil, err
	}
	data, _ := env["data"].(map[string]any)
	if data == nil {
		return nil, fmt.Errorf("Firecrawl scrape returned an unexpected data shape")
	}
	md, ok := data["markdown"].(string)
	if !ok {
		return nil, fmt.Errorf("Firecrawl scrape returned markdown in an unexpected shape")
	}
	meta, _ := data["metadata"].(map[string]any)
	if status, ok := meta["statusCode"].(float64); ok && status >= 400 {
		return nil, fmt.Errorf("Firecrawl got HTTP %d from the site", int(status))
	}
	content := strings.TrimSpace(md)
	if content == "" {
		return nil, nil
	}
	title, _ := data["title"].(string)
	if strings.TrimSpace(title) == "" && meta != nil {
		title, _ = meta["title"].(string)
	}
	return &ExtractedContent{URL: rawURL, Title: strings.TrimSpace(title), Content: content}, nil
}

func crawl4aiExtract(ctx context.Context, rawURL string, o ExtractOptions) (*ExtractedContent, error) {
	base, err := extraBase("crawl4aiBaseUrl", "CRAWL4AI_BASE_URL", "")
	if err != nil {
		return nil, err
	}
	if base == "" {
		return nil, fmt.Errorf("Crawl4AI base URL not configured")
	}
	token, _ := resolveProviderCredential(ctx, "Crawl4AI", "crawl4aiApiToken", "CRAWL4AI_API_TOKEN")
	headers := http.Header{}
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	tctx, cancel := withTimeout(ctx, 60*time.Second)
	defer cancel()
	text, status, err := postJSONResponse(tctx, ctx, base+"/md", token, map[string]any{"url": rawURL, "f": "fit"}, headers, []string{"Authorization"})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("Crawl4AI md error %d: %s", status, slice300(RedactCredential(text, token)))
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		return nil, fmt.Errorf("Crawl4AI md returned invalid JSON")
	}
	ok, present := env["success"].(bool)
	if !present {
		return nil, fmt.Errorf("Crawl4AI md returned an unexpected response shape")
	}
	if !ok {
		detail, _ := env["error"].(string)
		if detail == "" {
			detail, _ = env["detail"].(string)
		}
		if strings.TrimSpace(detail) == "" {
			detail = "unknown error"
		}
		return nil, fmt.Errorf("Crawl4AI md unsuccessful: %s", RedactCredential(strings.TrimSpace(detail), token))
	}
	md, ok := env["markdown"].(string)
	if !ok {
		return nil, fmt.Errorf("Crawl4AI md returned markdown in an unexpected shape")
	}
	content := strings.TrimSpace(md)
	if content == "" {
		return nil, nil
	}
	return &ExtractedContent{URL: rawURL, Content: content}, nil
}
