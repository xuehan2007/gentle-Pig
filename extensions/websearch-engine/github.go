package websearch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// GitHub extraction via the REST API (replaces the original's gh CLI / GraphQL paths while
// keeping the same routing: repo root, blob, tree, issue, pull request and PR subpages).
// GITHUB_TOKEN or GH_TOKEN raises the anonymous 60 req/h limit.

const githubAPIBase = "https://api.github.com"

var (
	ghTokenOnce sync.Once
	ghTokenVal  string
)

// githubToken reads GITHUB_TOKEN / GH_TOKEN, falling back to the local `gh auth token`.
func githubToken() string {
	if v := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("GH_TOKEN")); v != "" {
		return v
	}
	ghTokenOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output(); err == nil {
			ghTokenVal = strings.TrimSpace(string(out))
		}
	})
	return ghTokenVal
}

func githubAuthHeaders(accept string) http.Header {
	h := http.Header{"Accept": {accept}, "User-Agent": {"pi-web-access"}, "X-GitHub-Api-Version": {"2022-11-28"}}
	if token := githubToken(); token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

func githubAPIGet(ctx context.Context, apiURL, accept string) ([]byte, int, error) {
	resp, err := FetchWithCredentialRedirects(ctx, apiURL, RequestInit{Method: "GET", Header: githubAuthHeaders(accept)}, []string{"Authorization"})
	if err != nil {
		return nil, 0, err
	}
	body, err := readBody(resp)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return []byte(body), resp.StatusCode, nil
}

func ghFirst(v any, keys ...string) string {
	m, _ := v.(map[string]any)
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func ghNumber(v any, key string) string {
	if m, ok := v.(map[string]any); ok {
		if n, ok := m[key].(float64); ok {
			return strconv.FormatInt(int64(n), 10)
		}
	}
	return ""
}

func ghLabels(v any) string {
	m, _ := v.(map[string]any)
	arr, _ := m["labels"].([]any)
	var names []string
	for _, raw := range arr {
		if s, ok := raw.(string); ok {
			names = append(names, s)
		} else if lm, ok := raw.(map[string]any); ok {
			if n, ok := lm["name"].(string); ok {
				names = append(names, n)
			}
		}
	}
	return strings.Join(names, ", ")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "\n…[truncated]"
}

func ghCloneConfig() (enabled bool, base string, timeout time.Duration, maxMB int) {
	enabled = true
	base = filepath.Join(os.TempDir(), "gentle-pig-github-repos")
	timeout = 30 * time.Second
	maxMB = 200
	root, err := readLenientConfig()
	if err != nil || root == nil {
		return
	}
	raw, ok := root["githubClone"].(map[string]any)
	if !ok {
		return
	}
	if b, ok := raw["enabled"].(bool); ok {
		enabled = b
	}
	if s, ok := raw["path"].(string); ok && strings.TrimSpace(s) != "" {
		base = s
	}
	if f, ok := raw["timeoutSeconds"].(float64); ok && f > 0 {
		timeout = time.Duration(f * float64(time.Second))
	}
	if f, ok := raw["maxRepoSizeMB"].(float64); ok && f > 0 {
		maxMB = int(f)
	}
	return
}

func sanitizePathPart(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func extractGitHubClone(ctx context.Context, rawURL, owner, repo string, segments []string) (*ExtractedContent, bool) {
	enabled, base, timeout, _ := ghCloneConfig()
	if !enabled {
		return nil, false
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, false
	}
	ref := ""
	filePath := ""
	if len(segments) >= 4 && (segments[2] == "blob" || segments[2] == "tree") {
		ref = segments[3]
	}
	if len(segments) >= 5 && segments[2] == "blob" {
		filePath = strings.Join(segments[4:], "/")
	}
	dirName := owner + "-" + repo
	if ref != "" && ref != "main" && ref != "master" {
		dirName += "-" + sanitizePathPart(ref)
	}
	target := filepath.Join(base, dirName)
	already := false
	if st, err := os.Stat(filepath.Join(target, ".git")); err == nil && st.IsDir() {
		already = true
	}
	if !already {
		if err := os.MkdirAll(base, 0o755); err != nil {
			return nil, false
		}
		_ = os.RemoveAll(target)
		cloneURL := "https://github.com/" + owner + "/" + repo + ".git"
		args := []string{"clone", "--depth", "1", "--single-branch"}
		if ref != "" {
			args = append(args, "--branch", ref)
		}
		args = append(args, cloneURL, target)
		cctx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(cctx, gitBin, args...)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		_, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			_ = os.RemoveAll(target)
			// Retry with the default branch when the ref was a commit SHA or tag.
			if ref != "" {
				args2 := []string{"clone", "--depth", "1", "--single-branch", cloneURL, target}
				cctx2, cancel2 := context.WithTimeout(ctx, timeout)
				cmd2 := exec.CommandContext(cctx2, gitBin, args2...)
				cmd2.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
				_, err2 := cmd2.CombinedOutput()
				cancel2()
				if err2 != nil {
					_ = os.RemoveAll(target)
					return nil, false
				}
			} else {
				return nil, false
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s/%s\n\n", owner, repo)
	fmt.Fprintf(&b, "Repository cloned to: `%s`\n", target)
	fmt.Fprintf(&b, "URL: %s\n", rawURL)
	if filePath != "" {
		filePath = filepath.Join(target, filepath.FromSlash(filePath))
		if data, err := os.ReadFile(filePath); err == nil {
			fmt.Fprintf(&b, "\n## File: %s\n\n```\n%s\n```\n", filePath, truncateRunes(string(data), 120000))
			return &ExtractedContent{URL: rawURL, Title: owner + "/" + repo, Content: b.String()}, true
		}
	}
	// README
	for _, name := range []string{"README.md", "readme.md", "README.MD", "README", "README.rst", "README.txt"} {
		if data, err := os.ReadFile(filepath.Join(target, name)); err == nil && strings.TrimSpace(string(data)) != "" {
			b.WriteString("\n## README\n\n")
			b.WriteString(truncateRunes(string(data), 100000))
			b.WriteString("\n")
			break
		}
	}
	// File tree (bounded)
	var files []string
	_ = filepath.Walk(target, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(target, path)
		if rerr != nil {
			return nil
		}
		if rel == "." {
			return nil
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		if len(files) >= 300 {
			return filepath.SkipAll
		}
		return nil
	})
	if len(files) > 0 {
		b.WriteString("\n## Files\n\n")
		for _, f := range files {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	return &ExtractedContent{URL: rawURL, Title: owner + "/" + repo, Content: b.String()}, true
}

// extractGitHubURL handles a GitHub URL recognised by isGitHubRepoURL/isGitHubIssuePRURL.
// It returns (nil, false) when the API call fails so the caller can fall back to a plain fetch.
func extractGitHubURL(ctx context.Context, rawURL string) (*ExtractedContent, bool) {
	segments := githubSegments(rawURL)
	if len(segments) < 2 {
		return nil, false
	}
	owner := segments[0]
	repo := strings.TrimSuffix(segments[1], ".git")
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	api := githubAPIBase + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)

	if isGitHubIssuePRURL(rawURL) && len(segments) >= 4 {
		route := strings.ToLower(segments[2])
		number := segments[3]
		issueBody, status, err := githubAPIGet(tctx, api+"/issues/"+number, "application/vnd.github+json")
		if err != nil || status < 200 || status > 299 {
			return nil, false
		}
		var issue map[string]any
		if json.Unmarshal(issueBody, &issue) != nil {
			return nil, false
		}
		title, _ := issue["title"].(string)
		body, _ := issue["body"].(string)
		state, _ := issue["state"].(string)
		author := ghFirst(issue["user"], "login")
		created, _ := issue["created_at"].(string)
		htmlURL, _ := issue["html_url"].(string)
		if htmlURL == "" {
			htmlURL = rawURL
		}
		kind := "Issue"
		if route == "pull" || issue["pull_request"] != nil {
			kind = "Pull Request"
			if pullBody, pstatus, perr := githubAPIGet(tctx, api+"/pulls/"+number, "application/vnd.github+json"); perr == nil && pstatus >= 200 && pstatus <= 299 {
				var pr map[string]any
				if json.Unmarshal(pullBody, &pr) == nil {
					if b, _ := pr["body"].(string); strings.TrimSpace(b) != "" {
						body = b
					}
					if t, _ := pr["title"].(string); t != "" {
						title = t
					}
				}
			}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "# %s #%s: %s\n\n", kind, number, title)
		fmt.Fprintf(&b, "URL: %s\nState: %s\nAuthor: %s\nCreated: %s\n", htmlURL, state, author, created)
		if labels := ghLabels(issue); labels != "" {
			fmt.Fprintf(&b, "Labels: %s\n", labels)
		}
		b.WriteString("\n## Description\n\n")
		if strings.TrimSpace(body) == "" {
			b.WriteString("_(empty)_")
		} else {
			b.WriteString(body)
		}
		if commentsBody, cstatus, cerr := githubAPIGet(tctx, api+"/issues/"+number+"/comments?per_page=50", "application/vnd.github+json"); cerr == nil && cstatus >= 200 && cstatus <= 299 {
			var comments []map[string]any
			if json.Unmarshal(commentsBody, &comments) == nil && len(comments) > 0 {
				fmt.Fprintf(&b, "\n\n## Comments (%d)\n", len(comments))
				for i, c := range comments {
					if i >= 15 {
						break
					}
					who := ghFirst(c["user"], "login")
					when, _ := c["created_at"].(string)
					text, _ := c["body"].(string)
					fmt.Fprintf(&b, "\n### %s (%s)\n\n%s\n", who, when, truncateRunes(text, 1500))
				}
			}
		}
		sub := ""
		if len(segments) > 4 {
			sub = strings.ToLower(segments[4])
		}
		if sub == "files" && route == "pull" {
			if fb, fs, fe := githubAPIGet(tctx, api+"/pulls/"+number+"/files?per_page=100", "application/vnd.github+json"); fe == nil && fs >= 200 && fs <= 299 {
				var files []map[string]any
				if json.Unmarshal(fb, &files) == nil && len(files) > 0 {
					b.WriteString("\n\n## Changed Files\n")
					for _, f := range files {
						fn, _ := f["filename"].(string)
						add, _ := f["additions"].(float64)
						del, _ := f["deletions"].(float64)
						st, _ := f["status"].(string)
						fmt.Fprintf(&b, "- %s (%s, +%d/-%d)\n", fn, st, int(add), int(del))
					}
				}
			}
		}
		return &ExtractedContent{URL: rawURL, Title: title, Content: b.String()}, true
	}

	if !isGitHubRepoURL(rawURL) {
		return nil, false
	}
	if r, ok := extractGitHubClone(ctx, rawURL, owner, repo, segments); ok {
		return r, true
	}
	repoBody, status, err := githubAPIGet(tctx, api, "application/vnd.github+json")
	if err != nil || status < 200 || status > 299 {
		return nil, false
	}
	var info map[string]any
	if json.Unmarshal(repoBody, &info) != nil {
		return nil, false
	}
	var b strings.Builder
	name, _ := info["full_name"].(string)
	desc, _ := info["description"].(string)
	htmlURL, _ := info["html_url"].(string)
	if htmlURL == "" {
		htmlURL = rawURL
	}
	fmt.Fprintf(&b, "# %s\n\nURL: %s\n", name, htmlURL)
	if desc != "" {
		fmt.Fprintf(&b, "Description: %s\n", desc)
	}
	lang, _ := info["language"].(string)
	stars, _ := info["stargazers_count"].(float64)
	defBranch, _ := info["default_branch"].(string)
	fmt.Fprintf(&b, "Language: %s | Stars: %d | Default branch: %s\n", lang, int(stars), defBranch)

	ref := ""
	if len(segments) >= 4 && (segments[2] == "blob" || segments[2] == "tree") {
		ref = segments[3]
	}
	if len(segments) >= 5 && segments[2] == "blob" {
		path := strings.Join(segments[4:], "/")
		u := api + "/contents/" + strings.TrimLeft(url.PathEscape(path), "/")
		if ref != "" {
			u += "?ref=" + url.QueryEscape(ref)
		}
		// path escaping keeps slashes
		u = strings.ReplaceAll(u, "%2F", "/")
		content, cstatus, cerr := githubAPIGet(tctx, u, "application/vnd.github.raw")
		if cerr != nil || cstatus < 200 || cstatus > 299 {
			return nil, false
		}
		fmt.Fprintf(&b, "\n## File: %s (ref %s)\n\n```\n%s\n```\n", path, ref, truncateRunes(string(content), 120000))
		return &ExtractedContent{URL: rawURL, Title: name + " – " + path, Content: b.String()}, true
	}
	if len(segments) >= 4 && segments[2] == "tree" {
		u := api + "/git/trees/" + url.PathEscape(ref) + "?recursive=1"
		treeBody, tstatus, terr := githubAPIGet(tctx, u, "application/vnd.github+json")
		if terr == nil && tstatus >= 200 && tstatus <= 299 {
			var tree struct {
				Tree []struct {
					Path string `json:"path"`
					Type string `json:"type"`
				} `json:"tree"`
			}
			if json.Unmarshal(treeBody, &tree) == nil {
				b.WriteString("\n## Files\n\n")
				for i, e := range tree.Tree {
					if i >= 300 {
						fmt.Fprintf(&b, "... (%d more)\n", len(tree.Tree)-i)
						break
					}
					fmt.Fprintf(&b, "- %s%s\n", e.Path, map[string]string{"tree": "/", "blob": ""}[e.Type])
				}
			}
		}
	}
	readmeBody, rstatus, rerr := githubAPIGet(tctx, api+"/readme", "application/vnd.github.raw")
	if rerr == nil && rstatus >= 200 && rstatus <= 299 && strings.TrimSpace(string(readmeBody)) != "" {
		b.WriteString("\n## README\n\n")
		b.WriteString(truncateRunes(string(readmeBody), 100000))
	}
	return &ExtractedContent{URL: rawURL, Title: name, Content: b.String()}, true
}
