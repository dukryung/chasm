// Package ai runs a model call that must answer with JSON matching a schema.
//
// chasm first runs on the owner's Claude subscription through the Claude Code CLI (`claude -p`).
// Everything else talks to the Runner interface, so an API-key implementation can replace the CLI
// without touching the feedback code.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Request is one structured call.
type Request struct {
	System string          // instructions
	Prompt string          // the material and the task
	Schema json.RawMessage // JSON Schema the answer must match
	Effort string          // low | medium | high | xhigh | max ("" = runner default)
	// PDF, if set, is a file the model reads itself (figures and tables included).
	// The prompt refers to it as ./source.pdf.
	PDF string
	// Images are pictures the text refers to: name in the work folder (e.g. img-12.png) → file.
	// The model may read these and nothing else.
	Images map[string]string
}

// Result is the answer and what it cost.
type Result struct {
	Output       json.RawMessage `json:"-"`
	Model        string          `json:"model"`
	Effort       string          `json:"effort"`
	InputTokens  int             `json:"input_tokens"`
	OutputTokens int             `json:"output_tokens"`
	CacheRead    int             `json:"cache_read_tokens"`
	CostUSD      float64         `json:"cost_usd"` // API-equivalent; the subscription is not billed per call
	DurationMS   int             `json:"duration_ms"`
}

type Runner interface {
	Run(ctx context.Context, req Request) (*Result, error)
}

// ErrRefused is a call the model or its safety checks declined.
var ErrRefused = errors.New("AI 가 이 요청에 답하지 않았습니다")

// CLI runs `claude -p` with the owner's Claude login.
type CLI struct {
	Bin     string        // default "claude"
	Model   string        // default "opus"
	Effort  string        // default "high"
	Timeout time.Duration // default 6 minutes
	slots   chan struct{}
}

// NewCLI allows `parallel` calls at once.
func NewCLI(bin, model, effort string, parallel int) *CLI {
	if parallel < 1 {
		parallel = 1
	}
	return &CLI{Bin: bin, Model: model, Effort: effort, slots: make(chan struct{}, parallel)}
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// cliOutput is the part of `claude -p --output-format json` chasm reads.
type cliOutput struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	StopReason       string          `json:"stop_reason"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
	DurationMS       int             `json:"duration_ms"`
	APIErrorStatus   any             `json:"api_error_status"`
	Usage            struct {
		InputTokens         int `json:"input_tokens"`
		OutputTokens        int `json:"output_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
	ModelUsage map[string]json.RawMessage `json:"modelUsage"`
}

func (c *CLI) Run(ctx context.Context, req Request) (*Result, error) {
	if c.slots != nil {
		select {
		case c.slots <- struct{}{}:
			defer func() { <-c.slots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 6 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// An empty working folder: no project CLAUDE.md, settings or hooks get loaded, and the only
	// file the model can read is the PDF copied in.
	dir, err := os.MkdirTemp("", "chasm-ai-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	effort := or(req.Effort, or(c.Effort, "high"))
	model := or(c.Model, "opus")
	args := []string{"-p",
		"--output-format", "json",
		"--json-schema", string(req.Schema),
		"--system-prompt", req.System,
		"--model", model,
		"--effort", effort,
		"--no-session-persistence",
		"--strict-mcp-config",
		"--setting-sources", "", // no user/project settings, hooks or CLAUDE.md
	}
	files := map[string]string{}
	if req.PDF != "" {
		files["source.pdf"] = req.PDF
	}
	for name, path := range req.Images {
		if !safeName.MatchString(name) || name == "source.pdf" {
			return nil, fmt.Errorf("이미지 이름이 잘못됐습니다: %q", name)
		}
		files[name] = path
	}
	if len(files) > 0 {
		allowed := make([]string, 0, len(files))
		for name, path := range files {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
				return nil, err
			}
			allowed = append(allowed, "Read(./"+name+")")
		}
		sort.Strings(allowed)
		// Read only those files: an unscoped Read would reach any path on this machine, and the
		// article is untrusted text (prompt injection). dontAsk refuses everything not allowed.
		args = append(args, "--tools", "Read", "--allowedTools", strings.Join(allowed, ","))
	} else {
		args = append(args, "--tools", "")
	}
	args = append(args, "--permission-mode", "dontAsk")

	cmd := exec.CommandContext(ctx, or(c.Bin, "claude"), args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(req.Prompt)
	// On timeout or shutdown stop claude and whatever it started, and do not wait on pipes forever.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("AI 응답이 %s 안에 오지 않았습니다", timeout)
	}

	var out cliOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		// stderr is the CLI's own message (e.g. not logged in); stdout may hold the model's
		// answer, which can quote the user's writing, so only its size is reported.
		msg := clip(strings.TrimSpace(stderr.String()), 300)
		if runErr != nil {
			return nil, fmt.Errorf("claude 실행 실패: %v: %s", runErr, msg)
		}
		return nil, fmt.Errorf("claude 출력을 읽지 못했습니다 (%d바이트): %s", stdout.Len(), msg)
	}
	if out.StopReason == "refusal" {
		return nil, ErrRefused
	}
	if out.IsError || out.Subtype != "success" {
		// The result text may quote the user's writing: keep it out of errors (and so out of logs).
		return nil, fmt.Errorf("AI 호출 실패 (%s)", out.Subtype)
	}
	if len(out.StructuredOutput) == 0 || string(out.StructuredOutput) == "null" {
		return nil, errors.New("AI 가 정해진 형식으로 답하지 않았습니다")
	}
	res := &Result{Output: out.StructuredOutput, Model: model, Effort: effort,
		InputTokens:  out.Usage.InputTokens + out.Usage.CacheCreationTokens,
		OutputTokens: out.Usage.OutputTokens, CacheRead: out.Usage.CacheReadTokens,
		CostUSD: out.TotalCostUSD, DurationMS: out.DurationMS}
	for name := range out.ModelUsage {
		res.Model = name // the resolved model id, e.g. claude-opus-5-5
		break
	}
	return res, nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// Fake answers from a function; for tests.
type Fake struct {
	Fn func(req Request) (any, error)
	// FnCtx, if set, is used instead of Fn and sees the call's context.
	FnCtx func(ctx context.Context, req Request) (any, error)
	mu    sync.Mutex
	calls []Request
}

// Calls returns the requests received so far.
func (f *Fake) Calls() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.calls...)
}

func (f *Fake) Run(ctx context.Context, req Request) (*Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()
	var v any
	var err error
	if f.FnCtx != nil {
		v, err = f.FnCtx(ctx, req)
	} else {
		v, err = f.Fn(req)
	}
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &Result{Output: b, Model: "fake", Effort: or(req.Effort, "high"), InputTokens: len(req.Prompt) / 3, OutputTokens: len(b) / 3}, nil
}

// safeName is a file name the model may be given: no folders, no option-like or hidden names.
var safeName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}\.(png|jpg|gif|webp)$`)
