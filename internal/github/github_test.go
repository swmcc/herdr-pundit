package github

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/gitlog"
)

// reply is what the fake gh answers for one command.
type reply struct {
	out, err string
	// hang keeps the fake running until it's killed.
	hang bool
}

// fakeGH answers by the command's first three arguments and keeps what was asked.
func fakeGH(t *testing.T, answers map[string]reply, asked *[]string) Command {
	return fakeGHLog(t, answers, asked, "")
}

// fakeGHLog has each run write its directory and environment to log as well.
func fakeGHLog(t *testing.T, answers map[string]reply, asked *[]string, log string) Command {
	t.Helper()
	return func(ctx context.Context, name string, arg ...string) *exec.Cmd {
		key := strings.Join(arg[:min(3, len(arg))], " ")
		*asked = append(*asked, key)
		r, ok := answers[key]
		if !ok {
			r = reply{err: "the test has no answer for " + key}
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess")
		cmd.Env = append(os.Environ(), "FAKE_GH=1", "FAKE_OUT="+r.out, "FAKE_ERR="+r.err, "FAKE_LOG="+log, fmt.Sprintf("FAKE_HANG=%v", r.hang))
		return cmd
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("FAKE_GH") != "1" {
		t.Skip("only runs as the fake gh")
	}
	if log := os.Getenv("FAKE_LOG"); log != "" {
		dir, _ := os.Getwd()
		_ = os.WriteFile(log, []byte(dir+"\n"+strings.Join(os.Environ(), "\n")+"\n"), 0o600)
	}
	if os.Getenv("FAKE_HANG") == "true" {
		time.Sleep(time.Minute)
	}
	fmt.Fprint(os.Stdout, os.Getenv("FAKE_OUT"))
	if e := os.Getenv("FAKE_ERR"); e != "" {
		fmt.Fprint(os.Stderr, e)
		os.Exit(1)
	}
	os.Exit(0)
}

// repo is a throwaway repository on a branch.
func repo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "-C", dir, "init", "-q", "-b", branch)
	cmd.Env = gitlog.Env(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

const none = `no pull requests found for branch "x"`

func TestBriefs(t *testing.T) {
	const (
		pr    = "pr view --json"
		issue = "issue view 43"
		url   = "https://github.com/swmcc/herdr-pundit/issues/43"
	)
	tests := []struct {
		name    string
		branch  string
		gh      map[string]reply
		want    []Suggestion
		wantErr string
		asked   int
	}{
		{
			name:   "the linked issue comes before the pull request",
			branch: "anything",
			gh: map[string]reply{
				pr:                  {out: `{"number":70,"title":"Offer a brief","body":"Adds a key.","closingIssuesReferences":[{"url":"` + url + `"}]}`},
				"issue view " + url: {out: `{"number":43,"title":"Take the brief from the issue","body":"People who drift skip it."}`},
			},
			want: []Suggestion{
				{"issue #43", "Take the brief from the issue"},
				{"issue #43 and its description", "Take the brief from the issue. People who drift skip it."},
				{"pull request #70", "Offer a brief"},
				{"pull request #70 and its description", "Offer a brief. Adds a key."},
			},
			asked: 2,
		},
		{
			name:   "no pull request, and the branch is named after an issue",
			branch: "43-brief-from-pr",
			gh:     map[string]reply{pr: {err: none}, issue: {out: `{"number":43,"title":"Take the brief","body":""}`}},
			want:   []Suggestion{{"issue #43", "Take the brief"}},
			asked:  2,
		},
		{
			name:   "an issue that can't be read still leaves the pull request",
			branch: "43-brief-from-pr",
			gh:     map[string]reply{pr: {out: `{"number":70,"title":"Offer a brief"}`}, issue: {err: "HTTP 404"}},
			want:   []Suggestion{{"pull request #70", "Offer a brief"}},
			asked:  2,
		},
		{
			name:   "an issue in another repository says which",
			branch: "x",
			gh: map[string]reply{
				pr: {out: `{"number":70,"title":"Offer","url":"https://github.com/swmcc/herdr-pundit/pull/70","closingIssuesReferences":[{"url":"https://github.com/acme/private/issues/9"}]}`},
				"issue view https://github.com/acme/private/issues/9": {out: `{"number":9,"title":"Hush","url":"https://github.com/acme/private/issues/9"}`},
			},
			want:  []Suggestion{{"issue acme/private#9", "Hush"}, {"pull request #70", "Offer"}},
			asked: 2,
		},
		{
			name:   "a linked issue beats the branch's number, and only three are read",
			branch: "5-x",
			gh: map[string]reply{
				pr:              {out: `{"number":70,"title":"Offer","closingIssuesReferences":[{"url":"u1"},{"url":"u2"},{"url":"u3"},{"url":"u4"}]}`},
				"issue view u1": {out: `{"number":1,"title":"One"}`}, "issue view u2": {out: `{"number":2,"title":"Two"}`}, "issue view u3": {out: `{"number":3,"title":"Three"}`},
			},
			want:  []Suggestion{{"issue #1", "One"}, {"issue #2", "Two"}, {"issue #3", "Three"}, {"pull request #70", "Offer"}},
			asked: 4,
		},
		{
			name:   "control characters in a title go",
			branch: "x",
			gh:     map[string]reply{pr: {out: `{"number":70,"title":"Dark\u001b[2J\u202e mode"}`}},
			want:   []Suggestion{{"pull request #70", "Dark [2J mode"}},
			asked:  1,
		},
		{name: "control characters in gh's error go", branch: "x", gh: map[string]reply{pr: {err: "bad\x1b[2Jthing"}}, wantErr: "gh said: bad [2Jthing", asked: 1},
		{name: "not on a branch", branch: "x", gh: map[string]reply{pr: {err: "could not determine current branch: failed to run git: not on any branch"}}, wantErr: ErrNothingFound.Error(), asked: 1},
		{name: "nothing to go on", branch: "dark-mode", gh: map[string]reply{pr: {err: none}}, wantErr: ErrNothingFound.Error(), asked: 1},
		{name: "the named issue can't be read", branch: "43-x", gh: map[string]reply{pr: {err: none}, issue: {err: "HTTP 404"}}, wantErr: "gh said: HTTP 404", asked: 2},
		{name: "signed out", branch: "43-x", gh: map[string]reply{pr: {err: "To get started with GitHub CLI, please run:  gh auth login"}}, wantErr: "gh auth login", asked: 1},
		{name: "an answer that isn't JSON", branch: "x", gh: map[string]reply{pr: {out: "hello"}}, wantErr: "reading gh's answer", asked: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var asked []string
			got, err := Client{Command: fakeGH(t, tt.gh, &asked)}.Briefs(context.Background(), repo(t, tt.branch))
			if len(asked) != tt.asked {
				t.Errorf("gh was run for %q, want %d runs", asked, tt.asked)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestBriefsWithoutGH(t *testing.T) {
	t.Parallel()
	c := Client{Command: func(ctx context.Context, _ string, arg ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "pundit-test-no-such-command", arg...)
	}}
	if _, err := c.Briefs(context.Background(), repo(t, "43-x")); !errors.Is(err, ErrNoGH) {
		t.Errorf("err = %v, want ErrNoGH", err)
	}
}

// TestGHRunsInTheSpace matters because a popup's own directory is the plugin's.
func TestGHRunsInTheSpace(t *testing.T) {
	t.Setenv("GIT_DIR", "/somewhere/else")
	t.Setenv("CLICOLOR_FORCE", "1")
	dir, log := repo(t, "x"), filepath.Join(t.TempDir(), "log")
	var asked []string
	c := Client{Command: fakeGHLog(t, map[string]reply{"pr view --json": {out: `{"number":1,"title":"x"}`}}, &asked, log)}
	if _, err := c.Briefs(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	ran, env, _ := strings.Cut(string(data), "\n")
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := filepath.EvalSymlinks(ran); err != nil || got != want {
		t.Errorf("gh ran in %s, want %s", ran, want)
	}
	for _, kv := range []string{"GH_PROMPT_DISABLED=1", "CLICOLOR_FORCE=0"} {
		if !strings.Contains(env, kv+"\n") {
			t.Errorf("gh ran without %s", kv)
		}
	}
	if strings.Contains(env, "GIT_DIR=") {
		t.Error("gh was pointed at another repository by GIT_DIR")
	}
}

func TestBriefsCancelledWhileGHRuns(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := filepath.Join(t.TempDir(), "log")
	var asked []string
	c := Client{Command: fakeGHLog(t, map[string]reply{"pr view --json": {hang: true}}, &asked, log)}
	go func() {
		// The fake writes its log once it's running.
		for ctx.Err() == nil {
			if _, err := os.Stat(log); err == nil {
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	start := time.Now()
	if _, err := c.Briefs(ctx, repo(t, "43-x")); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("it took %s to stop", took)
	}
}

func TestBriefsTimeout(t *testing.T) {
	t.Parallel()
	gh := map[string]reply{"pr view --json": {hang: true}}
	var asked []string
	if _, err := (Client{Command: fakeGH(t, gh, &asked), Timeout: 300 * time.Millisecond}).Briefs(context.Background(), repo(t, "x")); err == nil || !strings.Contains(err.Error(), "GitHub took too long") {
		t.Errorf("err = %v", err)
	}
	// What was found before the time ran out is still offered.
	gh = map[string]reply{"pr view --json": {out: `{"number":70,"title":"Offer"}`}, "issue view 43": {hang: true}}
	got, err := Client{Command: fakeGH(t, gh, &asked), Timeout: 3 * time.Second}.Briefs(context.Background(), repo(t, "43-x"))
	if err != nil || len(got) != 1 || got[0].Text != "Offer" {
		t.Errorf("got %+v, %v, want the pull request", got, err)
	}
}

func TestIssueNumber(t *testing.T) {
	for branch, want := range map[string]string{
		"43-brief-from-pr": "43", "swm/43-brief": "43", "43": "43", "43_x": "43",
		"dark-mode": "", "v2-43": "", "2fa-login": "", "0-x": "", "": "", "43/dark": "",
	} {
		if got := issueNumber(branch); got != want {
			t.Errorf("issueNumber(%q) = %q, want %q", branch, got, want)
		}
	}
}

func TestFirstParagraph(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"one wrapped paragraph", "The tool needs\r\na brief.\r\n\r\nMore.", "The tool needs a brief."},
		{"a template's comment and heading", "<!-- describe\nit -->\n## What\n\nAdd dark mode.\n- one", "Add dark mode."},
		{"a comment that never ends", "<!-- describe", ""},
		{"code and lists only", "```\nrm -rf\n```\n- a\n1. b\n> c\n| d |", ""},
		{"a list item that wraps", "- Do a thing that\n  wraps here\n\nReal text.", "Real text."},
		{"a folded section", "<details>\n<summary>x</summary>\n\nhidden log\n</details>\n\nReal text.", "Real text."},
		{"an underlined heading", "Summary\n=======\n\nReal text.", "Real text."},
		{"a heading straight above the text", "## What\nReal text.", "Real text."},
		{"a fence inside another", "```\n~~~\ncode\n```\nReal text.", "Real text."},
		{"text that runs into code", "Real text.\n```\ncode\n```", "Real text."},
		{"invisible characters", "Add\u202e dark\u200b mode\x1b[31m.", "Add dark mode [31m."},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := firstParagraph(tt.body); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSuggestIsCut(t *testing.T) {
	got := suggest("issue #1", item{Title: "Long?", Body: strings.Repeat("word ", 400)})
	if n := len([]rune(got[1].Text)); n > maxText || !strings.HasSuffix(got[1].Text, "…") || !strings.HasPrefix(got[1].Text, "Long? word") {
		t.Errorf("%d characters: %q", n, got[1].Text)
	}
}
