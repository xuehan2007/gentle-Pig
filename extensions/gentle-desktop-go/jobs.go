package gentledesktopgo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// Background jobs: bash_background starts a detached command, the Jobs panel
// reads list_jobs / get_job_output and stops it with cancel_job; jobs_update
// wakes GPUI live. A compact port of gentle-pi's background-jobs registry.

type bgJob struct {
	ID        string
	Label     string
	Command   string
	Status    string // running | exited | failed | stopped
	StartedAt uint64
	EndedAt   uint64
	ExitCode  *int
	Output    bytes.Buffer
	cmd       *exec.Cmd
	cancel    context.CancelFunc
}

var (
	bgMu    sync.Mutex
	bgJobs  []*bgJob
	bgNext  = 1
	bgState *rpcState
)

func jobProjection(j *bgJob) map[string]any {
	var end any
	if j.EndedAt > 0 {
		end = j.EndedAt
	}
	var code any
	if j.ExitCode != nil {
		code = *j.ExitCode
	}
	out := map[string]any{
		"id": j.ID, "label": j.Label, "status": j.Status, "startedAt": j.StartedAt,
		"endedAt": end,
	}
	if code != nil {
		out["exitCode"] = code
	}
	return out
}

func jobsSnapshot() []*bgJob {
	bgMu.Lock()
	defer bgMu.Unlock()
	out := make([]*bgJob, len(bgJobs))
	copy(out, bgJobs)
	return out
}

func jobsListProjection() []map[string]any {
	snap := jobsSnapshot()
	out := make([]map[string]any, 0, len(snap))
	for _, j := range snap {
		bgMu.Lock()
		out = append(out, jobProjection(j))
		bgMu.Unlock()
	}
	return out
}

func bgEmitUpdate() {
	if bgState == nil {
		return
	}
	// The desktop extension pushes through the current session context.
	if bgHaveCtx {
		bgState.emitEvent(bgCtx, "jobs_update", map[string]any{"jobs": jobsListProjection()})
	}
}

var (
	bgCtx    sdk.Context
	bgHaveCtx bool
)

func startBackgroundJob(ctx sdk.Context, command, label, cwd string) *bgJob {
	bgMu.Lock()
	id := fmt.Sprintf("job-%d", bgNext)
	bgNext++
	if strings.TrimSpace(label) == "" {
		label = strings.TrimSpace(strings.Split(command, "\n")[0])
		if len([]rune(label)) > 60 {
			label = string([]rune(label)[:60])
		}
	}
	j := &bgJob{ID: id, Label: label, Command: command, Status: "running", StartedAt: uint64(time.Now().UnixMilli())}
	bgJobs = append(bgJobs, j)
	if len(bgJobs) > 100 {
		bgJobs = bgJobs[len(bgJobs)-100:]
	}
	bgMu.Unlock()

	shell, args := "bash", []string{"-lc", command}
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("bash"); err != nil {
			shell, args = "cmd", []string{"/C", command}
		}
	}
	cctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(cctx, shell, args...)
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	cmd.Dir = cwd
	bgMu.Lock()
	j.cmd, j.cancel = cmd, cancel
	bgMu.Unlock()
	var buf bytes.Buffer
	var mu sync.Mutex
	writer := writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		buf.Write(p)
		bgMu.Lock()
		if j.Output.Len() < 256*1024 {
			j.Output.Write(p)
		}
		bgMu.Unlock()
		mu.Unlock()
		return len(p), nil
	})
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		bgMu.Lock()
		j.Status, j.EndedAt = "failed", uint64(time.Now().UnixMilli())
		bgMu.Unlock()
		bgEmitUpdate()
		return j
	}
	bgEmitUpdate()
	go func() {
		err := cmd.Wait()
		bgMu.Lock()
		if j.Status == "running" {
			j.EndedAt = uint64(time.Now().UnixMilli())
			if cctx.Err() != nil {
				j.Status = "stopped"
			} else if err != nil {
				j.Status = "failed"
			} else {
				j.Status = "exited"
			}
			if cmd.ProcessState != nil {
				code := cmd.ProcessState.ExitCode()
				j.ExitCode = &code
			}
		}
		bgMu.Unlock()
		bgEmitUpdate()
	}()
	return j
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func jobTailOutput(j *bgJob) (string, bool) {
	bgMu.Lock()
	raw := j.Output.String()
	bgMu.Unlock()
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	truncated := false
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
		truncated = true
	}
	for i, l := range lines {
		if len([]rune(l)) > 2000 {
			lines[i] = string([]rune(l)[:2000]) + "…"
			truncated = true
		}
	}
	return strings.Join(lines, "\n"), truncated
}

func findJob(id string) *bgJob {
	bgMu.Lock()
	defer bgMu.Unlock()
	for _, j := range bgJobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func registerBackgroundJobTools(ext *sdk.Extension) {
	ext.RegisterTool(sdk.ToolDefinition{
		Name:          "bash_background",
		Label:         "Background command",
		Description:   "Run a shell command in the background; the Jobs panel shows it and bash_background returns its job id.",
		PromptSnippet: "Start long-running commands with bash_background; inspect them in the Jobs panel.",
		Parameters: sdk.Schema{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{"type": "string", "description": "Command line to run."},
				"label":   map[string]any{"type": "string", "description": "Short label for the Jobs panel."},
				"cwd":     map[string]any{"type": "string", "description": "Working directory (default: session cwd)."},
			},
			"required": []string{"command"},
		},
		Execute: func(ctx sdk.Context, params map[string]any) (any, error) {
			command, _ := params["command"].(string)
			if strings.TrimSpace(command) == "" {
				return sdk.NewToolError("bash_background needs a non-empty command"), nil
			}
			label, _ := params["label"].(string)
			cwd, _ := params["cwd"].(string)
			if cwd == "" {
				cwd = ctx.Cwd()
			}
			j := startBackgroundJob(ctx, command, label, cwd)
			bgMu.Lock()
			status := j.Status
			bgMu.Unlock()
			return sdk.ToolResult{
				Content: fmt.Sprintf("Started background job %s (%s): %s", j.ID, status, j.Label),
				Details: map[string]any{"jobId": j.ID, "status": status, "label": j.Label},
			}, nil
		},
	})
}

// jobLogPath is where a job's output can be read from disk (unused by GPUI but
// handy for debugging).
func jobLogPath(id string) string {
	return filepath.Join(os.TempDir(), "gentle-pig-jobs", id+".log")
}
