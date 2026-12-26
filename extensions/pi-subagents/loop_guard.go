package pi_subagents

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// Background subagent loop guard (aligned with gentle-pi 5.5): a background
// child that repeats the same tool call result can spin forever. We watch its
// pinned session file and stop it after 8 identical results when they average
// less than 10 seconds each, or after 15 minutes without any new activity.
// Foreground runs are not watched.

const (
	loopRepeatCount = 8
	loopRepeatAvg   = 10 * time.Second
	loopStaleAfter  = 15 * time.Minute
	loopPollPeriod  = 500 * time.Millisecond
)

type loopDetector struct {
	mu         sync.Mutex
	signature  string
	times      []time.Time
	lastChange time.Time
}

func newLoopDetector(now time.Time) *loopDetector {
	return &loopDetector{lastChange: now}
}

func (d *loopDetector) touch(now time.Time) {
	d.mu.Lock()
	d.lastChange = now
	d.mu.Unlock()
}

func (d *loopDetector) observe(signature string, now time.Time) string {
	if signature == "" {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastChange = now
	if signature == d.signature {
		d.times = append(d.times, now)
	} else {
		d.signature = signature
		d.times = []time.Time{now}
	}
	if len(d.times) > loopRepeatCount {
		d.times = d.times[len(d.times)-loopRepeatCount:]
	}
	if len(d.times) >= loopRepeatCount {
		span := d.times[len(d.times)-1].Sub(d.times[0])
		average := span / time.Duration(loopRepeatCount-1)
		if average < loopRepeatAvg {
			return fmt.Sprintf("Background subagent stopped by loop guard: repeated the same tool call result %d times in %s.", loopRepeatCount, span.Round(time.Millisecond))
		}
	}
	return ""
}

func (d *loopDetector) stale(now time.Time) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lastChange.IsZero() || now.Before(d.lastChange) {
		d.lastChange = now
		return ""
	}
	if now.Sub(d.lastChange) >= loopStaleAfter {
		return "Background subagent stopped by loop guard: 15 minutes without a new tool result."
	}
	return ""
}

// toolResultSignatureFromLine returns a stable signature for a toolResult
// entry in a child session JSONL line.
func toolResultSignatureFromLine(line string) (string, bool) {
	var entry struct {
		Type    string         `json:"type"`
		Message map[string]any `json:"message"`
	}
	if json.Unmarshal([]byte(line), &entry) != nil || entry.Type != "message" || entry.Message == nil {
		return "", false
	}
	role, _ := entry.Message["role"].(string)
	if role != "toolResult" {
		return "", false
	}
	name, _ := entry.Message["toolName"].(string)
	isError, _ := entry.Message["isError"].(bool)
	text := toolResultText(entry.Message["content"])
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%v\x00%s", name, isError, text)))
	return hex.EncodeToString(sum[:16]), true
}

func toolResultText(content any) string {
	blocks, ok := content.([]any)
	if !ok {
		if text, ok := content.(string); ok {
			return text
		}
		return ""
	}
	out := ""
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		if block == nil {
			continue
		}
		if kind, _ := block["type"].(string); kind == "text" {
			if text, _ := block["text"].(string); text != "" {
				if out != "" {
					out += "\n"
				}
				out += text
			}
		}
	}
	return out
}

type loopMonitor struct {
	stop      chan struct{}
	det       *loopDetector
	closeOnce sync.Once
}

func (m *loopMonitor) touch() {
	if m != nil {
		m.det.touch(time.Now())
	}
}

func (m *loopMonitor) close() {
	if m != nil {
		m.closeOnce.Do(func() { close(m.stop) })
	}
}

// startLoopMonitor watches a background run's pinned session file; nil when
// the run is not a background run or has no pinned session.
func startLoopMonitor(run *runRecord, dir, id string) *loopMonitor {
	if run == nil || dir == "" || id == "" || !run.isBackground() {
		return nil
	}
	m := &loopMonitor{stop: make(chan struct{}), det: newLoopDetector(time.Now())}
	go m.watch(run, dir, id)
	return m
}

func (m *loopMonitor) watch(run *runRecord, dir, id string) {
	ticker := time.NewTicker(loopPollPeriod)
	defer ticker.Stop()
	var path string
	var offset int64
	for {
		select {
		case <-m.stop:
			return
		case now := <-ticker.C:
			if path == "" {
				path = sessionFile(dir, id)
				if path == "" {
					if reason := m.det.stale(now); reason != "" {
						run.markLoop(reason)
						return
					}
					continue
				}
			}
			info, err := os.Stat(path)
			if err != nil {
				if reason := m.det.stale(now); reason != "" {
					run.markLoop(reason)
					return
				}
				continue
			}
			if info.Size() < offset {
				offset = 0
			}
			if info.Size() == offset {
				if reason := m.det.stale(now); reason != "" {
					run.markLoop(reason)
					return
				}
				continue
			}
			file, err := os.Open(path)
			if err != nil {
				continue
			}
			if _, err := file.Seek(offset, 0); err != nil {
				file.Close()
				continue
			}
			reader := bufio.NewReader(file)
			for {
				line, readErr := reader.ReadString('\n')
				if readErr != nil {
					break // wait for a complete line
				}
				offset += int64(len(line))
				if signature, ok := toolResultSignatureFromLine(line); ok {
					if reason := m.det.observe(signature, now); reason != "" {
						file.Close()
						run.markLoop(reason)
						return
					}
				}
			}
			file.Close()
		}
	}
}
