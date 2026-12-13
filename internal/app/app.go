// Package app is the glue: it starts threads, drafts replies, posts what you
// approve and keeps the thread on disk. It calls everything else, and nothing
// calls it but the popups and the dev command.
//
// Every flow takes the Space it's for and works on the thread saved for the
// Space's directory. Changes go through store.Update, so two popups can't clobber
// each other, and posting holds the store's post lock, so nothing is posted twice.
// Nothing here posts on its own: each exported call that posts is made from a
// keypress. See docs/adr/0008-drafts-only.md.
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/github"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/store"
)

// Markers start the posts written in your words after the brief.
const (
	CheckpointMarker = "🙋"
	RebriefMarker    = "🔄"
)

var (
	// ErrNoThread means the Space has no live thread.
	ErrNoThread = errors.New("this Space has no thread yet. Start one with Pundit: start a thread")
	// ErrLiveThread means the Space already has a thread. v0.1 has one per Space.
	ErrLiveThread = errors.New("this Space already has a thread. Run Pundit: start a thread again to end it or throw it away")
	// ErrThreadGone means the thread was there when this popup started its work
	// and went before it finished.
	ErrThreadGone = errors.New("the thread was ended or discarded in another popup")
	// ErrNothingNew means there are no commits since the pundit last spoke.
	ErrNothingNew = errors.New("nothing new has been committed since the pundit last spoke")
	// ErrNothingToSay means the pundit looked and decided to keep quiet.
	ErrNothingToSay = errors.New("the pundit looked at the new commits and had nothing worth saying")
	// ErrStaleDraft means the thread moved on after the draft was written.
	ErrStaleDraft = errors.New("this draft is out of date: the thread has moved on since it was written. Try again for a fresh one, or skip it")
	// ErrDraftGone means the draft was approved or skipped somewhere else.
	ErrDraftGone = errors.New("that draft has gone: it was approved or skipped in another popup")
)

// Git is what the app needs from git. GitLog is the real one.
type Git interface {
	// Head is the commit HEAD points at. gitlog.ErrNoCommits for an empty repo.
	Head(ctx context.Context, dir string) (string, error)
	// Since is the work after from, up to HEAD.
	Since(ctx context.Context, dir, from string) (engine.Batch, error)
}

// GitLog is Git backed by the gitlog package.
type GitLog struct{}

// Head returns gitlog.Head.
func (GitLog) Head(ctx context.Context, dir string) (string, error) { return gitlog.Head(ctx, dir) }

// Since returns gitlog.Since.
func (GitLog) Since(ctx context.Context, dir, from string) (engine.Batch, error) {
	return gitlog.Since(ctx, dir, from)
}

// Space is the herdr Space a flow is for.
type Space struct {
	// Dir is the Space's directory. Threads are keyed by it.
	Dir string
	// Label is the Space's name, for display.
	Label string
}

// App runs the pundit's flows. Every field is needed except Progress and Trace.
type App struct {
	Store  *store.Store
	Git    Git
	Config *config.Config
	// Outlets are the outlets that are set up, by name.
	Outlets map[string]outlet.Outlet
	// Backend makes the backend a model runs on.
	Backend func(config.Model) (backend.Backend, error)
	// Briefs finds briefs to start from on GitHub, best first.
	Briefs func(ctx context.Context, dir string) ([]github.Suggestion, error)
	// Now is the clock.
	Now func() time.Time
	// Progress, if set, hears what a slow step is doing, for a popup's spinner.
	Progress func(step string)
	// Trace, if set, sees every prompt and the model's answer. The dev command
	// prints them.
	Trace func(step string, p engine.Prompt, answer string, err error)
}

// TooLongError means text you wrote doesn't fit an outlet. It's posted in your
// words, so it's never cut.
type TooLongError struct {
	What   string
	Outlet string
	Length int
	Max    int
}

func (e *TooLongError) Error() string {
	return fmt.Sprintf("%s is %d characters and %s takes at most %d. Make it shorter", e.What, e.Length, e.Outlet, e.Max)
}

// RuleError means a reply breaks the reply rules, so it can't be posted.
type RuleError struct {
	Violations []engine.Violation
}

func (e *RuleError) Error() string {
	return "the reply breaks the rules: " + engine.Explain(e.Violations)
}

// NoDraftError means the model couldn't give a usable answer, even on its retry.
type NoDraftError struct {
	// Problem is what was wrong with the last answer.
	Problem string
	// Calls are the last answer's calls when they were fine and only the reply
	// was wrong. Nothing saves them. They're there so the evals can score the
	// judgement apart from the writing.
	Calls []engine.CommitCall
}

func (e *NoDraftError) Error() string {
	return "the pundit couldn't give a usable answer, even on a second try, so there's no draft. The last problem was: " + e.Problem
}

func (a *App) now() time.Time {
	if a.Now == nil {
		return time.Now()
	}
	return a.Now()
}

func (a *App) progress(step string) {
	if a.Progress != nil {
		a.Progress(step)
	}
}

// Thread returns the Space's live thread, or ErrNoThread.
func (a *App) Thread(ctx context.Context, sp Space) (engine.Thread, error) {
	t, found, err := a.Store.Load(ctx, sp.Dir)
	if err != nil {
		return engine.Thread{}, err
	}
	if !found || !live(t) {
		return engine.Thread{}, ErrNoThread
	}
	return t, nil
}

func live(t engine.Thread) bool { return t.ID != "" && !t.Ended }

// pundit returns the thread's pundit and the backend its model runs on.
func (a *App) pundit(t engine.Thread) (engine.Pundit, backend.Backend, error) {
	p, model, err := a.Config.Pundit(t.Pundit)
	if err != nil {
		return engine.Pundit{}, nil, err
	}
	be, err := a.Backend(model)
	if err != nil {
		return engine.Pundit{}, nil, fmt.Errorf("the %s pundit's model: %w", p.Name, err)
	}
	return p, be, nil
}

// outlets returns the named outlets, failing on any that aren't set up.
func (a *App) outlets(names []string) ([]outlet.Outlet, error) {
	out := make([]outlet.Outlet, 0, len(names))
	for _, n := range names {
		o, ok := a.Outlets[n]
		if !ok {
			return nil, notSetUp(n)
		}
		out = append(out, o)
	}
	return out, nil
}

func notSetUp(name string) error {
	if name == "thoughts" {
		return errors.New("thoughts isn't set up: add a url under [outlets.thoughts] in pundit.toml")
	}
	return fmt.Errorf("there's no outlet called %s", name)
}

// Limits are the limits of the named outlets, in order.
func (a *App) Limits(names []string) ([]engine.Limits, error) {
	outs, err := a.outlets(names)
	if err != nil {
		return nil, err
	}
	limits := make([]engine.Limits, len(outs))
	for i, o := range outs {
		limits[i] = o.Limits()
	}
	return limits, nil
}

// fits checks text you wrote against every outlet it will go to.
func (a *App) fits(what, text string, names []string) error {
	outs, err := a.outlets(names)
	if err != nil {
		return err
	}
	for _, o := range outs {
		if l := o.Limits(); !l.Fits(text) {
			return &TooLongError{What: what, Outlet: o.Name(), Length: engine.Length(text, l.Count), Max: l.Max}
		}
	}
	return nil
}

// head is where HEAD is now, or "" for a repository with no commits yet.
func (a *App) head(ctx context.Context, dir string) (string, error) {
	h, err := a.Git.Head(ctx, dir)
	if errors.Is(err, gitlog.ErrNoCommits) {
		return "", nil
	}
	if errors.Is(err, gitlog.ErrNotRepo) {
		return "", fmt.Errorf("the pundit reads commits, and %s isn't a git repository", dir)
	}
	return h, err
}

// scoreWith is the thread's score once a reply with calls is added.
func scoreWith(t engine.Thread, calls []engine.CommitCall) engine.Score {
	t.Entries = append(append([]engine.Entry(nil), t.Entries...), engine.Entry{Kind: engine.KindReply, Calls: calls})
	return t.Score()
}

// scoreAt is the thread's score as it stood once entry i was added.
func scoreAt(t engine.Thread, i int) engine.Score {
	t.Entries = t.Entries[:i+1]
	return t.Score()
}

// oneLine collapses whitespace, line breaks included, to single spaces. What you
// type in a popup is one line wherever it goes.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clean makes model text safe to show and store: one line, no control
// characters and at most max characters.
func clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '‍' {
			return ' '
		}
		return r
	}, s)
	s = oneLine(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "t-" + hex.EncodeToString(b)
}
