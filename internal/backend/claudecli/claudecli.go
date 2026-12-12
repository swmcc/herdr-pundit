// Package claudecli is a backend that runs `claude -p`, so the pundit can use an
// existing Claude subscription. It runs with no tools, no MCP servers and no
// saved session, so all it can do is return text. See docs/adr/0011.
package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// Defaults for the settings Config leaves unset.
const (
	// DefaultPath is the command, found on PATH.
	DefaultPath = "claude"
	// DefaultMaxOutput is the most of claude's stdout we'll keep.
	DefaultMaxOutput = 1 << 20
)

// stderrKeep is how much of stderr we hold on to, and stderrLines how many of
// its last lines go in an error.
const (
	stderrKeep  = 8 << 10
	stderrLines = 5
)

// waitDelay is how long to wait for claude's pipes to close after it's killed.
const waitDelay = 2 * time.Second

// JSONInstruction is added to the system prompt when the prompt asks for JSON,
// because claude -p has no response_format.
const JSONInstruction = "Reply with a single JSON object and nothing else: no prose and no code fences."

// Command makes the command to run. exec.CommandContext is the real one. Tests
// swap in a helper process so they never run claude.
type Command func(ctx context.Context, name string, arg ...string) *exec.Cmd

// Config says how to run claude.
type Config struct {
	// Model is passed to --model. Empty means claude's own default.
	Model string
	// Path is the claude command. It defaults to DefaultPath.
	Path string
	// Dir is the directory claude runs in. It defaults to the system temporary
	// directory, so no project's CLAUDE.md or settings get pulled in.
	Dir string
	// MaxOutput is the most of stdout to keep, in bytes. It defaults to
	// DefaultMaxOutput when zero.
	MaxOutput int
	// Command defaults to exec.CommandContext.
	Command Command
}

// Backend runs claude -p once per prompt.
type Backend struct {
	model     string
	path      string
	dir       string
	maxOutput int
	command   Command
}

// New fills in the defaults.
func New(c Config) *Backend {
	b := &Backend{model: c.Model, path: c.Path, dir: c.Dir, maxOutput: c.MaxOutput, command: c.Command}
	if b.path == "" {
		b.path = DefaultPath
	}
	if b.dir == "" {
		b.dir = os.TempDir()
	}
	if b.maxOutput <= 0 {
		b.maxOutput = DefaultMaxOutput
	}
	if b.command == nil {
		b.command = exec.CommandContext
	}
	return b
}

// Name is the backend's kind.
func (b *Backend) Name() string { return "claude-cli" }

// Args are the arguments claude gets, checked against Claude Code 2.1.302. The
// user message goes on stdin, never in argv.
//
//	-p                          print the reply and exit
//	--tools ""                  no built-in tools at all
//	--strict-mcp-config         only MCP servers from --mcp-config, and there are none
//	--disable-slash-commands    no skills
//	--no-session-persistence    nothing saved to disk, nothing to resume
//	--output-format json        one result object, so the text comes back exact
//	--system-prompt <system>    replaces Claude Code's own system prompt
//	--model <model>             only when set
func (b *Backend) Args(p engine.Prompt) []string {
	system := p.System
	if p.JSON {
		system += "\n\n" + JSONInstruction
	}
	args := []string{
		"-p",
		"--tools", "",
		"--strict-mcp-config",
		"--disable-slash-commands",
		"--no-session-persistence",
		"--output-format", "json",
		"--system-prompt", system,
	}
	if b.model != "" {
		args = append(args, "--model", b.model)
	}
	return args
}

// result is the part of claude's --output-format json we use.
type result struct {
	Type    string `json:"type"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

// Complete runs claude with the prompt and returns its text, untouched.
func (b *Backend) Complete(ctx context.Context, p engine.Prompt) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("claude-cli: %w", err)
	}

	stdout := &capped{max: b.maxOutput}
	stderr := &tail{max: stderrKeep}
	cmd := b.command(ctx, b.path, b.Args(p)...)
	cmd.Dir = b.dir
	cmd.Stdin = strings.NewReader(p.User)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	killGroup(cmd)

	runErr := cmd.Run()
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("claude-cli: stopped: %w", err)
	}
	if stdout.over {
		return "", fmt.Errorf("claude-cli: output is over %d bytes", b.maxOutput)
	}

	var r result
	parsed := json.Unmarshal(stdout.buf.Bytes(), &r) == nil && r.Type == "result"

	if runErr != nil {
		var exit *exec.ExitError
		if !errors.As(runErr, &exit) {
			return "", fmt.Errorf("claude-cli: running %s: %w", b.path, runErr)
		}
		why := stderr.lastLines(stderrLines)
		if parsed && r.Result != "" {
			why = strings.TrimPrefix(why+" | "+r.Result, " | ")
		}
		if why == "" {
			why = "(no output)"
		}
		return "", fmt.Errorf("claude-cli: exited with code %d: %s", exit.ExitCode(), why)
	}
	if !parsed {
		return "", fmt.Errorf("claude-cli: output isn't a JSON result: %.200q", stdout.buf.String())
	}
	if r.IsError {
		return "", fmt.Errorf("claude-cli: claude reported an error: %s", r.Result)
	}
	if strings.TrimSpace(r.Result) == "" {
		return "", errors.New("claude-cli: claude returned an empty reply")
	}
	return r.Result, nil
}

// capped keeps the first max bytes written and notes if there were more. It
// never fails a write, so claude never blocks on a full pipe.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.max - c.buf.Len()
	if len(p) > room {
		c.over = true
		if room > 0 {
			c.buf.Write(p[:room])
		}
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

// tail keeps the last max bytes written.
type tail struct {
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

// lastLines is the last n non-blank lines, joined with " | " to keep errors on
// one line.
func (t *tail) lastLines(n int) string {
	var lines []string
	for _, l := range strings.Split(string(t.buf), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
