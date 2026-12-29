package toolbox

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	DefaultTimeout = 30 * time.Second
	MaxOutputBytes = 1 << 20 // 1 MiB
)

type ExecutionResult struct {
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	ExitCode int           `json:"exit_code"`
	Duration time.Duration `json:"duration"`
	Error    string        `json:"error,omitempty"`
}

// ToolExecutor executes diagnostic tools against a cluster or canned source.
type ToolExecutor interface {
	Execute(ctx context.Context, toolName string, params map[string]string) (*ExecutionResult, error)
}

type SandboxedExecutor struct {
	registry *ToolRegistry
	timeout  time.Duration
	dryRun   bool
}

func NewSandboxedExecutor(registry *ToolRegistry, timeout time.Duration, dryRun bool) *SandboxedExecutor {
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	return &SandboxedExecutor{
		registry: registry,
		timeout:  timeout,
		dryRun:   dryRun,
	}
}

func (e *SandboxedExecutor) Execute(ctx context.Context, toolName string, params map[string]string) (*ExecutionResult, error) {
	start := time.Now()

	// Check static permissions even if a caller bypasses the fetcher.
	// ValidateAndBuild also serves offline schema checks and never runs a command.
	if reason := e.registry.config.readDenial(e.registry.Lookup(toolName)); reason != "" {
		err := fmt.Errorf("DENIED: %s", reason)
		return &ExecutionResult{Error: err.Error(), ExitCode: -1, Duration: time.Since(start)}, err
	}
	// 1. Validate against allowlist and build safe command
	binary, args, err := e.registry.ValidateAndBuild(toolName, params)
	if err != nil {
		return &ExecutionResult{
			Error:    err.Error(),
			ExitCode: -1,
			Duration: time.Since(start),
		}, err
	}

	// 2. Binary whitelist check (kubectl only)
	if binary != "kubectl" {
		err := fmt.Errorf("DENIED: only 'kubectl' binary is permitted, got %q", binary)
		return &ExecutionResult{
			Error:    err.Error(),
			ExitCode: -1,
			Duration: time.Since(start),
		}, err
	}

	log.Printf("[Executor] Tool=%s Command=%s %v", toolName, binary, args)

	if e.dryRun {
		return &ExecutionResult{
			Stdout:   fmt.Sprintf("[DRY RUN] Would execute: %s %v", binary, args),
			ExitCode: 0,
			Duration: time.Since(start),
		}, nil
	}

	// 3. Direct subprocess execution with context timeout and nil stdin
	execCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, binary, args...)
	stdout := &capWriter{max: MaxOutputBytes}
	stderr := &capWriter{max: MaxOutputBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = nil
	cmd.Env = childEnv(os.Environ())

	err = cmd.Run()

	result := &ExecutionResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: time.Since(start),
	}

	if err != nil {
		if execCtx.Err() == context.DeadlineExceeded {
			result.Error = fmt.Sprintf("command timed out after %s", e.timeout)
			result.ExitCode = -1
		} else if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
			result.Error = result.Stderr
		} else {
			result.Error = err.Error()
			result.ExitCode = -1
		}
	}

	return result, nil
}

// TruncationMarker starts the line that says part of a tool's output was cut. The agents look for it
// to tell the reader that the data was incomplete.
const TruncationMarker = "[output truncated"

// capWriter keeps a command's first quarter and last three quarters of max bytes and drops the middle,
// so a command that prints gigabytes cannot fill this program's memory. The end is kept because in a log
// the newest lines usually matter most; the start is kept because it often holds the first error. It
// always reports the full write as done, so the command is not blocked.
type capWriter struct {
	max     int
	head    []byte
	tail    []byte // newest bytes; trimmed to tailMax when it grows past twice that
	dropped int64
}

func (w *capWriter) headMax() int { return w.max / 4 }
func (w *capWriter) tailMax() int { return w.max - w.headMax() }

func (w *capWriter) Write(p []byte) (int, error) {
	n := len(p)
	if room := w.headMax() - len(w.head); room > 0 {
		if len(p) <= room {
			w.head = append(w.head, p...)
			return n, nil
		}
		w.head = append(w.head, p[:room]...)
		p = p[room:]
	}
	w.tail = append(w.tail, p...)
	if len(w.tail) > 2*w.tailMax() {
		cut := len(w.tail) - w.tailMax()
		w.dropped += int64(cut)
		w.tail = append(w.tail[:0], w.tail[cut:]...)
	}
	return n, nil
}

func (w *capWriter) String() string {
	tail := w.tail
	dropped := w.dropped
	if len(tail) > w.tailMax() {
		cut := len(tail) - w.tailMax()
		dropped += int64(cut)
		tail = tail[cut:]
	}
	if dropped == 0 {
		return string(w.head) + string(tail)
	}
	return string(w.head) + fmt.Sprintf("\n... %s: %d bytes cut from the middle; the first %d and the last %d bytes are kept] ...\n",
		TruncationMarker, dropped, len(w.head), len(tail)) + string(tail)
}

// childEnv is the environment kubectl gets: ours, minus our own model-service variables (GEMINI_*, LLM_*, OPENAI_*, ANTHROPIC_*: the API key
// and the key-file path), which kubectl has no use for. Everything else is passed through,
// because kubectl login plugins may need cloud variables such as AWS_* or KUBECONFIG.
func childEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		up := strings.ToUpper(name)
		if strings.HasPrefix(up, "GEMINI_") || strings.HasPrefix(up, "LLM_") || strings.HasPrefix(up, "OPENAI_") || strings.HasPrefix(up, "ANTHROPIC_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}
