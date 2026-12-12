package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/outlet/thoughts"
	"github.com/swmcc/herdr-pundit/internal/store"
)

var kickOff = time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)

// model answers from a script. With block set it waits to be cancelled.
type model struct {
	mu     sync.Mutex
	script []string
	block  bool
}

func (m *model) Name() string { return "fake" }

func (m *model) Complete(ctx context.Context, _ engine.Prompt) (string, error) {
	m.mu.Lock()
	block := m.block
	var a string
	if len(m.script) > 0 {
		a, m.script = m.script[0], m.script[1:]
	}
	m.mu.Unlock()
	if block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if a == "" {
		return "", errors.New("no more answers")
	}
	return a, nil
}

// shelf is an outlet that keeps what it's sent.
type shelf struct {
	mu        sync.Mutex
	name      string
	limits    engine.Limits
	texts     []string
	signedOut bool
}

func (s *shelf) Name() string          { return s.name }
func (s *shelf) Limits() engine.Limits { return s.limits }
func (s *shelf) Post(ctx context.Context, p outlet.Post) (outlet.Ref, error) {
	return s.Reply(ctx, "", p)
}

func (s *shelf) Reply(_ context.Context, _ outlet.Ref, p outlet.Post) (outlet.Ref, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signedOut {
		return "", thoughts.ErrSignedOut
	}
	s.texts = append(s.texts, p.Text)
	return outlet.Ref(fmt.Sprintf("%s:%d", s.name, len(s.texts))), nil
}

func (s *shelf) SignIn(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signedOut = false
	return nil
}

func (s *shelf) posted() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.texts...)
}

// git is a fixed history: HEAD is the last commit.
type git struct{ commits []engine.Commit }

func (g *git) Head(context.Context, string) (string, error) {
	if len(g.commits) == 0 {
		return "", gitlog.ErrNoCommits
	}
	return g.commits[len(g.commits)-1].Hash, nil
}

func (g *git) Since(ctx context.Context, dir, from string) (engine.Batch, error) {
	head, err := g.Head(ctx, dir)
	if err != nil {
		return engine.Batch{}, err
	}
	b := engine.Batch{From: from, To: head}
	seen := from == ""
	for _, c := range g.commits {
		if seen {
			b.Commits = append(b.Commits, c)
		}
		seen = seen || c.Hash == from
	}
	return b, nil
}

type noFiles struct{}

func (noFiles) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

type fixture struct {
	app      *app.App
	model    *model
	markdown *shelf
	thoughts *shelf
	git      *git
	space    app.Space
	now      time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	cfg, err := config.Load(noFiles{}, func(k string) string { return map[string]string{"HOME": "/home/swm"}[k] })
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		model:    &model{},
		markdown: &shelf{name: "markdown"},
		thoughts: &shelf{name: "thoughts", limits: engine.Limits{Max: 140}},
		git:      &git{commits: []engine.Commit{{Hash: "a0a0a0a", Subject: "initial commit"}}},
		space:    app.Space{Dir: "/Users/swm/Code/swm.cc", Label: "swm.cc"},
		now:      kickOff,
	}
	f.app = &app.App{
		Store:   st,
		Git:     f.git,
		Config:  cfg,
		Outlets: map[string]outlet.Outlet{"markdown": f.markdown, "thoughts": f.thoughts},
		Backend: func(config.Model) (backend.Backend, error) { return f.model, nil },
		Now:     func() time.Time { return f.now },
	}
	return f
}

func (f *fixture) start(t *testing.T) {
	t.Helper()
	if _, err := f.app.Start(context.Background(), f.space, app.StartRequest{Brief: "Adding dark mode tonight", Pundit: "sport", Outlets: []string{"markdown", "thoughts"}}); err != nil {
		t.Fatal(err)
	}
	f.git.commits = append(f.git.commits,
		engine.Commit{Hash: "a41c9e2", Subject: "add vite build pipeline"},
		engine.Commit{Hash: "e9f20aa", Subject: "bump deps"},
	)
	f.now = kickOff.Add(25 * time.Minute)
}

// popup opens a popup with no spinner ticks and runs its loading.
func (f *fixture) popup(t *testing.T, kind string) *Model {
	t.Helper()
	m := New(kind, f.app, f.space)
	m.tick = nil
	m.now = func() time.Time { return kickOff }
	drive(m, m.Init())
	return m
}

// drive runs a command and everything that follows from it, as Bubble Tea would.
func drive(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	switch msg := msg.(type) {
	case nil, tea.QuitMsg:
		return
	case tea.BatchMsg:
		for _, c := range msg {
			drive(m, c)
		}
		return
	}
	_, next := m.Update(msg)
	drive(m, next)
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "space":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		_, cmd := m.Update(msg)
		drive(m, cmd)
	}
}

func typeText(m *Model, s string) {
	for _, r := range s {
		if r == ' ' {
			press(m, "space")
			continue
		}
		press(m, string(r))
	}
}

func shows(t *testing.T, m *Model, want ...string) {
	t.Helper()
	v := m.View()
	for _, w := range want {
		if !strings.Contains(v, w) {
			t.Errorf("the popup doesn't show %q:\n%s", w, v)
		}
	}
}

const judged = `{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"}],"reply":"Two commits and not a single colour! The crowd is restless ⚽"}`

func TestStartPopup(t *testing.T) {
	f := newFixture(t)
	m := f.popup(t, Start)
	shows(t, m, "New thread · swm.cc", "Brief:", "▸ 🎙️ sport", "[x] markdown", "[ ] thoughts")

	typeText(m, "Adding dark mode tonight")
	press(m, "tab", "tab", "down", "space") // pick thoughts too
	shows(t, m, "[x] thoughts", "24/140")
	press(m, "enter")
	shows(t, m, "The thread has started")
	if got := f.thoughts.posted(); len(got) != 1 || got[0] != "Adding dark mode tonight" {
		t.Errorf("thoughts got %q", got)
	}

	again := f.popup(t, Start)
	shows(t, again, "already has a thread")
}

func TestSayAndReview(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.model.script = []string{"Added a build pipeline and bumped deps.", judged}

	m := f.popup(t, Say)
	shows(t, m, "swm.cc · Adding dark mode tonight", "Instruction (optional):", "▸ until I change it")
	press(m, "enter")
	shows(t, m, "BRIEF 0-1 DRIFT · 25'", "drift    a41c9e2  add vite build pipeline", "support  e9f20aa  bump deps",
		"🎙️ Two commits and not a single colour!", "[a] approve")

	// Change a call.
	press(m, "c", "down", "f")
	shows(t, m, "BRIEF 1-1 DRIFT · 25'", "for      e9f20aa")

	// An edit that breaks a rule is refused, and the draft stays.
	press(m, "e")
	press(m, "ctrl+u")
	m.edit.set("No colour #darkmode")
	press(m, "enter")
	shows(t, m, "hashtags (#darkmode)")
	press(m, "esc")
	shows(t, m, "🎙️ Two commits and not a single colour!")

	press(m, "a")
	shows(t, m, "Posted. markdown and thoughts have it.")
	if got := f.thoughts.posted(); len(got) != 2 || !strings.HasPrefix(got[1], "🎙️ Two commits") {
		t.Errorf("thoughts got %q", got)
	}
}

func TestSayWithNothingNew(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.git.commits = f.git.commits[:1]
	m := f.popup(t, Say)
	press(m, "enter")
	shows(t, m, "Nothing new has been committed", "Press any key to close.")
}

func TestCheckpointOffBrief(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.model.script = []string{`{"off_brief":true,"verdict":"Auth? The brief was dark mode."}`}
	m := f.popup(t, Checkpoint)
	typeText(m, "users need auth")
	press(m, "enter")
	shows(t, m, "off the brief", "Auth? The brief was dark mode.", "[y] post it anyway")
	if n := len(f.markdown.posted()); n != 1 {
		t.Fatalf("an off brief checkpoint was posted before asking")
	}
	press(m, "y")
	shows(t, m, "Checkpoint posted.")
	if got := f.markdown.posted(); len(got) != 2 || got[1] != "🙋 users need auth" {
		t.Errorf("markdown got %q", got)
	}
}

func TestRebriefPopup(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	m := f.popup(t, Rebrief)
	typeText(m, "Auth, properly")
	press(m, "enter")
	shows(t, m, "The brief has changed")
	if got := f.thoughts.posted(); len(got) != 2 || got[1] != "🔄 Auth, properly" {
		t.Errorf("thoughts got %q", got)
	}
}

func TestSignInAndPostAgain(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.thoughts.signedOut = true
	m := f.popup(t, Rebrief)
	typeText(m, "Auth, properly")
	press(m, "enter")
	shows(t, m, "Posted to markdown", "thoughts didn't take it", "[i] sign in")
	press(m, "i")
	shows(t, m, "Everything's posted now.")
	if got := f.thoughts.posted(); len(got) != 2 {
		t.Errorf("thoughts got %q after signing in", got)
	}
	if got := f.markdown.posted(); len(got) != 2 {
		t.Errorf("markdown got %q, want no double post", got)
	}
}

func TestDraftsPopup(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.model.script = []string{"Added a build pipeline and bumped deps.", judged}
	if _, err := f.app.Say(context.Background(), f.space, app.SayRequest{}); err != nil {
		t.Fatal(err)
	}
	m := f.popup(t, Drafts)
	shows(t, m, "2 commits · BRIEF 0-1 DRIFT", "Two commits and not a single colour")
	press(m, "enter")
	shows(t, m, "[a] approve", "[esc] back")
	press(m, "s")
	shows(t, m, "Skipped.", "No drafts waiting.")
}

func TestEscCancelsTheModel(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.model.block = true
	m := f.popup(t, Say)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	shows(t, m, "esc cancels")

	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	press(m, "esc")
	select {
	case msg := <-done:
		m.Update(msg)
	case <-time.After(5 * time.Second):
		t.Fatal("Esc didn't stop the model")
	}
	shows(t, m, "Cancelled")
	if m.busy != "" {
		t.Error("still busy after cancelling")
	}
}
