package websearch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Custom fetch providers configured in web-search.json:
//
//	"customFetchProviders": {
//	  "myhttp": {"url": "http://127.0.0.1:9000/fetch", "apiKey": "optional", "headers": {"X-Foo": "bar"}},
//	  "mycli":  {"command": ["my-tool", "--markdown"], "timeoutSeconds": 60}
//	}
//
// Select them in fetchRouting.providers as "custom:<name>".

func customFetchProviderConfig(name string) (map[string]any, bool) {
	root, err := readLenientConfig()
	if err != nil || root == nil {
		return nil, false
	}
	raw, ok := root["customFetchProviders"].(map[string]any)
	if !ok {
		return nil, false
	}
	cfg, ok := raw[name].(map[string]any)
	return cfg, ok && cfg != nil
}

func customFetchProviderNames() []string {
	root, err := readLenientConfig()
	if err != nil || root == nil {
		return nil
	}
	raw, ok := root["customFetchProviders"].(map[string]any)
	if !ok {
		return nil
	}
	var names []string
	for k := range raw {
		names = append(names, k)
	}
	return names
}

func customFetchProvider(ctx context.Context, name, rawURL string, timeoutMs int64) (*ExtractedContent, error) {
	cfg, ok := customFetchProviderConfig(name)
	if !ok {
		return nil, fmt.Errorf("custom fetch provider %q is not configured in %s", name, ConfigPath())
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond
	if sec, ok := cfg["timeoutSeconds"].(float64); ok && sec > 0 {
		timeout = time.Duration(sec * float64(time.Second))
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if cmdRaw, present := cfg["command"]; present && cmdRaw != nil {
		argv, err := customCommandArgv(cmdRaw)
		if err != nil {
			return nil, err
		}
		if len(argv) == 0 {
			return nil, fmt.Errorf("custom fetch provider %q has an empty command", name)
		}
		argv = append(argv, rawURL)
		cmd := exec.CommandContext(tctx, argv[0], argv[1:]...)
		if envMap, ok := cfg["env"].(map[string]any); ok {
			env := os.Environ()
			for k, v := range envMap {
				if s, ok := v.(string); ok {
					env = append(env, k+"="+s)
				}
			}
			cmd.Env = env
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("custom fetch provider %q failed: %v: %s", name, err, slice300(string(out)))
		}
		content := strings.TrimSpace(string(out))
		if content == "" {
			return nil, fmt.Errorf("custom fetch provider %q returned empty output", name)
		}
		return &ExtractedContent{URL: rawURL, Content: content}, nil
	}
	endpoint, _ := cfg["url"].(string)
	if strings.TrimSpace(endpoint) == "" {
		return nil, fmt.Errorf("custom fetch provider %q needs a \"url\" or \"command\"", name)
	}
	apiKey, _ := cfg["apiKey"].(string)
	headers := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/markdown, text/plain"}
	if hm, ok := cfg["headers"].(map[string]any); ok {
		for k, v := range hm {
			if s, ok := v.(string); ok {
				headers[k] = s
			}
		}
	}
	if apiKey != "" {
		headers["Authorization"] = "Bearer " + apiKey
	}
	body := map[string]any{"url": rawURL}
	if t, ok := cfg["timeoutSeconds"].(float64); ok {
		body["timeoutSeconds"] = t
	}
	payload, _ := json.Marshal(body)
	reqHeaders := http.Header{}
	for k, v := range headers {
		reqHeaders.Set(k, v)
	}
	resp, err := FetchWithCredentialRedirects(tctx, endpoint, RequestInit{Method: "POST", Header: reqHeaders, Body: payload}, []string{"Authorization"})
	if err != nil {
		return nil, err
	}
	text, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("custom fetch provider %q error %d: %s", name, resp.StatusCode, slice300(RedactCredential(text, apiKey)))
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, fmt.Errorf("custom fetch provider %q returned empty response", name)
	}
	var parsed struct {
		Content string `json:"content"`
		Markdown string `json:"markdown"`
		Title   string `json:"title"`
		URL     string `json:"url"`
	}
	if strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &parsed) == nil {
		content := firstNonEmpty(parsed.Content, parsed.Markdown)
		if content != "" {
			u := rawURL
			if strings.TrimSpace(parsed.URL) != "" {
				u = parsed.URL
			}
			return &ExtractedContent{URL: u, Title: strings.TrimSpace(parsed.Title), Content: content}, nil
		}
	}
	return &ExtractedContent{URL: rawURL, Content: trimmed}, nil
}

func customCommandArgv(raw any) ([]string, error) {
	switch v := raw.(type) {
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			return nil, nil
		}
		return []string{v}, nil
	case []any:
		var argv []string
		for _, x := range v {
			s, ok := x.(string)
			if !ok {
				return nil, fmt.Errorf("custom command entries must be strings")
			}
			argv = append(argv, s)
		}
		return argv, nil
	default:
		return nil, fmt.Errorf("custom command must be a string or array of strings")
	}
}

