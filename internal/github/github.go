// Package github finds something to start a brief from: the issues the current
// branch is for and its pull request. It runs GitHub's own gh command, so it uses
// the sign in you already have and the pundit never sees a token.
//
// It only reads, and only when you ask. What it finds is offered for you to edit.
// Nothing here is posted or sent to a model.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/swmcc/herdr-pundit/internal/gitlog"
)

var (
	// ErrNoGH means the gh command isn't installed.
	ErrNoGH = errors.New("taking a brief from GitHub needs its gh command, and it isn't installed. See https://cli.github.com")
	// ErrNothingFound means the branch has no pull request and doesn't name an issue.
	ErrNothingFound = errors.New("this branch has no pull request on GitHub, and its name doesn't start with an issue number")
)

const (
	defaultTimeout = 20 * time.Second
	// waitDelay is how long gh's own children get to finish once it's stopped.
	waitDelay = 2 * time.Second
	// maxIssues is how many linked issues are looked up. Each one is a request.
	maxIssues = 3
	// maxText caps a suggestion. A brief is a sentence or two, and it has to fit the popup.
	maxText = 300
)

// Suggestion is a brief you could start from.
type Suggestion struct {
	// Source says where it's from, like "issue #43".
	Source string
	Text   string
}

// Command makes the command to run. exec.CommandContext is the real one. Tests
// swap in a helper process so they never run gh.
type Command func(ctx context.Context, name string, arg ...string) *exec.Cmd

// Client runs gh.
type Client struct {
	// Command defaults to exec.CommandContext.
	Command Command
	// Timeout is for the whole lookup. It defaults to 20 seconds.
	Timeout time.Duration
}

type item struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	URL    string `json:"url"`
}

type pull struct {
	item
	Issues []struct {
		URL string `json:"url"`
	} `json:"closingIssuesReferences"`
}

// Briefs suggests briefs for the branch checked out in dir, best first. Issues
// come before the pull request, because an issue says what was meant and a pull
// request often says what was done. Each gives its title, then its title with the
// first paragraph of its description.
func (c Client) Briefs(ctx context.Context, dir string) ([]Suggestion, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	branch, err := gitlog.Branch(ctx, dir)
	if err != nil {
		// git dies when it's cancelled, and that can look like some other failure.
		if ctx.Err() != nil {
			return nil, tooSlow(ctx.Err())
		}
		return nil, err
	}

	var out []Suggestion
	var pr pull
	hasPR := true
	err = c.gh(ctx, dir, &pr, "pr", "view", "--json", "number,title,body,url,closingIssuesReferences")
	switch {
	case noPullRequest(err):
		hasPR = false
	case err != nil:
		return nil, fmt.Errorf("looking for the branch's pull request: %w", tooSlow(err))
	}

	var issues []string
	for _, i := range pr.Issues {
		// The URL, not the number, because a linked issue can be in another repository.
		if i.URL != "" && len(issues) < maxIssues {
			issues = append(issues, i.URL)
		}
	}
	if n := issueNumber(branch); n != "" && len(issues) == 0 {
		issues = append(issues, n)
	}
	var issueErr error
	for _, ref := range issues {
		var is item
		if err := c.gh(ctx, dir, &is, "issue", "view", ref, "--json", "number,title,body,url"); err != nil {
			issueErr = fmt.Errorf("reading the issue: %w", tooSlow(err))
			continue
		}
		name := "issue "
		if r := repoOf(is.URL); hasPR && r != repoOf(pr.URL) {
			// Say so, because it may be private where this one isn't.
			name += r
		}
		out = append(out, suggest(fmt.Sprintf("%s#%d", name, is.Number), is)...)
	}
	if hasPR {
		out = append(out, suggest(fmt.Sprintf("pull request #%d", pr.Number), pr.item)...)
	}
	switch {
	case parent.Err() != nil:
		return nil, parent.Err()
	case len(out) > 0:
		return out, nil
	case issueErr != nil:
		return nil, issueErr
	}
	return nil, ErrNothingFound
}

// tooSlow puts a timeout in plain words. Anything else is left alone.
func tooSlow(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("GitHub took too long to answer")
	}
	return err
}

// repoOf is the owner and repository in a GitHub URL, like swmcc/herdr-pundit.
func repoOf(url string) string {
	parts := strings.Split(url, "/")
	if len(parts) < 5 {
		return ""
	}
	return plain(parts[3] + "/" + parts[4])
}

// suggest turns an issue or a pull request into suggestions.
func suggest(source string, i item) []Suggestion {
	title := plain(i.Title)
	if title == "" {
		return nil
	}
	out := []Suggestion{{Source: source, Text: title}}
	if p := firstParagraph(i.Body); p != "" {
		sep := ". "
		if strings.ContainsAny(title[len(title)-1:], ".!?:") {
			sep = " "
		}
		out = append(out, Suggestion{Source: source + " and its description", Text: cut(title + sep + p)})
	}
	return out
}

var (
	// hidden is what GitHub doesn't show, or folds away.
	hidden = regexp.MustCompile(`(?is)<!--.*?(-->|$)|<details.*?(</details>|$)`)
	// notProse starts a list, quote, table, image or HTML.
	notProse  = regexp.MustCompile(`^(>|\||!\[|<|[-*+] |\d+[.)] )`)
	heading   = regexp.MustCompile(`^#{1,6}( |$)`)
	underline = regexp.MustCompile(`^(=+|-+|\*{3,}|_{3,})$`)
	fence     = regexp.MustCompile("^(`{3,}|~{3,})")
)

// firstParagraph is the first ordinary paragraph in a description. Headings, lists,
// quotes, tables, images, HTML and code are skipped whole, because they make a poor
// brief. It's a rough reading of Markdown, and you see the result before it's used.
func firstParagraph(body string) string {
	body = hidden.ReplaceAllString(strings.ReplaceAll(body, "\r\n", "\n"), "")
	var para []string
	open := ""
	for _, l := range append(strings.Split(body, "\n"), "") {
		l = strings.TrimSpace(l)
		mark := fence.FindString(l)
		switch {
		case open != "":
			// A fence closes with the same mark, at least as long.
			if strings.HasPrefix(mark, open) && strings.Trim(l, mark[:1]) == "" {
				open = ""
			}
			continue
		case underline.MatchString(l):
			// What's above it was a heading, or it's a rule.
			para = nil
			continue
		case l != "" && mark == "" && !heading.MatchString(l) &&
			// A list or the like straight after ordinary text ends the paragraph.
			(len(para) == 0 || notProse.MatchString(para[0]) || !notProse.MatchString(l)):
			para = append(para, l)
			continue
		}
		if len(para) > 0 && !notProse.MatchString(para[0]) {
			break
		}
		para, open = nil, mark
	}
	if len(para) == 0 {
		return ""
	}
	return plain(strings.Join(para, " "))
}

// plain makes text from GitHub one line with no control or invisible characters,
// since anyone may have written it.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d' {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func cut(s string) string {
	if r := []rune(s); len(r) > maxText {
		return strings.TrimSpace(string(r[:maxText-1])) + "…"
	}
	return s
}

var leadingNumber = regexp.MustCompile(`^(\d{1,9})(-|_|$)`)

// issueNumber is the issue a branch is named after, like 43-brief-from-pr or
// swm/43-brief-from-pr, or "" if it isn't.
func issueNumber(branch string) string {
	last := branch[strings.LastIndex(branch, "/")+1:]
	if m := leadingNumber.FindStringSubmatch(last); m != nil && strings.Trim(m[1], "0") != "" {
		return m[1]
	}
	return ""
}

// ghError is gh failing, with what it said.
type ghError struct {
	said string
	err  error
}

func (e *ghError) Error() string {
	if e.said == "" {
		return "gh failed: " + e.err.Error()
	}
	return "gh said: " + e.said
}

func (e *ghError) Unwrap() error { return e.err }

// noPullRequest is whether gh failed only because there isn't one. gh has no exit
// code for it, so this goes by its words, checked against gh 2.89.0.
func noPullRequest(err error) bool {
	var e *ghError
	return errors.As(err, &e) && (strings.Contains(e.said, "no pull requests found") || strings.Contains(e.said, "not on any branch"))
}

// gh runs gh in dir and reads its JSON into v.
func (c Client) gh(ctx context.Context, dir string, v any, args ...string) error {
	command := c.Command
	if command == nil {
		command = exec.CommandContext
	}
	cmd := command(ctx, "gh", args...)
	cmd.Dir = dir
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(gitlog.Env(env), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1", "CLICOLOR_FORCE=0", "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = waitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, exec.ErrNotFound):
			return ErrNoGH
		}
		return &ghError{said: cut(plain(stderr.String())), err: err}
	}
	if err := json.Unmarshal(stdout.Bytes(), v); err != nil {
		return fmt.Errorf("reading gh's answer: %w", err)
	}
	return nil
}
