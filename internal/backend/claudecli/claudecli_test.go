package claudecli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/backend/backendtest"
	"github.com/swmcc/herdr-pundit/internal/engine"
)

// helper is what the fake claude is told to do, through the environment.
type helper struct {
	Script backendtest.Script
	// Stdout, when set, is printed as is instead of a result object.
	Stdout string
	// Code is the exit code when Stdout is set.
	Code int
	// Seen is the file the fake writes what it saw to.
	Seen string
}

const helperEnv = "PUNDIT_CLAUDE_HELPER"

// fakeClaude returns a Command that runs this test binary as claude, following h.
func fakeClaude(h helper) Command {
	spec, err := json.Marshal(h)
	if err != nil {
		panic(err)
	}
	return func(ctx context.Context, name string, arg ...string) *exec.Cmd {
		args := append([]string{"-test.run=^TestHelperProcess$", "--", name}, arg...)
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		// GORACE stops a -race helper sleeping a second on exit.
		cmd.Env = append(os.Environ(), helperEnv+"="+string(spec), "GORACE=atexit_sleep_ms=0")
		return cmd
	}
}

// TestHelperProcess is the fake claude. It only does anything when run by
// fakeClaude.
func TestHelperProcess(t *testing.T) {
	spec, ok := os.LookupEnv(helperEnv)
	if !ok {
		return
	}
	var h helper
	if err := json.Unmarshal([]byte(spec), &h); err != nil {
		fmt.Fprintln(os.Stderr, "bad helper spec:", err)
		os.Exit(2)
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+2:] // skip "--" and the command name
			break
		}
	}
	user, _ := io.ReadAll(os.Stdin)

	seen := backendtest.Seen{User: string(user)}
	if i := slices.Index(args, "--system-prompt"); i >= 0 && i+1 < len(args) {
		seen.System = args[i+1]
		seen.JSON = strings.Contains(seen.System, JSONInstruction)
	}
	if h.Seen != "" {
		b, _ := json.Marshal(struct {
			Seen backendtest.Seen
			Args []string
		}{seen, args})
		if err := os.WriteFile(h.Seen, b, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "writing seen:", err)
			os.Exit(2)
		}
	}

	switch {
	case h.Stdout != "":
		fmt.Print(h.Stdout)
		os.Exit(h.Code)
	case h.Script.Hang:
		time.Sleep(time.Minute)
		os.Exit(0)
	case h.Script.Fail != "":
		fmt.Fprintln(os.Stderr, "starting up")
		fmt.Fprintln(os.Stderr, h.Script.Fail)
		os.Exit(1)
	}
	_ = json.NewEncoder(os.Stdout).Encode(result{Type: "result", Result: h.Script.Reply})
	os.Exit(0)
}

// seenFile reads what the fake claude wrote.
func seenFile(t *testing.T, path string) (backendtest.Seen, []string) {
	t.Helper()
	var got struct {
		Seen backendtest.Seen
		Args []string
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the fake claude didn't say what it saw: %v", err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("reading what the fake claude saw: %v", err)
	}
	return got.Seen, got.Args
}

func TestConformance(t *testing.T) {
	backendtest.Run(t, backendtest.Harness{
		New: func(t *testing.T, s backendtest.Script) (backend.Backend, func() backendtest.Seen) {
			path := filepath.Join(t.TempDir(), "seen.json")
			b := New(Config{Command: fakeClaude(helper{Script: s, Seen: path})})
			return b, func() backendtest.Seen {
				seen, _ := seenFile(t, path)
				return seen
			}
		},
	})
}

func TestArgs(t *testing.T) {
	always := []string{"-p", "--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--output-format", "json"}
	tests := []struct {
		name       string
		model      string
		p          engine.Prompt
		wantModel  bool
		wantSystem string
	}{
		{name: "no model leaves claude's default", p: engine.Prompt{System: "Be brief.", User: "the commits"}, wantSystem: "Be brief."},
		{name: "a model is passed", model: "claude-opus-5-5", p: engine.Prompt{System: "Be brief.", User: "the commits"}, wantModel: true, wantSystem: "Be brief."},
		{name: "json is asked for in the system prompt", p: engine.Prompt{System: "Judge.", User: "the commits", JSON: true}, wantSystem: "Judge.\n\n" + JSONInstruction},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "seen.json")
			b := New(Config{Model: tt.model, Command: fakeClaude(helper{Script: backendtest.Script{Reply: "ok"}, Seen: path})})
			if _, err := b.Complete(context.Background(), tt.p); err != nil {
				t.Fatalf("Complete: %v", err)
			}
			_, args := seenFile(t, path)
			if !slices.Equal(args[:len(always)], always) {
				t.Errorf("args start %q, want %q", args[:len(always)], always)
			}
			if i := slices.Index(args, "--system-prompt"); i < 0 || args[i+1] != tt.wantSystem {
				t.Errorf("args = %q, want --system-prompt %q", args, tt.wantSystem)
			}
			if i := slices.Index(args, "--model"); (i >= 0) != tt.wantModel || (tt.wantModel && args[i+1] != tt.model) {
				t.Errorf("args = %q, want --model %q: %v", args, tt.model, tt.wantModel)
			}
			if slices.Contains(args, tt.p.User) {
				t.Errorf("args = %q, the user message belongs on stdin", args)
			}
		})
	}
}

// TestOutput covers claude misbehaving in ways only a process can.
func TestOutput(t *testing.T) {
	tests := []struct {
		name    string
		h       helper
		max     int
		wantErr string
	}{
		{name: "an error result with a zero exit is an error", h: helper{Stdout: `{"type":"result","is_error":true,"result":"usage limit reached"}`}, wantErr: "usage limit reached"},
		{name: "an error result with a non-zero exit says why", h: helper{Stdout: `{"type":"result","is_error":true,"result":"no such model"}`, Code: 1}, wantErr: "exited with code 1: no such model"},
		{name: "output that isn't a result is an error", h: helper{Stdout: "Hello there"}, wantErr: "isn't a JSON result"},
		{name: "output over the cap is refused", h: helper{Script: backendtest.Script{Reply: strings.Repeat("a", 500)}}, max: 100, wantErr: "over 100 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := New(Config{MaxOutput: tt.max, Command: fakeClaude(tt.h)})
			_, err := b.Complete(context.Background(), engine.Prompt{System: "s", User: "u"})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to say %q", err, tt.wantErr)
			}
		})
	}
}

func TestMissingClaude(t *testing.T) {
	b := New(Config{Path: filepath.Join(t.TempDir(), "no-claude-here")})
	_, err := b.Complete(context.Background(), engine.Prompt{System: "s", User: "u"})
	if err == nil || !strings.Contains(err.Error(), "running") {
		t.Errorf("error = %v, want it to say claude couldn't run", err)
	}
}

func TestStderrTail(t *testing.T) {
	var tl tail
	tl.max = 32
	for i := range 20 {
		fmt.Fprintf(&tl, "line %d\n", i)
	}
	if got, want := tl.lastLines(2), "line 18 | line 19"; got != want {
		t.Errorf("lastLines = %q, want %q", got, want)
	}
	if len(tl.buf) > tl.max {
		t.Errorf("kept %d bytes, want at most %d", len(tl.buf), tl.max)
	}
}
