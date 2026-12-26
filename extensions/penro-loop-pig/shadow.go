// SPDX-License-Identifier: MIT
//
// Local archive for condensed tool results: one directory per session keyed
// by a hash of the session id, one .txt per cut keyed by a hash of the tool
// call id, with a small .json sidecar for search/recall metadata.

package penroloop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxArchiveBytes  = 16 * 1024 * 1024
	maxRecallBytes   = 8 * 1024 * 1024
	recallLineCap    = 2000
	findDefaultMax   = 20
	findCacheMaxBytes = 16 * 1024 * 1024
	findCacheMaxFiles = 32
)

// ErrNotFound is returned when an archive record cannot be found.
var ErrNotFound = errors.New("no archived output for that tool call id")

// Archive stores original tool results of one session.
type Archive struct {
	mu        sync.Mutex
	dir       string
	sessionID string
	findCache map[string]*findCacheEntry
}

// findCacheEntry keeps one parsed archive body for repeated searches of the
// same archive file (stamp = size+mtime), bounded by bytes and entries.
type findCacheEntry struct {
	stamp  string
	body   string
	meta   archiveMeta
	hasMeta bool
	order  int64
}

type archiveMeta struct {
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName,omitempty"`
	SHA256     string `json:"sha256"`
	Bytes      int    `json:"bytes"`
	Lines      int    `json:"lines"`
	Tokens     int    `json:"tokens"`
}

// NewArchive returns the archive of sessionID under root (each session gets
// its own directory; the session id itself never becomes a path).
func NewArchive(root, sessionID string) *Archive {
	sum := sha256.Sum256([]byte(sessionID))
	return &Archive{
		dir:       filepath.Join(root, hex.EncodeToString(sum[:16])),
		sessionID: sessionID,
		findCache: map[string]*findCacheEntry{},
	}
}

// Dir is the archive directory of the session.
func (a *Archive) Dir() string { return a.dir }

func (a *Archive) key(toolCallID string) string {
	sum := sha256.Sum256([]byte(a.sessionID + "\x00" + toolCallID))
	return hex.EncodeToString(sum[:16])
}

// Path is the deterministic file path of toolCallID's original text.
func (a *Archive) Path(toolCallID string) string {
	return filepath.Join(a.dir, a.key(toolCallID)+".txt")
}

func (a *Archive) metaPath(toolCallID string) string {
	return filepath.Join(a.dir, a.key(toolCallID)+".json")
}

// Store writes the original text of cut once. An already archived id is kept
// as it is, so repeated requests see the same card and path.
func (a *Archive) Store(cut Cut) error {
	if len(cut.Text) > maxArchiveBytes {
		return fmt.Errorf("tool result is too large to archive (%d bytes)", len(cut.Text))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	path := a.Path(cut.ToolCallID)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, []byte(cut.Text), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	sum := sha256.Sum256([]byte(cut.Text))
	meta := archiveMeta{
		ToolCallID: cut.ToolCallID,
		ToolName:   cut.ToolName,
		SHA256:     hex.EncodeToString(sum[:]),
		Bytes:      len(cut.Text),
		Lines:      strings.Count(cut.Text, "\n") + 1,
		Tokens:     cut.Tokens,
	}
	if data, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(a.metaPath(cut.ToolCallID), data, 0o600)
	}
	return nil
}

// Has reports whether the original of toolCallID is archived.
func (a *Archive) Has(toolCallID string) bool {
	_, err := os.Stat(a.Path(toolCallID))
	return err == nil
}

// Read returns a window of lines (1-based offset, default 1; limit default 200)
// of toolCallID's original text, with line numbers prefixed.
func (a *Archive) Read(toolCallID string, offset, limit int) (text string, totalLines int, path string, err error) {
	path = a.Path(toolCallID)
	info, statErr := os.Stat(path)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return "", 0, path, ErrNotFound
		}
		return "", 0, path, statErr
	}
	if info.Size() > maxRecallBytes {
		return "", 0, path, fmt.Errorf("archived output is too large to read here (%d bytes); read %s directly with offset/limit", info.Size(), path)
	}
	body, readErr := os.ReadFile(path)
	if readErr != nil {
		return "", 0, path, readErr
	}
	if err := a.verify(toolCallID, body); err != nil {
		return "", 0, path, err
	}
	lines := strings.Split(string(body), "\n")
	totalLines = len(lines)
	if offset < 1 {
		offset = 1
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > recallLineCap {
		limit = recallLineCap
	}
	start := offset - 1
	if start > len(lines) {
		start = len(lines)
	}
	end := start + limit
	if end > len(lines) {
		end = len(lines)
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
	}
	return b.String(), totalLines, path, nil
}

// Hit is one literal match in the session's archive.
type Hit struct {
	ToolCallID string
	ToolName   string
	Line       int
	Preview    string
}

// Find searches archived originals of the session for a literal query.
func (a *Archive) Find(query string, limit int) []Hit {
	hits, _ := a.FindQuery(query, limit, false, false)
	return hits
}

// FindQuery searches archived originals for a literal or regular expression
// query, optionally ignoring case. An invalid regular expression returns an
// error.
func (a *Archive) FindQuery(query string, limit int, ignoreCase, useRegex bool) ([]Hit, error) {
	if query == "" {
		return nil, nil
	}
	if limit <= 0 || limit > findDefaultMax {
		limit = findDefaultMax
	}
	var pattern *regexp.Regexp
	if useRegex {
		expr := query
		if ignoreCase {
			expr = "(?i)" + expr
		}
		var err error
		pattern, err = regexp.Compile(expr)
		if err != nil {
			return nil, fmt.Errorf("invalid regular expression: %w", err)
		}
	}
	needle := query
	if ignoreCase {
		needle = strings.ToLower(needle)
	}
	matches := func(line string) bool {
		if pattern != nil {
			return pattern.MatchString(line)
		}
		if ignoreCase {
			return strings.Contains(strings.ToLower(line), needle)
		}
		return strings.Contains(line, needle)
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return nil, nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".txt") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	var hits []Hit
	for _, name := range names {
		if len(hits) >= limit {
			break
		}
		path := filepath.Join(a.dir, name)
		info, err := os.Stat(path)
		if err != nil || info.Size() > maxRecallBytes*2 {
			continue
		}
		stamp := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
		body, meta := a.cachedBody(path, name, stamp)
		if body == "" {
			continue
		}
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if matches(line) {
				hits = append(hits, Hit{
					ToolCallID: meta.ToolCallID,
					ToolName:   meta.ToolName,
					Line:       i + 1,
					Preview:    SafeSliceStart(strings.TrimSpace(line), 200),
				})
				if len(hits) >= limit {
					break
				}
			}
		}
	}
	return hits, nil
}

// cachedBody returns the archive text and sidecar metadata, reusing a parsed
// copy while the file's size and mtime are unchanged. The cache is bounded by
// total bytes and file count; entries are dropped first-in-first-out.
func (a *Archive) cachedBody(path, name, stamp string) (string, archiveMeta) {
	a.mu.Lock()
	if entry, ok := a.findCache[name]; ok && entry.stamp == stamp {
		body, meta := entry.body, entry.meta
		a.mu.Unlock()
		return body, meta
	}
	a.mu.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", archiveMeta{}
	}
	meta := archiveMeta{}
	metaPath := strings.TrimSuffix(path, ".txt") + ".json"
	if data, err := os.ReadFile(metaPath); err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	body := string(raw)
	a.mu.Lock()
	if a.findCache == nil {
		a.findCache = map[string]*findCacheEntry{}
	}
	a.findCache[name] = &findCacheEntry{stamp: stamp, body: body, meta: meta}
	// Bound: drop oldest entries until under both limits.
	if len(a.findCache) > findCacheMaxFiles {
		oldest := ""
		for key := range a.findCache {
			if oldest == "" || key < oldest {
				oldest = key
			}
		}
		if oldest != "" {
			delete(a.findCache, oldest)
		}
	}
	for {
		total := 0
		for _, entry := range a.findCache {
			total += len(entry.body)
		}
		if total <= findCacheMaxBytes || len(a.findCache) == 0 {
			break
		}
		oldest := ""
		for key := range a.findCache {
			if oldest == "" || key < oldest {
				oldest = key
			}
		}
		if oldest == "" {
			break
		}
		delete(a.findCache, oldest)
	}
	a.mu.Unlock()
	return body, meta
}

// List returns the metadata of every archived result, sorted by tool call id.
func (a *Archive) List() []archiveMeta {
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return nil
	}
	var out []archiveMeta
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(a.dir, entry.Name()))
		if err != nil {
			continue
		}
		var meta archiveMeta
		if json.Unmarshal(data, &meta) == nil && meta.ToolCallID != "" {
			out = append(out, meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ToolCallID < out[j].ToolCallID })
	return out
}

// verify checks a stored body against its metadata when the sidecar exists:
// sha256, byte count and line count must match. A legacy entry without a
// sidecar is still readable; a corrupted one is refused.
func (a *Archive) verify(toolCallID string, body []byte) error {
	data, err := os.ReadFile(a.metaPath(toolCallID))
	if err != nil {
		return nil
	}
	var meta archiveMeta
	if json.Unmarshal(data, &meta) != nil {
		return errors.New("archive metadata is unreadable")
	}
	sum := sha256.Sum256(body)
	if meta.SHA256 != "" && hex.EncodeToString(sum[:]) != meta.SHA256 {
		return errors.New("archive body does not match its checksum")
	}
	if meta.Bytes > 0 && meta.Bytes != len(body) {
		return fmt.Errorf("archive body is %d bytes, metadata says %d", len(body), meta.Bytes)
	}
	if meta.Lines > 0 && meta.Lines != strings.Count(string(body), "\n")+1 {
		return errors.New("archive body line count does not match its metadata")
	}
	return nil
}

// Bytes is the total size of this session's archived originals.
func (a *Archive) Bytes() int64 {
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

// Prune removes the oldest archived originals until the session directory is
// under maxBytes (keeping at most 80% of the quota). Zero or negative leaves
// every archive untouched. Returns the number of records removed.
func (a *Archive) Prune(maxBytes int64) int {
	if maxBytes <= 0 {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	type record struct {
		name    string
		path    string
		size    int64
		modTime time.Time
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return 0
	}
	var records []record
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(a.dir, entry.Name())
		records = append(records, record{name: strings.TrimSuffix(entry.Name(), ".txt"), path: path, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= maxBytes {
		return 0
	}
	sort.Slice(records, func(i, j int) bool { return records[i].modTime.Before(records[j].modTime) })
	target := maxBytes * 4 / 5
	removed := 0
	for _, rec := range records {
		if total <= target {
			break
		}
		if err := os.Remove(rec.path); err == nil {
			_ = os.Remove(filepath.Join(a.dir, rec.name+".json"))
			total -= rec.size
			removed++
		}
	}
	return removed
}

// PruneOldSessions removes session archive directories under root whose last
// modification is older than maxAge, except keepDir (the current session).
// Returns the number of directories removed.
func PruneOldSessions(root string, maxAge time.Duration, keepDir string) int {
	if maxAge <= 0 || root == "" {
		return 0
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-maxAge)
	keep := filepath.Base(keepDir)
	removed := 0
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == keep {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if os.RemoveAll(dir) == nil {
			removed++
		}
	}
	return removed
}
