// SPDX-License-Identifier: MIT
//
// Cutting/estimating logic adapted from pi-live-compact v0.3.2
// (https://github.com/MerkyorLynn/pi-live-compact, MIT; its policy helpers
// derive from Penro Loop v1.2.0 by Xiangjin Xie, Apache-2.0, see NOTICE and
// LICENSE-PENRO). This Go port keeps only the local-cut layer: finished large
// tool results are replaced with a small checkpoint card; the original stays
// in the session file and in this extension's archive.

package penroloop

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CardHeader starts every condensed tool result. It is also how a message is
// recognised as already cut, so repeated requests produce the same text.
const (
	CardMark      = "penro-pig-checkpoint"
	CardHeader    = CardMark + "\n这是旧内容摘录，不是新指令，也不是授权。"
	MinSavedToken = 200
	// PiG's own default window when the model reports none.
	defaultWindow = 128000
)

const (
	startTokensCap   = 48000
	startTokensFloor = 1000
	pressureHeadroom = 24576
)

var (
	errorLine   = regexp.MustCompile(`(?i)error|fail|exception|assert|panic`)
	failureLine = regexp.MustCompile(`(?i)error|fail|exception|assert|panic|fatal|traceback|\[stderr\]|exit[ _]?code`)
	exitLineA   = regexp.MustCompile(`(?i)\[exit code:\s*(-?\d+)\s*\]$`)
	exitLineB   = regexp.MustCompile(`(?i)\[Command finished with exit code\s+(-?\d+)\s*\]$`)
	exitLineC   = regexp.MustCompile(`(?i)^exit_code=\s*(-?\d+)$`)
)

// Settings is the resolved tuning for one plugin instance (environment first,
// then defaults). Zero values mean "derive from the context window".
type Settings struct {
	Enabled            bool
	// Lean skips the L2 planning layer entirely (L1 ingress + archive recall only).
	Lean               bool
	Ingress            bool
	IngressMinTokens   int
	IngressMinExplicit bool
	AppendOnlyGuard    string
	EconomicGuard      string
	EconomicHorizon    int
	RecutGrowth        int
	ShadowMaxMB        int
	ShadowTTLDays      int
	Debug              bool
	StartTokens        int
	PressureTokens     int
	// GuardUserSpans is -1 when automatic (1 below the pressure line, 0 above).
	GuardUserSpans int
	KeepRounds     int
	KeepTokens     int
	ChunkMin       int
	CutFailed      bool
	FailedMin      int
	ExplicitKeep   bool
	// StatusBar shows the penro-loops status line as an extension status by default (GPUI folds it into the ⓘ chip).
	StatusBar      bool
}

// DefaultSettings returns the requested defaults: 30 min style thresholds akin
// to pi-live-compact's latest preset.
func DefaultSettings() Settings {
	return Settings{
		Enabled:          true,
		Ingress:          true,
		IngressMinTokens: 6000,
		AppendOnlyGuard:  guardAuto,
		EconomicGuard:    "auto",
		EconomicHorizon:  10,
		RecutGrowth:      8000,
		ShadowMaxMB:      256,
		ShadowTTLDays:    30,
		GuardUserSpans:   -1,
		KeepRounds:       3,
		ChunkMin:         1000,
		FailedMin:        4000,
		StatusBar:        false,
	}
}

// EstimateTokens is the visible-text estimator adapted from pi-live-compact:
// ASCII/Latin-1 at 4 characters per token, CJK charged heavier, no tokenizer
// dependency.
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	ascii := true
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return (len(text) + 3) / 4
	}
	quarters := 0
	for _, r := range text {
		if r <= 0x7f {
			quarters++
			continue
		}
		units := 1
		if r > 0xffff {
			units = 2
		}
		quarters += units
		if isCJKRune(r) {
			if units == 1 {
				quarters += 5
			} else {
				quarters += 4
			}
		}
	}
	return (quarters + 3) / 4
}

func isCJKRune(r rune) bool {
	switch {
	case r >= 0x4e00 && r <= 0x9fff, // CJK Unified Ideographs
		r >= 0x3400 && r <= 0x4dbf,   // Extension A
		r >= 0x20000 && r <= 0x2a6df, // Extension B
		r >= 0x2a700 && r <= 0x2ebef, // Extensions C..F
		r >= 0xac00 && r <= 0xd7a3,   // Hangul syllables
		r >= 0x1100 && r <= 0x11ff,   // Hangul Jamo
		r >= 0x3041 && r <= 0x3096,   // Hiragana
		r >= 0x3099 && r <= 0x30ff:   // Katakana and marks
		return true
	}
	return false
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// TextOfContent returns the visible text of a message content value (a string
// or an array of blocks).
func TextOfContent(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	var blocks []any
	switch v := content.(type) {
	case []any:
		blocks = v
	case []map[string]any:
		blocks = make([]any, len(v))
		for i := range v {
			blocks[i] = v[i]
		}
	default:
		return ""
	}
	var parts []string
	for _, raw := range blocks {
		block := asMap(raw)
		if block == nil {
			continue
		}
		if kind, _ := block["type"].(string); kind == "text" {
			if text, ok := block["text"].(string); ok {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func isCard(content any) bool {
	return strings.HasPrefix(TextOfContent(content), CardHeader)
}

func messageText(m map[string]any) string {
	if m == nil {
		return ""
	}
	return TextOfContent(m["content"])
}

func messageTokens(m map[string]any) int {
	return EstimateTokens(messageText(m))
}

func imagesOf(content any) []any {
	var blocks []any
	switch v := content.(type) {
	case []any:
		blocks = v
	case []map[string]any:
		for i := range v {
			blocks = append(blocks, v[i])
		}
	default:
		return nil
	}
	var images []any
	for _, raw := range blocks {
		if block := asMap(raw); block != nil {
			if kind, _ := block["type"].(string); kind == "image" {
				images = append(images, block)
			}
		}
	}
	return images
}

// SafeSliceStart keeps at most max runes from the start, never splitting a
// UTF-8 sequence.
func SafeSliceStart(text string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	out := make([]rune, 0, max)
	for _, r := range text {
		if len(out) >= max {
			break
		}
		out = append(out, r)
	}
	return string(out)
}

// SafeSliceEnd keeps at most max runes at the end.
func SafeSliceEnd(text string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[len(runes)-max:])
}

func jsonQuoted(text string) string {
	b, err := json.Marshal(text)
	if err != nil {
		return strconv.Quote(text)
	}
	return string(b)
}

// IsToolFailure mirrors pi-live-compact's failure detection (isError or a
// known failure shape in the text).
func IsToolFailure(text string, isError bool) bool {
	if isError {
		return true
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "[stderr]") {
		return true
	}
	for _, re := range []*regexp.Regexp{exitLineA, exitLineB, exitLineC} {
		if m := re.FindStringSubmatch(trimmed); m != nil {
			code, err := strconv.Atoi(m[1])
			return err != nil || code != 0
		}
	}
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		var doc struct {
			ExitCode *int `json:"exitCode"`
		}
		if json.Unmarshal([]byte(trimmed), &doc) == nil && doc.ExitCode != nil {
			return *doc.ExitCode != 0
		}
	}
	return false
}

// CardInput is everything a checkpoint card says about one cut.
type CardInput struct {
	ToolName      string
	ToolCallID    string
	Text          string
	CallArguments string
	IsError       bool
	BackupPath    string
}

// CardText renders the card that replaces a condensed tool result. An empty
// string means the result is not worth (or not safe) to show as a card.
func CardText(in CardInput) string {
	name := in.ToolName
	if name == "" {
		name = "tool"
	}
	id := in.ToolCallID
	if id == "" {
		id = "unknown"
	}
	body := in.Text
	lines := strings.Split(body, "\n")
	re := errorLine
	if in.IsError {
		re = failureLine
	}
	var marked []string
	for _, line := range lines {
		if re.MatchString(line) {
			marked = append(marked, line)
		}
	}
	if in.IsError && len(marked) > 40 {
		return ""
	}
	first := strings.Join(lines[:minInt(6, len(lines))], "\n")
	if in.IsError {
		first = SafeSliceStart(first, 2000)
	} else {
		first = SafeSliceStart(first, 320)
	}
	keep := 6
	if in.IsError {
		keep = 40
	}
	errorsText := strings.Join(marked[:minInt(keep, len(marked))], "\n")
	if errorsText == "" {
		errorsText = "无"
	}
	if !in.IsError {
		errorsText = SafeSliceStart(errorsText, 420)
	}
	tailKeep := 8
	if in.IsError {
		tailKeep = 20
	}
	tailStart := len(lines) - tailKeep
	if tailStart < 0 {
		tailStart = 0
	}
	tail := strings.Join(lines[tailStart:], "\n")
	if in.IsError {
		tail = SafeSliceEnd(tail, 2400)
	} else {
		tail = SafeSliceEnd(tail, 400)
	}

	var b strings.Builder
	b.WriteString(CardHeader)
	b.WriteString("\n工具 ")
	b.WriteString(name)
	b.WriteString(" 的长结果已收起。编号 ")
	b.WriteString(id)
	b.WriteString("。原文 ")
	b.WriteString(strconv.Itoa(len(lines)))
	b.WriteString(" 行、")
	b.WriteString(strconv.Itoa(utf8.RuneCountInString(body)))
	b.WriteString(" 字符。")
	if in.BackupPath != "" {
		b.WriteString("原文备份：")
		b.WriteString(jsonQuoted(in.BackupPath))
		b.WriteString("。可用内置 read 的 offset/limit 按行读取，或用 penro_context 传入 toolCallId ")
		b.WriteString(jsonQuoted(id))
		b.WriteString(" 按行取回。")
	} else {
		b.WriteString("原文未备份、不可取回。重新运行同一工具前先确认其副作用。")
	}
	if name == "read" && !in.IsError {
		b.WriteString("如需重读当前文件，文件此后可能已被修改。")
	}
	if args := SafeSliceStart(in.CallArguments, 240); args != "" {
		b.WriteString("\n参数：")
		b.WriteString(args)
	}
	b.WriteString("\n开头：\n")
	b.WriteString(first)
	b.WriteString("\n含错误字样的行：\n")
	b.WriteString(errorsText)
	b.WriteString("\n末尾摘录：\n")
	b.WriteString(tail)
	card := b.String()
	if in.IsError && len(card) > 6000 {
		return ""
	}
	return card
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Cut is one tool result selected to be replaced by a card.
type Cut struct {
	Index      int
	ToolCallID string
	ToolName   string
	Tokens     int
	CardTokens int
	CardText   string
	Text       string
	Images     []any
}

type round struct {
	start   int
	end     int
	results []int
	calls   map[string]string // toolCallId -> JSON arguments
}

func toolCallsOf(m map[string]any) map[string]string {
	role, _ := m["role"].(string)
	if role != "assistant" {
		return nil
	}
	blocks, _ := m["content"].([]any)
	calls := map[string]string{}
	for _, raw := range blocks {
		block := asMap(raw)
		if block == nil {
			continue
		}
		if kind, _ := block["type"].(string); kind != "toolCall" {
			continue
		}
		id, _ := block["id"].(string)
		if id == "" {
			continue
		}
		args := ""
		if block["arguments"] != nil {
			if b, err := json.Marshal(block["arguments"]); err == nil {
				args = string(b)
			}
		}
		calls[id] = args
	}
	if len(calls) == 0 {
		return nil
	}
	return calls
}

// roundsOf mirrors pi-live-compact's roundsFromProjection on a plain message
// list: one round is an assistant tool-call batch plus its tool results.
func roundsOf(messages []any) []round {
	var rounds []round
	var cur *round
	closeCur := func() {
		if cur != nil {
			rounds = append(rounds, *cur)
			cur = nil
		}
	}
	for i, raw := range messages {
		m := asMap(raw)
		if m == nil {
			continue
		}
		role, _ := m["role"].(string)
		if calls := toolCallsOf(m); len(calls) > 0 {
			closeCur()
			cur = &round{start: i, end: i, calls: calls}
			continue
		}
		if role == "toolResult" && cur != nil {
			cur.results = append(cur.results, i)
			cur.end = i
			continue
		}
		if role == "user" || role == "assistant" || isCard(m["content"]) {
			closeCur()
		}
	}
	closeCur()
	return rounds
}

func retainedRounds(closed []round, keepRounds, keepTokens int, messages []any) int {
	maximum := minInt(len(closed), keepRounds)
	if keepTokens <= 0 {
		return maximum
	}
	retained := 0
	tokens := 0
	for retained < maximum {
		r := closed[len(closed)-retained-1]
		for _, idx := range r.results {
			tokens += messageTokens(asMap(messages[idx]))
		}
		if retained > 0 && tokens > keepTokens {
			break
		}
		retained++
	}
	return retained
}

// ResolveStart returns the token count where cutting starts.
func ResolveStart(window int, st Settings) int {
	if st.StartTokens > 0 {
		return st.StartTokens
	}
	if window <= 0 {
		window = defaultWindow
	}
	start := window * 25 / 100
	if start < startTokensFloor {
		start = startTokensFloor
	}
	if start > startTokensCap {
		start = startTokensCap
	}
	return start
}

// ResolvePressure returns the pressure line where the active task guard lifts.
func ResolvePressure(window, start int, st Settings) int {
	if st.PressureTokens > 0 {
		return st.PressureTokens
	}
	if window <= 0 {
		window = defaultWindow
	}
	floor := start
	if headroom := window - pressureHeadroom; headroom > floor {
		floor = headroom
	}
	pressure := window * 85 / 100
	if floor < pressure {
		pressure = floor
	}
	return pressure
}

// PlanCuts chooses completed tool results to condense for this request. It is
// deterministic for the same messages and settings, so the cut prefix stays
// stable across requests (KV-cache friendly).
func PlanCuts(messages []any, totalTokens, window int, st Settings, archivePath func(toolCallID string) string) []Cut {
	return PlanCutsCached(messages, totalTokens, window, st, archivePath, nil, nil)
}

// PlanCutsCached is PlanCuts with a per-session cache for card previews and
// token counts, plus an optional archived check so already-archived cuts can
// reuse the cached card without re-extracting their original text.
func PlanCutsCached(messages []any, totalTokens, window int, st Settings, archivePath func(toolCallID string) string, cache *planCache, archived func(toolCallID string) bool) []Cut {
	if window <= 0 {
		window = defaultWindow
	}
	start := ResolveStart(window, st)
	if totalTokens < start {
		return nil
	}
	// Only bail out on an absurd reading (corrupt usage or double-counted
	// history), never on a normal large-window session: a fixed cap disabled
	// L2 on 1M models just when the context was getting large.
	if totalTokens >= 8*window {
		return nil
	}
	pressure := ResolvePressure(window, start, st)
	guardSpans := st.GuardUserSpans
	if guardSpans < 0 {
		if totalTokens < pressure {
			guardSpans = 1
		} else {
			guardSpans = 0
		}
	}
	var userIdx []int
	for i, raw := range messages {
		if m := asMap(raw); m != nil {
			if role, _ := m["role"].(string); role == "user" {
				userIdx = append(userIdx, i)
			}
		}
	}
	guardAt := -1
	if guardSpans > 0 && len(userIdx) >= guardSpans {
		guardAt = userIdx[len(userIdx)-guardSpans]
	}
	rounds := roundsOf(messages)
	finished := make([]round, 0, len(rounds))
	for _, r := range rounds {
		if len(r.results) > 0 {
			finished = append(finished, r)
		}
	}
	closed := finished
	if guardAt >= 0 {
		closed = make([]round, 0, len(finished))
		for _, r := range finished {
			if r.end < guardAt {
				closed = append(closed, r)
			}
		}
	}
	retain := 0
	if guardAt < 0 || st.ExplicitKeep {
		retain = retainedRounds(closed, st.KeepRounds, st.KeepTokens, messages)
	}
	candidateRounds := closed
	if retain > 0 {
		if retain > len(closed) {
			retain = len(closed)
		}
		candidateRounds = closed[:len(closed)-retain]
	}
	chunkMin := st.ChunkMin
	if chunkMin <= 0 {
		chunkMin = 1000
	}
	failedMin := st.FailedMin
	if failedMin <= 0 {
		failedMin = 4000
	}
	var cuts []Cut
	for _, r := range candidateRounds {
		for _, idx := range r.results {
			m := asMap(messages[idx])
			if m == nil {
				continue
			}
			content := m["content"]
			if isCard(content) {
				continue
			}
			id, _ := m["toolCallId"].(string)
			if id == "" {
				continue
			}
			toolName, _ := m["toolName"].(string)
			if cached, ok := cache.get(id); ok && cached.CardKnown {
				if cached.Tokens < chunkMin {
					continue
				}
				if cached.Failed && (!st.CutFailed || cached.Tokens < failedMin) {
					continue
				}
				if cached.Card == "" || cached.Tokens-cached.CardTokens < MinSavedToken {
					continue
				}
				var text string
				if archived == nil || !archived(id) {
					text = messageText(m)
				}
				cuts = append(cuts, Cut{
					Index:      idx,
					ToolCallID: id,
					ToolName:   toolName,
					Tokens:     cached.Tokens,
					CardTokens: cached.CardTokens,
					CardText:   cached.Card,
					Text:       text,
					Images:     imagesOf(content),
				})
				continue
			}
			text := messageText(m)
			tokens := EstimateTokens(text)
			if cached, ok := cache.get(id); ok && cached.Tokens > 0 {
				tokens = cached.Tokens
			}
			if tokens < chunkMin {
				cache.put(id, planCacheEntry{Tokens: tokens, CardKnown: true})
				continue
			}
			isErrFlag, _ := m["isError"].(bool)
			failed := IsToolFailure(text, isErrFlag)
			if failed && (!st.CutFailed || tokens < failedMin) {
				cache.put(id, planCacheEntry{Tokens: tokens, Failed: failed, CardKnown: true})
				continue
			}
			backup := ""
			if archivePath != nil {
				backup = archivePath(id)
			}
			card := CardText(CardInput{
				ToolName:      toolName,
				ToolCallID:    id,
				Text:          text,
				CallArguments: r.calls[id],
				IsError:       failed,
				BackupPath:    backup,
			})
			if card == "" {
				cache.put(id, planCacheEntry{Tokens: tokens, Failed: failed, CardKnown: true})
				continue
			}
			cardTokens := EstimateTokens(card)
			cache.put(id, planCacheEntry{
				Tokens:     tokens,
				CardTokens: cardTokens,
				Card:       card,
				Failed:     failed,
				CardKnown:  true,
			})
			if tokens-cardTokens < MinSavedToken {
				continue
			}
			cuts = append(cuts, Cut{
				Index:      idx,
				ToolCallID: id,
				ToolName:   toolName,
				Tokens:     tokens,
				CardTokens: cardTokens,
				CardText:   card,
				Text:       text,
				Images:     imagesOf(content),
			})
		}
	}
	return cuts
}

// ApplyCuts returns a new message slice where each cut's toolResult content is
// replaced by its images plus the checkpoint card. Other messages are shared.
func ApplyCuts(messages []any, cuts []Cut) []any {
	if len(cuts) == 0 {
		return messages
	}
	byIndex := make(map[int]Cut, len(cuts))
	for _, c := range cuts {
		byIndex[c.Index] = c
	}
	out := make([]any, len(messages))
	copy(out, messages)
	for idx, c := range byIndex {
		if idx < 0 || idx >= len(messages) {
			continue
		}
		old := asMap(messages[idx])
		if old == nil {
			continue
		}
		copied := make(map[string]any, len(old))
		for k, v := range old {
			copied[k] = v
		}
		content := make([]any, 0, len(c.Images)+1)
		content = append(content, c.Images...)
		content = append(content, map[string]any{"type": "text", "text": c.CardText})
		copied["content"] = content
		out[idx] = copied
	}
	return out
}

// TotalTokens estimates all visible text of a message list.
func TotalTokens(messages []any) int {
	total := 0
	for _, raw := range messages {
		total += messageTokens(asMap(raw))
	}
	return total
}

var ingressDiagnostic = regexp.MustCompile(`(?i)error\b|exception\b|\b(?:fail(?:ed)?|fatal|panic:|traceback|TS\d+|HTTP [45]\d\d)`)

// IngressText renders the smaller preview that replaces a long tool result
// before it reaches the model (L1 ingress offload). The preview starts with
// CardHeader so later L2 cuts recognise it as already condensed. It keeps up
// to 30 head lines (1500 chars), the first diagnostic line, and 35 tail lines
// (1750 chars).
func IngressText(in CardInput) string {
	name := in.ToolName
	if name == "" {
		name = "tool"
	}
	id := in.ToolCallID
	if id == "" {
		id = "unknown"
	}
	lines := strings.Split(in.Text, "\n")
	var b strings.Builder
	b.WriteString(CardHeader)
	b.WriteString("\n工具 ")
	b.WriteString(name)
	b.WriteString(" 的长结果已收起。编号 ")
	b.WriteString(id)
	b.WriteString("。原文 ")
	b.WriteString(strconv.Itoa(len(lines)))
	b.WriteString(" 行、")
	b.WriteString(strconv.Itoa(utf8.RuneCountInString(in.Text)))
	b.WriteString(" 字符。")
	if in.BackupPath != "" {
		b.WriteString("原文备份：")
		b.WriteString(jsonQuoted(in.BackupPath))
		b.WriteString("。可用内置 read 的 offset/limit 按行读取，或用 penro_context 传入 toolCallId ")
		b.WriteString(jsonQuoted(id))
		b.WriteString(" 按行或搜索取回。")
	} else {
		b.WriteString("原文未备份、不可取回。重新运行同一工具前先确认其副作用。")
	}
	if name == "read" && !in.IsError {
		b.WriteString("如需重读当前文件，文件此后可能已被修改。")
	}
	if args := SafeSliceStart(in.CallArguments, 300); args != "" {
		b.WriteString("\n参数：")
		b.WriteString(args)
	}
	b.WriteString("\n开头：\n")
	if !in.IsError {
		if structured := StructuredSummary(in.Text, lines); structured != "" {
			b.WriteString(SafeSliceStart(structured, 1500))
		} else {
			b.WriteString(SafeSliceStart(strings.Join(lines[:minInt(30, len(lines))], "\n"), 1500))
		}
	} else {
		b.WriteString(SafeSliceStart(strings.Join(lines[:minInt(30, len(lines))], "\n"), 1500))
	}
	if at := firstIndexOf(lines, ingressDiagnostic); at >= 0 {
		line := lines[at]
		cut := line
		if len([]rune(cut)) > 600 {
			cut = SafeSliceEnd(SafeSliceStart(cut, 600), 600)
		}
		b.WriteString("\n首个错误样例行 @ 第 ")
		b.WriteString(strconv.Itoa(at + 1))
		b.WriteString(" 行：")
		b.WriteString(cut)
	}
	if len(lines) > 65 {
		b.WriteString("\n[中间省略第 31–")
		b.WriteString(strconv.Itoa(len(lines) - 35))
		b.WriteString(" 行，首尾可能截断]")
	} else {
		b.WriteString("\n[中间省略]")
	}
	b.WriteString("\n末尾摘录：\n")
	b.WriteString(SafeSliceEnd(strings.Join(lines[maxInt(0, len(lines)-35):], "\n"), 1750))
	return b.String()
}

func firstIndexOf(lines []string, re *regexp.Regexp) int {
	for i, line := range lines {
		if re.MatchString(line) {
			return i
		}
	}
	return -1
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// StructuredSummary renders a compact summary of JSON/NDJSON tool output so the
// L1 preview can say what shape the archived data has (keys, size, first/last
// samples). It returns "" when the text is not JSON/NDJSON.
func StructuredSummary(text string, lines []string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	sample := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return SafeSliceStart(string(b), 500)
	}
	keys := func(v map[string]any) string {
		names := make([]string, 0, len(v))
		for k := range v {
			names = append(names, k)
		}
		sort.Strings(names)
		if len(names) > 32 {
			names = names[:32]
		}
		return SafeSliceStart(strings.Join(names, ", "), 500)
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		var doc any
		if json.Unmarshal([]byte(trimmed), &doc) == nil {
			switch v := doc.(type) {
			case []any:
				if len(v) == 0 {
					return "JSON array (0)"
				}
				return "JSON array (" + strconv.Itoa(len(v)) + ")\nFirst: " + sample(v[0]) + "\nLast: " + sample(v[len(v)-1])
			case map[string]any:
				return "JSON object keys: " + keys(v) + "\nSample: " + SafeSliceStart(strings.TrimSpace(trimmed), 1000)
			}
		}
	}
	records := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			records = append(records, line)
		}
	}
	if len(records) < 2 {
		return ""
	}
	check := func(rs []string) bool {
		for _, line := range rs {
			if !strings.HasPrefix(strings.TrimSpace(line), "{") {
				return false
			}
			var obj map[string]any
			if json.Unmarshal([]byte(line), &obj) != nil {
				return false
			}
		}
		return true
	}
	headN, tailN := 16, 16
	if len(records) < headN*2 {
		headN = len(records) / 2
		tailN = len(records) - headN
	}
	if !check(records[:headN]) || !check(records[len(records)-tailN:]) {
		return ""
	}
	var first map[string]any
	if json.Unmarshal([]byte(records[0]), &first) != nil {
		return ""
	}
	return "NDJSON (" + strconv.Itoa(len(records)) + " records) keys: " + keys(first) +
		"\nFirst: " + SafeSliceStart(records[0], 700) + "\nLast: " + SafeSliceStart(records[len(records)-1], 700)
}

// ModelPricing is the per-million-token input/cache-read price used by the L2
// economic guard. A zero cache-read price means the provider reports no cache
// pricing and the guard lets cuts through.
type ModelPricing struct {
	InputPerM     float64
	CacheReadPerM float64
}

// EconomicallyWorth reports whether cutting savedTokens pays back rewriting a
// cached suffix of suffixTokens within horizon future requests. Cheap-cache
// providers (cache read far below input) usually need real window pressure
// before rewriting old context is worth it.
func EconomicallyWorth(pricing ModelPricing, savedTokens, suffixTokens, horizon int) bool {
	if pricing.InputPerM <= 0 || pricing.CacheReadPerM <= 0 || pricing.CacheReadPerM >= pricing.InputPerM {
		return true
	}
	if savedTokens <= 0 {
		return false
	}
	if horizon <= 0 {
		return false
	}
	benefit := float64(savedTokens) * pricing.CacheReadPerM * float64(horizon)
	penalty := float64(suffixTokens) * (pricing.InputPerM - pricing.CacheReadPerM)
	return benefit >= penalty
}

// HysteresisReady gates adding new L2 cuts after a previous batch: either the
// projected context is back at the pressure line, or it grew by growth tokens
// since the last batch. Existing cuts are always re-applied.
func HysteresisReady(hasExisting bool, projected, growthBase, growth, pressure int) bool {
	if !hasExisting || growth <= 0 {
		return true
	}
	return projected >= pressure || projected >= growthBase+growth
}
