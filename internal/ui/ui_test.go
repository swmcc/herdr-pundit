package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/github"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/outlet/markdown"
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
			b.Stat = append(b.Stat, engine.FileStat{Path: c.Hash + ".css", Added: 60, Deleted: 4})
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
		case "ctrl+g":
			msg = tea.KeyMsg{Type: tea.KeyCtrlG}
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
	// A sentence may wrap anywhere, so it's looked for with the line breaks
	// and padding taken out too.
	flat := oneLine(v)
	for _, w := range want {
		if !strings.Contains(v, w) && !strings.Contains(flat, oneLine(w)) {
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
	shows(t, again, "🎙️ swm.cc · Adding dark mode tonight", "On the record:", "[e] end it", "[x] discard it all")
}

// approved gives the fixture's thread a reply on the record and a draft
// waiting.
func (f *fixture) approved(t *testing.T) {
	t.Helper()
	f.start(t)
	ctx := context.Background()
	f.model.script = []string{"Added a build pipeline and bumped deps.", judged}
	r, err := f.app.Say(ctx, f.space, app.SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.app.Approve(ctx, f.space, r.Draft.ID); err != nil {
		t.Fatal(err)
	}
	f.git.commits = append(f.git.commits, engine.Commit{Hash: "d0d0d0d", Subject: "dark mode tokens"})
	f.model.script = []string{"Added colour tokens.", `{"calls":[{"commit":"d0d0d0d","call":"for"}],"reply":"A colour at last!"}`}
	if _, err := f.app.Say(ctx, f.space, app.SayRequest{}); err != nil {
		t.Fatal(err)
	}
}

// live reports whether the Space still has a live thread.
func (f *fixture) live(t *testing.T) bool {
	t.Helper()
	_, err := f.app.Thread(context.Background(), f.space)
	if err != nil && !errors.Is(err, app.ErrNoThread) {
		t.Fatal(err)
	}
	return err == nil
}

func TestStartOnALiveThread(t *testing.T) {
	f := newFixture(t)
	f.approved(t)
	m := f.popup(t, Start)
	shows(t, m, "🎙️ swm.cc · Adding dark mode tonight", "Score now: BRIEF 0-1 DRIFT", "1 draft waiting.",
		"20:00  Brief", "Reply  BRIEF 0-1 DRIFT (1 support) · 25'", "drift    a41c9e2  add vite build pipeline", "On markdown and thoughts.")

	press(m, "e")
	shows(t, m, "Ended. Final score:", "any waiting drafts are gone", "[n] start a new thread   [esc] close")
	if f.live(t) {
		t.Fatal("the thread is still live after e")
	}
	press(m, "n")
	shows(t, m, "New thread · swm.cc", "Brief:")
	typeText(m, "Auth properly")
	press(m, "enter")
	shows(t, m, "The thread has started")
	if got := f.markdown.posted(); got[len(got)-1] != "Auth properly" {
		t.Errorf("markdown got %q, want the new brief last", got)
	}
}

func TestStartPreviewKeys(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		// want is what the popup shows after the keys.
		want []string
		// live is whether the thread is still live after the keys.
		live bool
	}{
		{name: "esc closes and changes nothing", keys: []string{"esc"}, want: []string{"On the record:"}, live: true},
		{name: "x asks first", keys: []string{"x"}, live: true, want: []string{
			"Discard this thread?",
			"The thread and its 1 draft are deleted from the pundit's store, as if it never started.",
			"Posts already on markdown and thoughts stay there. Thoughts can't be unposted.",
			"[y] discard   [any other key] back",
		}},
		{name: "any other key backs out of the discard", keys: []string{"x", "q"}, want: []string{"On the record:", "[x] discard it all"}, live: true},
		{name: "esc backs out of the discard", keys: []string{"x", "esc"}, want: []string{"On the record:"}, live: true},
		{name: "m does nothing without a Markdown file, so it backs out", keys: []string{"x", "m"}, want: []string{"On the record:"}, live: true},
		{name: "y discards it", keys: []string{"x", "y"}, want: []string{"Discarded.", "as if it never started", "[n] start a new thread"}},
		{name: "after a discard n starts a new one", keys: []string{"x", "y", "n"}, want: []string{"New thread · swm.cc", "Brief:"}},
		{name: "keys that mean nothing leave the preview alone", keys: []string{"a", "s", "enter"}, want: []string{"On the record:"}, live: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.approved(t)
			m := f.popup(t, Start)
			press(m, tt.keys...)
			shows(t, m, tt.want...)
			if got := f.live(t); got != tt.live {
				t.Errorf("live = %v, want %v", got, tt.live)
			}
		})
	}
}

func TestDiscardWithTheMarkdownFile(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		wantGone bool
		want     string
	}{
		{name: "y keeps the file", key: "y", want: "Discarded."},
		{name: "m deletes the file", key: "m", wantGone: true, want: "Deleted "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			root := t.TempDir()
			f.app.Outlets["markdown"] = markdown.New(root)
			f.start(t)
			m := f.popup(t, Start)
			p, err := f.app.Preview(context.Background(), f.space)
			if err != nil || p.MarkdownFile == "" {
				t.Fatalf("no Markdown file: %v", err)
			}
			press(m, "x")
			shows(t, m, "Markdown file is kept unless you ask for it to go too:", "tonight.md",
				"y  discard it, keep the Markdown file", "m  discard it and delete the Markdown file",
				"[y] discard   [m] discard and delete the file   [any other key] back")
			press(m, tt.key)
			shows(t, m, tt.want)
			_, err = os.Stat(p.MarkdownFile)
			if gone := errors.Is(err, os.ErrNotExist); gone != tt.wantGone {
				t.Errorf("file gone = %v, want %v", gone, tt.wantGone)
			}
			if f.live(t) {
				t.Error("the thread is still live")
			}
		})
	}
}

// TestPreviewFitsThePopup draws a long thread at the popup's size and at the
// size in the manifest. It never draws more than fits, and scrolls to the end.
func TestPreviewFitsThePopup(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 22}, {Width: 90, Height: 28}} {
		t.Run(fmt.Sprintf("%dx%d", size.Width, size.Height), func(t *testing.T) {
			f := newFixture(t)
			f.approved(t)
			for i := range 6 {
				if err := f.app.PostCheckpoint(context.Background(), f.space, fmt.Sprintf("checkpoint number %d, a long one that will need to wrap when the popup is narrow", i), app.Verdict{}); err != nil {
					t.Fatal(err)
				}
			}
			m := f.popup(t, Start)
			m.Update(size)
			fits := func() {
				t.Helper()
				v := m.View()
				if n := lipgloss.Height(v); n > size.Height {
					t.Errorf("the popup draws %d lines and has %d:\n%s", n, size.Height, v)
				}
				if w := lipgloss.Width(v); w > size.Width {
					t.Errorf("the popup draws %d columns and has %d:\n%s", w, size.Width, v)
				}
			}
			fits()
			shows(t, m, "Score now:", "More below.")
			t.Logf("at the top:\n%s", m.View())
			press(m, "G")
			fits()
			shows(t, m, "The ledger, written blind:", "Added a build pipeline and bumped deps.")
			if strings.Contains(m.View(), "More below.") {
				t.Error("still more below at the end")
			}
			press(m, "g")
			shows(t, m, "Score now:")
			press(m, "x")
			fits()
		})
	}
}

func TestSayAndReview(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.model.script = []string{"Added a build pipeline and bumped deps.", judged}

	m := f.popup(t, Say)
	shows(t, m, "swm.cc · Adding dark mode tonight", "Instruction (optional):", "▸ until I change it")
	press(m, "enter")
	shows(t, m, "BRIEF 0-1 DRIFT (1 support) · 25'", "drift    a41c9e2  add vite build pipeline", "support  e9f20aa  bump deps",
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

// TestReviewSaysWhatTheScoreIs checks the draft says the score is only a count
// of commits, with the size of the new work beside it.
func TestReviewSaysWhatTheScoreIs(t *testing.T) {
	const note = "It counts commits, so one big commit or twenty small ones score differently."
	f := newFixture(t)
	f.start(t)
	f.model.script = []string{"Added a build pipeline and bumped deps.", judged}
	m := f.popup(t, Say)
	press(m, "enter")
	shows(t, m, "BRIEF 0-1 DRIFT (1 support) · 25'   new work: 2 files, +120 -8", note)

	// The drafts popup shows the same draft, and it still says so.
	m = f.popup(t, Drafts)
	press(m, "enter")
	shows(t, m, "new work: 2 files, +120 -8", note)
}

func TestStatSize(t *testing.T) {
	tests := []struct {
		name string
		stat []engine.FileStat
		want string
	}{
		{name: "nothing changed says nothing", want: ""},
		{name: "one file", stat: []engine.FileStat{{Path: "a", Added: 3, Deleted: 1}}, want: "1 file, +3 -1"},
		{name: "files add up", stat: []engine.FileStat{{Path: "a", Added: 3, Deleted: 1}, {Path: "b", Added: 10}}, want: "2 files, +13 -1"},
		{name: "a binary file has no lines but counts as a file", stat: []engine.FileStat{{Path: "a", Added: 3}, {Path: "b.png", Binary: true}}, want: "2 files, +3 -0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := statSize(tt.stat); got != tt.want {
				t.Errorf("statSize = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestReviewFitsThePopup draws a full draft at the size in the manifest: more
// commits than are shown at once, a one-off instruction, a description as long as
// is kept and a reply as long as Thoughts takes.
func TestReviewFitsThePopup(t *testing.T) {
	size := tea.WindowSizeMsg{Width: 90, Height: 28}
	f := newFixture(t)
	f.start(t)
	var calls []string
	for i := range 20 {
		hash := fmt.Sprintf("b0b0b%02d", i)
		f.git.commits = append(f.git.commits, engine.Commit{Hash: hash, Subject: strings.Repeat("a long subject ", 10)})
		calls = append(calls, fmt.Sprintf(`{"commit":%q,"call":"drift"}`, hash))
	}
	f.model.script = []string{
		strings.TrimSpace(strings.Repeat("described ", 60)),
		fmt.Sprintf(`{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"},%s],"reply":%q}`,
			strings.Join(calls, ","), strings.TrimSpace(strings.Repeat("word ", 27))),
	}
	m := f.popup(t, Say)
	m.Update(size)
	typeText(m, "Be brutal")
	press(m, "tab", "down", "enter")
	shows(t, m, "[a] approve", "… 15 more", "Asked for this reply only: Be brutal")
	press(m, "c", "down", "down", "down", "down", "down", "down", "down", "down")
	v := m.View()
	if n := lipgloss.Height(v); n > size.Height {
		t.Errorf("the popup draws %d lines and has %d:\n%s", n, size.Height, v)
	}
	if w := lipgloss.Width(v); w > size.Width {
		t.Errorf("the popup draws %d columns and has %d:\n%s", w, size.Width, v)
	}
	t.Logf("%d lines:\n%s", lipgloss.Height(v), v)
}

func TestReviewShowsTheOneOff(t *testing.T) {
	const asked = "Asked for this reply only: Be brutal"
	described := "Added a build pipeline and bumped deps."
	f := newFixture(t)
	f.start(t)
	f.model.script = []string{described, judged, described, judged, described, judged}

	m := f.popup(t, Say)
	typeText(m, "Be brutal")
	press(m, "tab", "down", "enter")
	shows(t, m, "What happened: "+described, asked)
	press(m, "r")
	shows(t, m, "🎙️ Two commits", asked)

	// The drafts popup is a fresh process with only the store to go on.
	m = f.popup(t, Drafts)
	press(m, "enter")
	shows(t, m, asked)
	press(m, "r")
	shows(t, m, "🎙️ Two commits", asked)

	// A standing instruction lives on the thread, so the draft has no one-off.
	f.model.script = []string{described, judged}
	m = f.popup(t, Say)
	press(m, "enter")
	if v := m.View(); strings.Contains(oneLine(v), "this reply only:") {
		t.Errorf("a draft with no one-off shows one:\n%s", v)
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

// TestEscTooLate presses Esc after an end or a discard has gone through but before
// the popup has heard, then presses the key again. The popup says it went through.
func TestEscTooLate(t *testing.T) {
	tests := []struct {
		name string
		// first gets to the question, if there is one, and key does it.
		first, key string
		want       string
	}{
		{name: "end", key: "e", want: "Ended. Final score:"},
		{name: "discard", first: "x", key: "y", want: "Discarded."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.start(t)
			m := f.popup(t, Start)
			if tt.first != "" {
				press(m, tt.first)
			}
			_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tt.key)})
			results := finish(cmd)
			if f.live(t) {
				t.Fatal("the thread is still live")
			}

			press(m, "esc")
			shows(t, m, "Stopping, if it isn't too late")
			press(m, tt.key)
			for _, msg := range results {
				_, next := m.Update(msg)
				drive(m, next)
			}
			shows(t, m, tt.want, "[n] start a new thread")
			if v := m.View(); strings.Contains(v, "no thread yet") {
				t.Errorf("the popup says there was no thread:\n%s", v)
			}
		})
	}
}

// TestEscInTime presses Esc while a discard is still waiting for a post to finish.
// Nothing goes, and the popup says it was cancelled and shows the thread.
func TestEscInTime(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	release, err := f.app.Store.PostLock(context.Background(), f.space.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	m := f.popup(t, Start)
	press(m, "x")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	done := make(chan []tea.Msg, 1)
	go func() { done <- finish(cmd) }()
	press(m, "esc")
	select {
	case msgs := <-done:
		for _, msg := range msgs {
			_, next := m.Update(msg)
			drive(m, next)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Esc didn't stop the discard")
	}
	shows(t, m, "Cancelled", "On the record:")
	if !f.live(t) {
		t.Error("the thread went anyway")
	}
}

// finish runs a command's work and returns the results without giving them to the
// popup.
func finish(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	for _, c := range batch {
		out = append(out, finish(c)...)
	}
	return out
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

func TestWhistlePopup(t *testing.T) {
	f := newFixture(t)
	f.approved(t)
	m := f.popup(t, Whistle)
	shows(t, m, "what was meant, what happened and where they parted", "[enter] draft the verdict")

	f.model.script = []string{`{"reply":"Dark mode was the plan. We got a pipeline ⚽"}`}
	press(m, "enter")
	shows(t, m, "🎙️ Dark mode was the plan.", "1 commit hadn't been called when this was drafted, so the verdict leaves it out.", "[a] approve   [e] edit   [r] try again")
	if strings.Contains(m.View(), "change a call") || strings.Contains(m.View(), "new work:") {
		t.Errorf("a whistle has no calls and no new work:\n%s", m.View())
	}

	press(m, "a")
	shows(t, m, "Posted. markdown and thoughts have it.")
	if got := f.thoughts.posted(); !strings.HasPrefix(got[len(got)-1], "🎙️ Dark mode was the plan") {
		t.Errorf("thoughts got %q", got)
	}
	if !f.live(t) {
		t.Error("the whistle ended the thread")
	}
}

func TestWhistleBeforeAnyReply(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	m := f.popup(t, Whistle)
	press(m, "enter")
	shows(t, m, "no reply has been approved", "Press any key to close.")
}

func TestWhistleInTheDraftsList(t *testing.T) {
	f := newFixture(t)
	f.approved(t)
	f.now = f.now.Add(time.Minute) // drafts are listed oldest first
	f.model.script = []string{`{"reply":"We got a pipeline ⚽"}`}
	if _, err := f.app.Whistle(context.Background(), f.space); err != nil {
		t.Fatal(err)
	}
	m := f.popup(t, Drafts)
	shows(t, m, "· 1 commit ·", "· final whistle ·")
	press(m, "down", "enter", "s")
	shows(t, m, "Skipped. Nothing was posted.", "· 1 commit ·")
}

func TestWhistleFormSaysWhatDidntGoOut(t *testing.T) {
	f := newFixture(t)
	f.thoughts.signedOut = true
	f.git.commits = append(f.git.commits, engine.Commit{Hash: "a41c9e2", Subject: "add vite build pipeline"})
	_, _ = f.app.Start(context.Background(), f.space, app.StartRequest{Brief: "Dark mode", Pundit: "sport", Outlets: []string{"markdown", "thoughts"}})
	shows(t, f.popup(t, Whistle), "1 post didn't reach thoughts yet.")
}

func TestBriefFromGitHub(t *testing.T) {
	f := newFixture(t)
	asked := 0
	f.app.Briefs = func(context.Context, string) ([]github.Suggestion, error) {
		asked++
		return []github.Suggestion{{Source: "issue #43", Text: "Add dark mode"}, {Source: "pull request #70", Text: "Dark mode toggle"}}, nil
	}
	m := f.popup(t, Start)
	typeText(m, "My own words")
	if asked != 0 {
		t.Fatal("GitHub was asked before the key was pressed")
	}
	press(m, "ctrl+g")
	shows(t, m, "From issue #43. Edit it as you like. Ctrl-G for the next (1 of 3).", "Add dark mode")
	typeText(m, " tonight")
	press(m, "ctrl+g")
	shows(t, m, "From pull request #70.")
	press(m, "ctrl+g")
	if got := m.brief.String(); got != "My own words" {
		t.Errorf("what was typed came back as %q", got)
	}
	press(m, "ctrl+g")
	if got := f.markdown.posted(); len(got) != 0 {
		t.Fatalf("posted %q before enter", got)
	}
	press(m, "enter")
	if got := f.markdown.posted(); len(got) != 1 || got[0] != "Add dark mode tonight" {
		t.Errorf("posted %q, want the edited suggestion", got)
	}
	if asked != 1 {
		t.Errorf("GitHub was asked %d times, want once", asked)
	}
}

func TestBriefFromGitHubFails(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.app.Briefs = func(context.Context, string) ([]github.Suggestion, error) { return nil, github.ErrNothingFound }
	m := f.popup(t, Rebrief)
	typeText(m, "Auth now")
	press(m, "ctrl+g")
	shows(t, m, "has no pull request on GitHub", "Auth now")
	press(m, "enter")
	if got := f.markdown.posted(); got[len(got)-1] != "🔄 Auth now" {
		t.Errorf("posted %q", got)
	}
}

func TestRebriefFromGitHub(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.app.Briefs = func(context.Context, string) ([]github.Suggestion, error) {
		return []github.Suggestion{{Source: "issue #43", Text: "Sign in with GitHub"}}, nil
	}
	m := f.popup(t, Rebrief)
	press(m, "ctrl+g")
	shows(t, m, "From issue #43. Edit it as you like.", "Sign in with GitHub")
	press(m, "enter")
	if got := f.markdown.posted(); got[len(got)-1] != "🔄 Sign in with GitHub" {
		t.Errorf("posted %q", got)
	}
}

// TestALateBriefIsDropped has the lookup finish just before Esc, with its result
// still on the way. It mustn't replace what's typed next.
func TestALateBriefIsDropped(t *testing.T) {
	f := newFixture(t)
	f.app.Briefs = func(context.Context, string) ([]github.Suggestion, error) {
		return []github.Suggestion{{Source: "issue #43", Text: "Not this"}}, nil
	}
	m := f.popup(t, Start)
	typeText(m, "My own")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	late := finish(cmd)
	press(m, "esc")
	typeText(m, " words")
	for _, msg := range late {
		m.Update(msg)
	}
	if got := m.brief.String(); got != "My own words" {
		t.Errorf("the field says %q", got)
	}
}

// TestALongBriefFitsTheRebriefPopup uses the popup's size from herdr-plugin.toml,
// less a row and column each side for the border, and the longest suggestion.
func TestALongBriefFitsTheRebriefPopup(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	f.app.Briefs = func(context.Context, string) ([]github.Suggestion, error) {
		return []github.Suggestion{{Source: "issue #43 and its description", Text: strings.TrimSpace(strings.Repeat("brief ", 50))}, {Source: "x", Text: "x"}}, nil
	}
	m := f.popup(t, Rebrief)
	m.Update(tea.WindowSizeMsg{Width: 78, Height: 20})
	press(m, "ctrl+g", "enter") // too long for Thoughts, so there's an error as well
	shows(t, m, "Make it shorter")
	if h := lipgloss.Height(m.View()); h > 20 {
		t.Errorf("the popup is %d rows, and 20 fit:\n%s", h, m.View())
	}
}
