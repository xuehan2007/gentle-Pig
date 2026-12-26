package websearch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Port of anysearch.ts: keyless anonymous search with optional ANYSEARCH_API_KEY.

const anysearchAPIURL = "https://api.anysearch.com/v1/search"

// IsAnySearchAvailable is always true: the public endpoint needs no key.
func IsAnySearchAvailable() bool { return true }

// SearchWithAnySearch queries AnySearch's search API.
func SearchWithAnySearch(ctx context.Context, query string, o SearchOptions) (*SearchResponse, error) {
	base, err := extraBase("anysearchBaseUrl", "ANYSEARCH_BASE_URL", anysearchAPIURL)
	if err != nil {
		return nil, err
	}
	if base == "" {
		base = anysearchAPIURL
	}
	apiKey, err := resolveProviderCredential(ctx, "AnySearch", "anysearchApiKey", "ANYSEARCH_API_KEY")
	if err != nil {
		return nil, err
	}
	numResults := NormalizeSearchResultCount(o.NumResults)
	if numResults > 10 {
		numResults = 10
	}
	body := map[string]any{"query": query, "max_results": numResults}
	headers := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}}
	if apiKey != "" {
		headers.Set("Authorization", "Bearer "+apiKey)
	}
	tctx, cancel := withTimeout(ctx, searxngTimeout)
	defer cancel()
	text, status, err := postJSONResponse(tctx, ctx, base, apiKey, body, headers, []string{"Authorization"})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("AnySearch API error %d: %s", status, slice300(RedactCredential(text, apiKey)))
	}
	var env struct {
		Code any `json:"code"`
		Data struct {
			Results []struct {
				Title   string `json:"title"`
				URL     string `json:"url"`
				Snippet string `json:"snippet"`
				Content string `json:"content"`
			} `json:"results"`
			Metadata map[string]any `json:"metadata"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		return nil, fmt.Errorf("AnySearch API returned invalid JSON: %v", err)
	}
	if code, ok := env.Code.(float64); !ok || code != 0 {
		return nil, fmt.Errorf("AnySearch API returned invalid response: expected code 0")
	}
	if env.Data.Results == nil {
		return nil, fmt.Errorf("AnySearch API returned invalid response: expected data.results array")
	}
	filters := normalizeDomainFilters(o.DomainFilter)
	results := []SearchResult{}
	resp := &SearchResponse{}
	for _, item := range env.Data.Results {
		if item.URL == "" || !filters.matches(item.URL) {
			continue
		}
		title := item.Title
		if strings.TrimSpace(title) == "" {
			title = "Source " + strconv.Itoa(len(results)+1)
		}
		results = append(results, SearchResult{Title: title, URL: item.URL, Snippet: item.Snippet})
		if o.IncludeContent && strings.TrimSpace(item.Content) != "" {
			resp.InlineContent = append(resp.InlineContent, ExtractedContent{URL: item.URL, Title: title, Content: item.Content})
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
