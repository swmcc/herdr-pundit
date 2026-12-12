package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/store"
)

// kickOff is when every test thread starts.
var kickOff = time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)

// answer is one scripted reply from the fake model.
type answer struct {
	text string
	err  error
}

// fakeBackend answers from a script, one answer per call, and keeps every
// prompt it was sent.
type fakeBackend struct {
	mu      sync.Mutex
	script  []answer
	prompts []engine.Prompt
	// block, if set, waits for the context before answering.
	block bool
}

func (b *fakeBackend) Name() string { return "fake" }

func (b *fakeBackend) Complete(ctx context.Context, p engine.Prompt) (string, error) {
	b.mu.Lock()
	b.prompts = append(b.prompts, p)
	block := b.block
	var a answer
	if len(b.script) > 0 {
		a, b.script = b.script[0], b.script[1:]
	} else {
		a = answer{err: errors.New("the fake model has no more answers")}
	}
	b.mu.Unlock()
	if block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return a.text, a.err
}

func (b *fakeBackend) say(as ...answer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.script = append(b.script, as...)
}

func (b *fakeBackend) calls() []engine.Prompt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]engine.Prompt(nil), b.prompts...)
}

// sent is one post that reached a fake outlet.
type sent struct {
	Parent outlet.Ref
	Post   outlet.Post
	Ref    outlet.Ref
}

// fakeOutlet keeps everything posted to it and can be made to fail.
type fakeOutlet struct {
	mu        sync.Mutex
	name      string
	limits    engine.Limits
	sent      []sent
	fail      error
	signedOut bool
	signIns   int
	// afterSend, if set, runs once a post has landed.
	afterSend func()
}

func (o *fakeOutlet) Name() string          { return o.name }
func (o *fakeOutlet) Limits() engine.Limits { return o.limits }

func (o *fakeOutlet) Post(ctx context.Context, p outlet.Post) (outlet.Ref, error) {
	return o.publish(ctx, "", p)
}

func (o *fakeOutlet) Reply(ctx context.Context, parent outlet.Ref, p outlet.Post) (outlet.Ref, error) {
	if parent == "" {
		return "", errors.New("a reply with no parent")
	}
	return o.publish(ctx, parent, p)
}

func (o *fakeOutlet) publish(ctx context.Context, parent outlet.Ref, p outlet.Post) (outlet.Ref, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.signedOut {
		return "", fmt.Errorf("posting: %w", errSignedOut)
	}
	if o.fail != nil {
		return "", o.fail
	}
	if !o.limits.Fits(p.Text) {
		return "", outlet.ErrTooLong
	}
	ref := outlet.Ref(fmt.Sprintf("%s:%d", o.name, len(o.sent)+1))
	o.sent = append(o.sent, sent{Parent: parent, Post: p, Ref: ref})
	if o.afterSend != nil {
		o.afterSend()
	}
	return ref, nil
}

// SignIn is what Thoughts has, so the app can offer it.
func (o *fakeOutlet) SignIn(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.signIns++
	o.signedOut = false
	return nil
}

func (o *fakeOutlet) posts() []sent {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]sent(nil), o.sent...)
}

func (o *fakeOutlet) failWith(err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.fail = err
}

// fakeGit is a first parent history, oldest first. HEAD is the last commit.
type fakeGit struct {
	mu      sync.Mutex
	commits []engine.Commit
	notRepo bool
}

func (g *fakeGit) commit(hash, subject string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.commits = append(g.commits, engine.Commit{Hash: hash, Subject: subject, When: kickOff})
}

// rewrite replaces the whole history, as a rebase would.
func (g *fakeGit) rewrite(hashes ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.commits = nil
	for _, h := range hashes {
		g.commits = append(g.commits, engine.Commit{Hash: h, Subject: "rewritten " + h, When: kickOff})
	}
}

func (g *fakeGit) Head(ctx context.Context, dir string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.notRepo {
		return "", fmt.Errorf("%s: %w", dir, gitlog.ErrNotRepo)
	}
	if len(g.commits) == 0 {
		return "", gitlog.ErrNoCommits
	}
	return g.commits[len(g.commits)-1].Hash, nil
}

func (g *fakeGit) Since(ctx context.Context, dir, from string) (engine.Batch, error) {
	head, err := g.Head(ctx, dir)
	if err != nil {
		return engine.Batch{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	start := 0
	if from != "" {
		start = -1
		for i, c := range g.commits {
			if c.Hash == from {
				start = i + 1
			}
		}
		if start < 0 {
			return engine.Batch{}, &gitlog.UnreachableError{From: from, Head: head}
		}
	}
	b := engine.Batch{From: from, To: head, Commits: append([]engine.Commit(nil), g.commits[start:]...)}
	for _, c := range b.Commits {
		b.Stat = append(b.Stat, engine.FileStat{Path: c.Hash + ".txt", Added: 1})
	}
	return b, nil
}

// clock is a time that only moves when a test moves it.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// harness is an App wired to fakes: a scripted model, two outlets (markdown
// with no limit and thoughts at 140 code points), a fake git, a clock and a real
// store in a temp directory.
type harness struct {
	app      *App
	model    *fakeBackend
	markdown *fakeOutlet
	thoughts *fakeOutlet
	git      *fakeGit
	clock    *clock
	space    Space
	ctx      context.Context
	// root is the store's directory, for tests that read or write its files.
	root string
}

type noFiles struct{}

func (noFiles) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	cfg, err := config.Load(noFiles{}, func(k string) string { return map[string]string{"HOME": "/home/swm"}[k] })
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		model:    &fakeBackend{},
		markdown: &fakeOutlet{name: "markdown"},
		thoughts: &fakeOutlet{name: "thoughts", limits: engine.Limits{Max: 140, Count: engine.CodePoints}},
		git:      &fakeGit{},
		clock:    &clock{now: kickOff},
		space:    Space{Dir: "/Users/swm/Code/swm.cc", Label: "swm.cc"},
		ctx:      context.Background(),
		root:     root,
	}
	h.app = &App{
		Store:   st,
		Git:     h.git,
		Config:  cfg,
		Outlets: map[string]outlet.Outlet{"markdown": h.markdown, "thoughts": h.thoughts},
		Backend: func(config.Model) (backend.Backend, error) { return h.model, nil },
		Now:     h.clock.Now,
	}
	return h
}

const darkModeBrief = "🌙 Adding dark mode to swm.cc tonight. Should take an hour."

// start begins the dark mode thread on both outlets, from a repo at a0a0a0a.
func (h *harness) start(t *testing.T) engine.Thread {
	t.Helper()
	h.git.commit("a0a0a0a", "initial commit")
	th, err := h.app.Start(h.ctx, h.space, StartRequest{Brief: darkModeBrief, Pundit: "sport", Outlets: []string{"markdown", "thoughts"}})
	if err != nil {
		t.Fatal(err)
	}
	return th
}

// threeCommits is the README's first batch: no dark mode in sight.
func (h *harness) threeCommits() {
	h.git.commit("a41c9e2", "add vite build pipeline")
	h.git.commit("e9f20aa", "bump deps")
	h.git.commit("7be03d1", "refactor layout partials")
}

// judged is a judge answer calling the three commits.
const judged = `{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"},{"commit":"7be03d1","call":"drift"}],"reply":"Three commits in and not a single colour touched! The crowd is restless ⚽"}`

const described = "Added a Vite build pipeline, bumped dependencies and split the layout into partials."

func (h *harness) thread(t *testing.T) engine.Thread {
	t.Helper()
	th, found, err := h.app.Store.Load(h.ctx, h.space.Dir)
	if err != nil || !found {
		t.Fatalf("loading the thread: %v, found %v", err, found)
	}
	return th
}

func (h *harness) drafts(t *testing.T) []Review {
	t.Helper()
	ds, err := h.app.Drafts(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func contains(t *testing.T, what, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Errorf("%s doesn't contain %q:\n%s", what, w, s)
		}
	}
}
