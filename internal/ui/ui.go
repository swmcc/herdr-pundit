// Package ui is the pundit's popups: start a thread, have your say, checkpoint,
// change the brief, drafts and the final whistle. They're thin over internal/app, which does the
// work. Every post is behind a keypress, and Esc cancels whatever the model is
// doing.
package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/github"
)

// The popups, by their entrypoint in herdr-plugin.toml.
const (
	Start      = "start"
	Say        = "say"
	Checkpoint = "checkpoint"
	Rebrief    = "rebrief"
	Drafts     = "drafts"
	Whistle    = "whistle"
)

// Popups lists every popup, for the command line's help.
var Popups = []string{Start, Say, Checkpoint, Rebrief, Drafts, Whistle}

var (
	faint       = lipgloss.NewStyle().Faint(true)
	bold        = lipgloss.NewStyle().Bold(true)
	warn        = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	bad         = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	good        = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	spinFrames  = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
)

// screen is what the popup is showing.
type screen int

const (
	scrLoading screen = iota
	scrForm
	scrReview
	scrList
	scrAsk
	scrPostFailed
	scrHistory
	scrDone
	// scrPreview shows a live thread on start, to end it or throw it away.
	scrPreview
	// scrDiscard asks before a thread is thrown away.
	scrDiscard
	// scrCleared says the thread ended or went, and offers a new one.
	scrCleared
)

// reviewMode is what keys do on the review screen.
type reviewMode int

const (
	reviewKeys reviewMode = iota
	reviewEdit
	reviewCalls
)

// Messages from the work the popup starts.
type (
	progressMsg string
	tickMsg     struct{}
	loadedMsg   struct {
		status  app.Status
		drafts  []app.Review
		preview *app.Preview
		err     error
	}
	// clearedMsg is the result of ending or discarding the thread on start.
	clearedMsg struct {
		done string
		err  error
	}
	reviewMsg struct {
		review app.Review
		err    error
	}
	verdictMsg struct {
		verdict app.Verdict
		err     error
	}
	postedMsg struct {
		done string
		err  error
	}
	doneMsg struct {
		done string
		err  error
	}
	signedInMsg struct{ err error }
	// briefsMsg is what GitHub had to start a brief from.
	briefsMsg struct {
		briefs []github.Suggestion
		err    error
	}
	// opMsg is the result of work, tagged with the op that started it.
	opMsg struct {
		op  int
		msg tea.Msg
	}
)

// Model is one popup.
type Model struct {
	app    *app.App
	space  app.Space
	kind   string
	width  int
	height int

	screen screen
	status app.Status
	// err is the last thing that went wrong, shown until the next key.
	err error
	// final is the message on the done screen.
	final string

	// busy says what's running. cancel stops it. op counts the work started, so
	// the result of work that was cancelled is never mistaken for the latest.
	op     int
	busy   string
	cancel context.CancelFunc
	// settle is set while work that changes the thread for good is running. Esc
	// still cancels it, but the popup waits to hear whether it went through.
	settle  bool
	spin    int
	started time.Time
	// tick makes the spinner turn. Tests leave it nil.
	tick func() tea.Cmd
	now  func() time.Time

	// The start form.
	brief     input
	pundits   []app.PunditChoice
	punditIdx int
	outlets   []app.OutletChoice
	picked    map[string]bool
	outletIdx int
	focus     int

	// Briefs from GitHub, for start and rebrief. The last is what you'd typed, so
	// going round them never loses it. briefIdx is the one in the field.
	briefs   []github.Suggestion
	briefIdx int

	// The say form.
	instr    input
	oneOff   bool
	fromList bool

	// The checkpoint and rebrief forms.
	text    input
	verdict app.Verdict

	// A draft under review.
	review  app.Review
	mode    reviewMode
	callIdx int
	edit    input

	// The drafts list.
	list    []app.Review
	listIdx int

	// A post that didn't reach every outlet.
	postErr *app.PostError

	// The live thread start found, and how far down it's scrolled.
	preview app.Preview
	scroll  int
}

// New makes the popup called kind for the Space.
func New(kind string, a *app.App, sp app.Space) *Model {
	m := &Model{
		app:    a,
		space:  sp,
		kind:   kind,
		width:  76,
		height: 22,
		screen: scrLoading,
		picked: map[string]bool{},
		tick: func() tea.Cmd {
			return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
		},
		now: time.Now,
	}
	m.brief.placeholder = "What are you about to do?"
	m.instr.placeholder = "Leave blank for none"
	m.text.placeholder = "What are you about to do next?"
	if kind == Rebrief {
		m.text.placeholder = "What's the job now?"
	}
	return m
}

// Run shows the popup until it's closed. The app's progress goes to the
// spinner while it runs.
func Run(kind string, a *app.App, sp app.Space) error {
	m := New(kind, a, sp)
	p := tea.NewProgram(m, tea.WithAltScreen())
	// Progress isn't cleared afterwards: work cancelled by Ctrl-C may still be
	// winding down, and Send does nothing once the program has stopped.
	a.Progress = func(s string) { p.Send(progressMsg(s)) }
	_, err := p.Run()
	return err
}

// RunError shows an error in a popup until a key is pressed, so it isn't lost
// when the popup closes.
func RunError(title string, err error) error {
	m := &Model{screen: scrDone, width: 76, err: err, kind: title, now: time.Now}
	_, runErr := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return runErr
}

// Init loads what the popup needs.
func (m *Model) Init() tea.Cmd {
	if m.app == nil {
		return nil
	}
	if m.kind == Start {
		var def string
		m.pundits, m.outlets, def = m.app.Choices()
		for i, p := range m.pundits {
			if p.Name == def {
				m.punditIdx = i
			}
		}
		for _, o := range m.outlets {
			m.picked[o.Name] = o.Default
		}
	}
	return m.load()
}

// load reads the Space's thread, and the drafts for the drafts popup.
func (m *Model) load() tea.Cmd {
	a, sp, kind := m.app, m.space, m.kind
	return func() tea.Msg {
		ctx := context.Background()
		if kind == Start {
			p, err := a.Preview(ctx, sp)
			switch {
			case errors.Is(err, app.ErrNoThread):
				return loadedMsg{}
			case err != nil:
				return loadedMsg{err: err}
			}
			return loadedMsg{status: app.Status{Thread: p.Thread, Score: p.Score, Drafts: p.Drafts}, preview: &p}
		}
		st, err := a.Status(ctx, sp)
		if err != nil {
			return loadedMsg{err: err}
		}
		var ds []app.Review
		if kind == Drafts {
			ds, err = a.Drafts(ctx, sp)
		}
		return loadedMsg{status: st, drafts: ds, err: err}
	}
}

// run starts slow work: it shows the spinner and gives the work a context that
// Esc cancels.
func (m *Model) run(label string, work func(ctx context.Context) tea.Msg) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	m.op++
	op := m.op
	m.busy, m.cancel, m.started, m.err = label, cancel, m.now(), nil
	cmds := []tea.Cmd{func() tea.Msg { return opMsg{op: op, msg: work(ctx)} }}
	if m.tick != nil {
		cmds = append(cmds, m.tick())
	}
	return tea.Batch(cmds...)
}

func (m *Model) idle() {
	if m.cancel != nil {
		m.cancel()
	}
	m.busy, m.cancel, m.settle = "", nil, false
}

// runSettled is run for ending or discarding a thread, which may already have
// happened by the time you press Esc. No other key does anything until the result
// is in, so the popup always says what became of the thread.
func (m *Model) runSettled(label string, work func(ctx context.Context) tea.Msg) tea.Cmd {
	cmd := m.run(label, work)
	m.settle = true
	return cmd
}

// Update handles keys and the results of work.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(40, msg.Width-2)
		m.height = max(10, msg.Height)
		m.scroll = min(m.scroll, m.maxScroll())
		return m, nil
	case progressMsg:
		if m.busy != "" {
			m.busy = string(msg)
		}
		return m, nil
	case tickMsg:
		if m.busy == "" || m.tick == nil {
			return m, nil
		}
		m.spin++
		return m, m.tick()
	case tea.KeyMsg:
		return m, m.key(msg)
	case opMsg:
		if msg.op != m.op {
			return m, nil
		}
		return m, m.result(msg.msg)
	}
	return m, m.result(msg)
}

// result handles the work the popup started, once it's done.
func (m *Model) result(msg tea.Msg) tea.Cmd {
	cancelled := func(err error) bool {
		if errors.Is(err, context.Canceled) {
			m.err = errors.New("cancelled")
			return true
		}
		return false
	}
	switch msg := msg.(type) {
	case loadedMsg:
		m.status, m.list = msg.status, msg.drafts
		if msg.err != nil {
			m.screen, m.err = scrDone, msg.err
			return nil
		}
		m.screen = scrForm
		if msg.preview != nil {
			m.preview, m.screen, m.scroll = *msg.preview, scrPreview, 0
			return nil
		}
		switch m.kind {
		case Drafts:
			m.screen = scrList
		case Say:
			m.instr.set(msg.status.Thread.Instruction)
		}
	case reviewMsg:
		m.idle()
		if cancelled(msg.err) {
			return nil
		}
		var he *app.HistoryError
		switch {
		case errors.As(msg.err, &he):
			m.screen, m.err = scrHistory, msg.err
		case errors.Is(msg.err, app.ErrNothingNew), errors.Is(msg.err, app.ErrNothingToSay), errors.Is(msg.err, app.ErrNothingPlayed):
			m.screen, m.final = scrDone, upperFirst(msg.err.Error())+"."
		case msg.err != nil:
			m.err = msg.err
		default:
			m.review, m.screen, m.mode = msg.review, scrReview, reviewKeys
			if m.callIdx >= len(m.review.Draft.Entry.Calls) {
				m.callIdx = 0
			}
		}
	case verdictMsg:
		m.idle()
		if cancelled(msg.err) {
			return nil
		}
		if msg.err != nil {
			m.err = msg.err
			return nil
		}
		m.verdict = msg.verdict
		if msg.verdict.Known && !msg.verdict.OffBrief {
			return m.postCheckpoint()
		}
		m.screen = scrAsk
	case postedMsg:
		m.idle()
		if cancelled(msg.err) {
			return nil
		}
		var pe *app.PostError
		switch {
		case errors.As(msg.err, &pe):
			m.postErr, m.screen = pe, scrPostFailed
		case msg.err != nil:
			m.err = msg.err
		default:
			m.screen, m.final = scrDone, msg.done
		}
	case doneMsg:
		m.idle()
		if cancelled(msg.err) {
			return nil
		}
		if msg.err != nil {
			m.err = msg.err
			return nil
		}
		if m.fromList {
			return m.reload(msg.done)
		}
		m.screen, m.final = scrDone, msg.done
	case clearedMsg:
		m.idle()
		if msg.err != nil {
			// Look again: a cancel or a failure may have come after part of the
			// change, or another popup may have changed the thread.
			if !cancelled(msg.err) {
				m.err = msg.err
			}
			m.screen = scrLoading
			return m.load()
		}
		m.screen, m.final = scrCleared, msg.done
		m.status, m.preview, m.scroll = app.Status{}, app.Preview{}, 0
	case briefsMsg:
		if m.busy == "" {
			// Esc got in first. It mustn't land on top of what's being typed.
			return nil
		}
		m.idle()
		if cancelled(msg.err) {
			return nil
		}
		if msg.err != nil {
			m.err = msg.err
			return nil
		}
		m.briefs = msg.briefs
		if typed := m.briefField().String(); strings.TrimSpace(typed) != "" {
			m.briefs = append(slices.Clone(m.briefs), github.Suggestion{Source: "what you typed", Text: typed})
		}
		m.briefIdx = -1
		m.nextBrief()
	case signedInMsg:
		m.idle()
		if cancelled(msg.err) {
			return nil
		}
		if msg.err != nil {
			m.err = msg.err
			return nil
		}
		return m.postUnsent()
	}
	return nil
}

// reload goes back to the drafts list with a note.
func (m *Model) reload(note string) tea.Cmd {
	m.screen, m.final, m.fromList = scrLoading, note, false
	return m.load()
}

// key handles a keypress.
func (m *Model) key(k tea.KeyMsg) tea.Cmd {
	if k.Type == tea.KeyCtrlC {
		m.idle()
		return tea.Quit
	}
	if m.busy != "" {
		switch {
		case k.Type != tea.KeyEsc:
		case m.settle:
			m.cancel()
			m.busy = "Stopping, if it isn't too late"
		default:
			m.idle()
			m.err = errors.New("cancelled")
		}
		return nil
	}
	switch m.screen {
	case scrForm:
		return m.formKey(k)
	case scrReview:
		return m.reviewKey(k)
	case scrList:
		return m.listKey(k)
	case scrAsk:
		return m.askKey(k)
	case scrPostFailed:
		return m.postFailedKey(k)
	case scrPreview:
		return m.previewKey(k)
	case scrDiscard:
		return m.discardKey(k)
	case scrCleared:
		switch k.String() {
		case "n":
			m.screen, m.final, m.err = scrForm, "", nil
		case "esc", "q":
			return tea.Quit
		}
	case scrHistory:
		switch {
		case k.String() == "h":
			a, sp := m.app, m.space
			return m.run("Re-anchoring at HEAD", func(ctx context.Context) tea.Msg {
				return doneMsg{done: "Carrying on from HEAD. The commits in between won't be called.", err: a.Reanchor(ctx, sp)}
			})
		case k.Type == tea.KeyEsc || k.String() == "q":
			return tea.Quit
		}
	case scrDone:
		return tea.Quit
	case scrLoading:
		if k.Type == tea.KeyEsc {
			return tea.Quit
		}
	}
	return nil
}

func (m *Model) formKey(k tea.KeyMsg) tea.Cmd {
	m.err = nil
	switch k.Type {
	case tea.KeyEsc:
		return tea.Quit
	case tea.KeyEnter:
		return m.submit()
	}
	if k.Type == tea.KeyCtrlG && (m.kind == Start || m.kind == Rebrief) {
		if len(m.briefs) > 0 {
			m.nextBrief()
			return nil
		}
		a, sp := m.app, m.space
		return m.run("Looking for the branch's issue and pull request", func(ctx context.Context) tea.Msg {
			bs, err := a.SuggestBriefs(ctx, sp)
			return briefsMsg{briefs: bs, err: err}
		})
	}
	switch m.kind {
	case Start:
		return m.startKey(k)
	case Say:
		switch k.Type {
		case tea.KeyTab, tea.KeyShiftTab:
			m.focus = 1 - m.focus
			return nil
		case tea.KeyUp, tea.KeyDown:
			if m.focus == 1 {
				m.oneOff = !m.oneOff
				return nil
			}
		}
		if m.focus == 0 {
			m.instr.key(k)
		}
	case Checkpoint, Rebrief:
		m.text.key(k)
	}
	return nil
}

// briefField is where a brief is typed on this popup.
func (m *Model) briefField() *input {
	if m.kind == Rebrief {
		return &m.text
	}
	return &m.brief
}

// nextBrief puts the next suggestion in the field. An edit to the one before is
// kept, so coming round to it again brings the edit back.
func (m *Model) nextBrief() {
	f := m.briefField()
	if m.briefIdx >= 0 {
		m.briefs[m.briefIdx].Text = f.String()
	}
	m.briefIdx = (m.briefIdx + 1) % len(m.briefs)
	f.set(m.briefs[m.briefIdx].Text)
	m.focus = 0
}

// briefSource says where the brief in the field came from, once one has been taken.
func (m *Model) briefSource() string {
	if len(m.briefs) == 0 {
		return ""
	}
	s := "From " + m.briefs[m.briefIdx].Source + ". Edit it as you like."
	if len(m.briefs) > 1 {
		s += fmt.Sprintf(" Ctrl-G for the next (%d of %d).", m.briefIdx+1, len(m.briefs))
	}
	return m.wrap(faint.Render(s)) + "\n"
}

func (m *Model) startKey(k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyTab:
		m.focus = (m.focus + 1) % 3
		return nil
	case tea.KeyShiftTab:
		m.focus = (m.focus + 2) % 3
		return nil
	}
	switch m.focus {
	case 0:
		m.brief.key(k)
	case 1:
		switch k.Type {
		case tea.KeyUp:
			m.punditIdx = (m.punditIdx + len(m.pundits) - 1) % max(1, len(m.pundits))
		case tea.KeyDown:
			m.punditIdx = (m.punditIdx + 1) % max(1, len(m.pundits))
		}
	case 2:
		switch k.Type {
		case tea.KeyLeft, tea.KeyUp:
			m.outletIdx = (m.outletIdx + len(m.outlets) - 1) % max(1, len(m.outlets))
		case tea.KeyRight, tea.KeyDown:
			m.outletIdx = (m.outletIdx + 1) % max(1, len(m.outlets))
		case tea.KeySpace:
			if len(m.outlets) > 0 {
				n := m.outlets[m.outletIdx].Name
				m.picked[n] = !m.picked[n]
			}
		}
	}
	return nil
}

// submit is Enter on a form. For start, checkpoint and rebrief it's also the
// approval to post what you wrote.
func (m *Model) submit() tea.Cmd {
	a, sp := m.app, m.space
	switch m.kind {
	case Start:
		req := app.StartRequest{Brief: m.brief.String()}
		if len(m.pundits) > 0 {
			req.Pundit = m.pundits[m.punditIdx].Name
		}
		for _, o := range m.outlets {
			if m.picked[o.Name] {
				req.Outlets = append(req.Outlets, o.Name)
			}
		}
		return m.run("Posting the brief", func(ctx context.Context) tea.Msg {
			_, err := a.Start(ctx, sp, req)
			return postedMsg{done: "The thread has started. Get on with it, the pundit's watching.", err: err}
		})
	case Say:
		req := app.SayRequest{Instruction: m.instr.String(), Standing: !m.oneOff}
		return m.run("Reading the new commits", func(ctx context.Context) tea.Msg {
			r, err := a.Say(ctx, sp, req)
			return reviewMsg{review: r, err: err}
		})
	case Checkpoint:
		text := m.text.String()
		return m.run("Checking the checkpoint against the brief", func(ctx context.Context) tea.Msg {
			v, err := a.JudgeCheckpoint(ctx, sp, text)
			return verdictMsg{verdict: v, err: err}
		})
	case Rebrief:
		text := m.text.String()
		return m.run("Posting the new brief", func(ctx context.Context) tea.Msg {
			return postedMsg{done: "The brief has changed, on the record. The score starts again.", err: a.Rebrief(ctx, sp, text)}
		})
	case Whistle:
		return m.run("Weighing up the whole thread", func(ctx context.Context) tea.Msg {
			r, err := a.Whistle(ctx, sp)
			return reviewMsg{review: r, err: err}
		})
	}
	return nil
}

func (m *Model) postCheckpoint() tea.Cmd {
	a, sp, text, v := m.app, m.space, m.text.String(), m.verdict
	done := "Checkpoint posted."
	if v.Known && v.Verdict != "" {
		done = "Checkpoint posted. " + v.Verdict
	}
	return m.run("Posting the checkpoint", func(ctx context.Context) tea.Msg {
		return postedMsg{done: done, err: a.PostCheckpoint(ctx, sp, text, v)}
	})
}

func (m *Model) askKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "y":
		return m.postCheckpoint()
	case "e":
		m.screen = scrForm
	case "esc", "q", "n":
		return tea.Quit
	}
	return nil
}

func (m *Model) reviewKey(k tea.KeyMsg) tea.Cmd {
	a, sp, id := m.app, m.space, m.review.Draft.ID
	switch m.mode {
	case reviewEdit:
		switch k.Type {
		case tea.KeyEsc:
			m.mode, m.err = reviewKeys, nil
		case tea.KeyEnter:
			text := m.edit.String()
			return m.run("Checking your edit against the rules", func(ctx context.Context) tea.Msg {
				r, err := a.Edit(ctx, sp, id, text)
				return reviewMsg{review: r, err: err}
			})
		default:
			m.edit.key(k)
		}
		return nil
	case reviewCalls:
		calls := m.review.Draft.Entry.Calls
		set := func(c engine.Call) tea.Cmd {
			if len(calls) == 0 {
				return nil
			}
			hash, before := calls[m.callIdx].Commit.Hash, m.review
			m.mode = reviewKeys
			return m.run("Changing the call", func(ctx context.Context) tea.Msg {
				r, err := a.Override(ctx, sp, id, hash, c)
				if err != nil {
					return reviewMsg{review: before, err: err}
				}
				return reviewMsg{review: r}
			})
		}
		switch k.String() {
		case "up", "k":
			m.callIdx = (m.callIdx + len(calls) - 1) % max(1, len(calls))
		case "down", "j":
			m.callIdx = (m.callIdx + 1) % max(1, len(calls))
		case "f":
			return set(engine.CallFor)
		case "s":
			return set(engine.CallSupport)
		case "d":
			return set(engine.CallDrift)
		case "esc", "enter":
			m.mode = reviewKeys
		}
		return nil
	}

	m.err = nil
	switch k.String() {
	case "a":
		if m.review.Stale {
			m.err = app.ErrStaleDraft
			return nil
		}
		done := "Posted. " + strings.Join(posted(m.status.Thread), " and ") + " have it."
		return m.run("Posting the reply", func(ctx context.Context) tea.Msg {
			return postedMsg{done: done, err: a.Approve(ctx, sp, id)}
		})
	case "e":
		if m.review.Stale {
			m.err = app.ErrStaleDraft
			return nil
		}
		m.edit.set(m.review.Draft.Entry.Text)
		m.mode = reviewEdit
	case "c":
		if !m.review.Stale && len(m.review.Draft.Entry.Calls) > 0 {
			m.mode = reviewCalls
		}
	case "r":
		return m.run("Trying again", func(ctx context.Context) tea.Msg {
			r, err := a.Retry(ctx, sp, id)
			return reviewMsg{review: r, err: err}
		})
	case "s":
		done := "Skipped. The next draft covers the same commits."
		if m.review.Draft.Entry.Kind == engine.KindWhistle {
			done = "Skipped. Nothing was posted."
		}
		return m.run("Skipping", func(ctx context.Context) tea.Msg {
			return doneMsg{done: done, err: a.Skip(ctx, sp, id)}
		})
	case "esc", "q":
		if m.fromList {
			return m.reload("")
		}
		return tea.Quit
	}
	return nil
}

// posted names the outlets a thread posts to.
func posted(t engine.Thread) []string {
	if len(t.Outlets) == 0 {
		return []string{"the outlets"}
	}
	return t.Outlets
}

func (m *Model) listKey(k tea.KeyMsg) tea.Cmd {
	m.err = nil
	switch k.String() {
	case "up", "k":
		if m.listIdx > 0 {
			m.listIdx--
		}
	case "down", "j":
		if m.listIdx < len(m.list)-1 {
			m.listIdx++
		}
	case "enter":
		if m.listIdx < len(m.list) {
			m.review, m.screen, m.mode, m.callIdx, m.fromList = m.list[m.listIdx], scrReview, reviewKeys, 0, true
			m.final = ""
		}
	case "p":
		if len(m.status.Unsent) > 0 {
			return m.postUnsent()
		}
	case "esc", "q":
		return tea.Quit
	}
	return nil
}

// previewKey handles the live thread start found: scroll it, end it, or ask
// before throwing it away.
func (m *Model) previewKey(k tea.KeyMsg) tea.Cmd {
	m.err = nil
	page := max(1, m.previewRows()-1)
	switch k.String() {
	case "up", "k":
		m.scroll--
	case "down", "j":
		m.scroll++
	case "pgup", "b":
		m.scroll -= page
	case "pgdown", " ", "f":
		m.scroll += page
	case "home", "g":
		m.scroll = 0
	case "end", "G":
		m.scroll = m.maxScroll()
	case "e":
		a, sp, now := m.app, m.space, m.now
		return m.runSettled("Ending the thread", func(ctx context.Context) tea.Msg {
			t, err := a.End(ctx, sp)
			if err != nil {
				return clearedMsg{err: err}
			}
			done := "Ended. Final score: " + t.Score().Line(now()) + ". The record stays in the pundit's store and on the outlets, and any waiting drafts are gone."
			return clearedMsg{done: done}
		})
	case "x":
		m.screen = scrDiscard
	case "esc", "q":
		return tea.Quit
	}
	m.scroll = max(0, min(m.scroll, m.maxScroll()))
	return nil
}

// discardKey is the answer to "throw it all away?". Only y and m do anything.
// Every other key backs out, so a slip can't delete a thread.
func (m *Model) discardKey(k tea.KeyMsg) tea.Cmd {
	a, sp, id := m.app, m.space, m.preview.Thread.ID
	discard := func(deleteFile bool) tea.Cmd {
		return m.runSettled("Discarding the thread", func(ctx context.Context) tea.Msg {
			d, err := a.Discard(ctx, sp, id, deleteFile)
			if err != nil {
				return clearedMsg{err: err}
			}
			done := "Discarded. The thread and its drafts are gone from the pundit's store, as if it never started. Posts already sent stay where they are."
			if d.MarkdownFile != "" {
				done += " Deleted " + d.MarkdownFile + "."
			}
			return clearedMsg{done: done}
		})
	}
	switch k.String() {
	case "y":
		return discard(false)
	case "m":
		if m.canDeleteFile() {
			return discard(true)
		}
	}
	m.screen = scrPreview
	return nil
}

// canDeleteFile is whether the thread has a Markdown file a discard may delete.
func (m *Model) canDeleteFile() bool {
	return m.preview.MarkdownFile != "" && m.preview.MarkdownErr == nil
}

func (m *Model) postUnsent() tea.Cmd {
	a, sp := m.app, m.space
	return m.run("Posting what didn't go out", func(ctx context.Context) tea.Msg {
		return postedMsg{done: "Everything's posted now.", err: a.PostUnsent(ctx, sp)}
	})
}

func (m *Model) postFailedKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "r":
		return m.postUnsent()
	case "i":
		out := m.postErr.SignedOut()
		if len(out) == 0 {
			return nil
		}
		a, name := m.app, out[0]
		return m.run("Opening your browser to sign in to "+name+". Press Allow there", func(ctx context.Context) tea.Msg {
			return signedInMsg{err: a.SignIn(ctx, name)}
		})
	case "esc", "q":
		return tea.Quit
	}
	return nil
}

// View draws the popup.
func (m *Model) View() string {
	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString("\n\n")
	b.WriteString(m.body())
	if m.err != nil && m.screen != scrDone && m.screen != scrHistory {
		b.WriteString("\n")
		b.WriteString(m.wrap(bad.Render(upperFirst(m.err.Error()))))
		b.WriteString("\n")
	}
	if m.busy != "" {
		elapsed := int(m.now().Sub(m.started).Seconds())
		fmt.Fprintf(&b, "\n%s %s %s\n", spinFrames[m.spin%len(spinFrames)], truncate(m.busy, max(10, m.width-20)), faint.Render(fmt.Sprintf("%ds · esc cancels", elapsed)))
	} else if keys := m.keys(); keys != "" {
		b.WriteString("\n")
		b.WriteString(m.wrap(faint.Render(keys)))
	}
	return b.String()
}

func (m *Model) header() string {
	t := m.status.Thread
	switch {
	case m.kind == Start && t.ID != "":
		// The score is in the preview itself.
		return bold.Render("🎙️ " + app.Title(t))
	case m.kind == Start:
		return bold.Render("🎙️ New thread · " + m.space.Label)
	case t.ID != "":
		h := bold.Render(m.icon() + " " + app.Title(t))
		// A draft shows its own score, with its calls counted.
		if m.status.Score != "" && m.screen != scrReview {
			h += "\n" + faint.Render(m.status.Score)
		}
		return h
	default:
		return bold.Render("🎙️ " + m.space.Label)
	}
}

func (m *Model) icon() string {
	switch m.kind {
	case Checkpoint:
		return app.CheckpointMarker
	case Rebrief:
		return app.RebriefMarker
	}
	return "🎙️"
}

func (m *Model) body() string {
	switch m.screen {
	case scrLoading:
		return faint.Render("Loading…")
	case scrForm:
		return m.formView()
	case scrReview:
		return m.reviewView()
	case scrList:
		return m.listView()
	case scrAsk:
		return m.askView()
	case scrPostFailed:
		return m.postFailedView()
	case scrPreview:
		return m.previewView()
	case scrDiscard:
		return m.discardView()
	case scrCleared:
		return m.wrap(good.Render(m.final)) + "\n"
	case scrHistory:
		return m.wrap(warn.Render(upperFirst(m.err.Error())+".")) + "\n"
	case scrDone:
		if m.err != nil {
			return m.wrap(bad.Render(upperFirst(m.err.Error()))) + "\n"
		}
		return m.wrap(m.final) + "\n"
	}
	return ""
}

func (m *Model) keys() string {
	switch m.screen {
	case scrForm:
		switch m.kind {
		case Start:
			return "[tab] next   [↑↓] pundit   [space] outlet   [ctrl+g] brief from GitHub   [enter] start   [esc] close"
		case Say:
			return "[tab] next   [↑↓] applies   [enter] draft   [esc] close"
		case Checkpoint:
			return "[enter] check it and post   [esc] close"
		case Rebrief:
			return "[ctrl+g] brief from GitHub   [enter] post the new brief   [esc] close"
		case Whistle:
			return "[enter] draft the verdict   [esc] close"
		}
	case scrReview:
		switch m.mode {
		case reviewEdit:
			return "[enter] save   [esc] stop editing"
		case reviewCalls:
			return "[↑↓] commit   [f] for   [s] support   [d] drift   [esc] done"
		}
		back := "[esc] close"
		if m.fromList {
			back = "[esc] back"
		}
		if m.review.Stale {
			return "[r] try again   [s] skip   " + back
		}
		if len(m.review.Draft.Entry.Calls) == 0 {
			return "[a] approve   [e] edit   [r] try again   [s] skip   " + back
		}
		return "[a] approve   [e] edit   [c] change a call   [r] try again   [s] skip   " + back
	case scrList:
		k := "[↑↓] draft   [enter] review   [esc] close"
		if len(m.status.Unsent) > 0 {
			k = "[p] post what didn't go out   " + k
		}
		return k
	case scrAsk:
		return "[y] post it anyway   [e] edit it   [esc] don't post"
	case scrPostFailed:
		if len(m.postErr.SignedOut()) > 0 {
			return "[i] sign in   [r] post again   [esc] close and post later"
		}
		return "[r] post again   [esc] close and post later"
	case scrPreview:
		return "[↑↓] scroll   [e] end it   [x] discard it all   [esc] close, changing nothing"
	case scrDiscard:
		if m.canDeleteFile() {
			return "[y] discard   [m] discard and delete the file   [any other key] back"
		}
		return "[y] discard   [any other key] back"
	case scrCleared:
		return "[n] start a new thread   [esc] close"
	case scrHistory:
		return "[h] re-anchor at HEAD   [esc] close"
	case scrDone:
		return "Press any key to close."
	}
	return ""
}

func (m *Model) formView() string {
	var b strings.Builder
	switch m.kind {
	case Start:
		b.WriteString(m.label("Brief:", m.focus == 0))
		b.WriteString("\n")
		b.WriteString(m.brief.view(m.width, m.focus == 0))
		if l := m.strictest(); !l.Unlimited() {
			n := engine.Length(m.brief.String(), l.Count)
			count := fmt.Sprintf("%d/%d", n, l.Max)
			if n > l.Max {
				count = bad.Render(count)
			} else {
				count = faint.Render(count)
			}
			b.WriteString("\n" + count)
		}
		b.WriteString("\n" + m.briefSource() + "\n")
		b.WriteString(m.label("Pundit:", m.focus == 1))
		b.WriteString("\n")
		for i, p := range m.pundits {
			mark := "  "
			if i == m.punditIdx {
				mark = "▸ "
			}
			fmt.Fprintf(&b, "  %s%s %-12s %s\n", mark, p.Icon, p.Name, faint.Render(p.Model))
		}
		b.WriteString("\n")
		b.WriteString(m.label("Outlets:", m.focus == 2))
		b.WriteString("  ")
		for i, o := range m.outlets {
			box := "[ ]"
			if m.picked[o.Name] {
				box = "[x]"
			}
			item := box + " " + o.Name
			if m.focus == 2 && i == m.outletIdx {
				item = cursorStyle.Render(item)
			}
			b.WriteString(item + "   ")
		}
		b.WriteString("\n")
	case Say:
		if s := m.unsentNote(); s != "" {
			b.WriteString(s + "\n\n")
		}
		b.WriteString(m.label("Instruction (optional):", m.focus == 0))
		b.WriteString("\n")
		b.WriteString(m.instr.view(m.width, m.focus == 0))
		b.WriteString("\n\n")
		b.WriteString(m.label("Applies:", m.focus == 1))
		for i, opt := range []string{"until I change it", "this reply only"} {
			mark := "  "
			if (i == 1) == m.oneOff {
				mark = "▸ "
			}
			if i == 0 {
				fmt.Fprintf(&b, "  %s%s\n", mark, opt)
			} else {
				fmt.Fprintf(&b, "          %s%s\n", mark, opt)
			}
		}
		if m.status.Drafts > 0 {
			b.WriteString("\n" + faint.Render("A new draft replaces the one waiting, since it covers the same commits and more.") + "\n")
		}
	case Checkpoint, Rebrief:
		if s := m.unsentNote(); s != "" {
			b.WriteString(s + "\n\n")
		}
		label := "Checkpoint, what you're about to do next:"
		if m.kind == Rebrief {
			label = "The new brief, in your words:"
		}
		b.WriteString(m.label(label, true))
		b.WriteString("\n")
		b.WriteString(m.text.view(m.width, true))
		b.WriteString("\n" + m.briefSource())
		if m.kind == Rebrief {
			b.WriteString("\n" + faint.Render("The old brief stays in the thread. This one is posted marked 🔄 and the score starts again.") + "\n")
		}
	case Whistle:
		if s := m.unsentNote(); s != "" {
			b.WriteString(s + "\n\n")
		}
		b.WriteString(m.wrap("The pundit's verdict on the whole thread: what was meant, what happened and where they parted. It's drafted from the calls you've approved.") + "\n")
		b.WriteString("\n" + m.wrap(faint.Render("You approve it like any reply. It doesn't end the thread or change the score.")) + "\n")
	}
	return b.String()
}

func (m *Model) label(s string, focused bool) string {
	if focused {
		return bold.Render(s)
	}
	return s
}

// strictest is the tightest limit across the outlets picked on the start form.
func (m *Model) strictest() engine.Limits {
	var ls []engine.Limits
	for _, o := range m.outlets {
		if m.picked[o.Name] {
			ls = append(ls, o.Limits)
		}
	}
	l, _ := engine.Strictest(ls)
	return l
}

func (m *Model) unsentNote() string {
	u := m.status.Unsent
	if len(u) == 0 {
		return ""
	}
	return m.wrap(warn.Render(fmt.Sprintf("%s didn't reach %s yet. %s with your next post, or from Pundit: drafts.",
		plural(len(u), "post", "posts"), strings.Join(u[0].Outlets, " and "), map[bool]string{true: "It goes", false: "They go"}[len(u) == 1])))
}

// scoreNote sits under a draft's score, so nobody reads it as a measurement.
const scoreNote = "It counts commits, so one big commit or twenty small ones score differently."

// statSize is how much changed, in a few words, or "" if nothing did. It's shown
// beside the score and never counted in it.
func statSize(stat []engine.FileStat) string {
	if len(stat) == 0 {
		return ""
	}
	added, deleted := 0, 0
	for _, f := range stat {
		added += f.Added
		deleted += f.Deleted
	}
	return fmt.Sprintf("%s, +%d -%d", plural(len(stat), "file", "files"), added, deleted)
}

// maxCallLines is how many calls fit on the review screen at once.
const maxCallLines = 7

func (m *Model) reviewView() string {
	var b strings.Builder
	r := m.review
	d := r.Draft
	b.WriteString(bold.Render(r.Score))
	whistle := d.Entry.Kind == engine.KindWhistle
	if size := statSize(d.Batch.Stat); size != "" && !whistle {
		// The score is for the whole brief and the size is for this draft.
		b.WriteString(faint.Render("   new work: " + size))
	}
	b.WriteString("\n")
	b.WriteString(m.wrap(faint.Render(scoreNote)) + "\n")
	if n := len(d.Batch.Commits); whistle && n > 0 {
		b.WriteString("\n" + m.wrap(warn.Render(fmt.Sprintf("%s hadn't been called when this was drafted, so the verdict leaves %s out.",
			plural(n, "commit", "commits"), map[bool]string{true: "it", false: "them"}[n == 1]))) + "\n")
	}
	calls := d.Entry.Calls
	from, to := 0, len(calls)
	if to > maxCallLines {
		from = max(0, min(m.callIdx-maxCallLines/2, len(calls)-maxCallLines))
		to = from + maxCallLines
	}
	if from > 0 {
		b.WriteString(faint.Render(fmt.Sprintf("  … %d more", from)) + "\n")
	}
	for i := from; i < to; i++ {
		c := calls[i]
		mark := "  "
		if m.mode == reviewCalls && i == m.callIdx {
			mark = "▸ "
		}
		line := fmt.Sprintf("%s%-8s %s  %s", mark, c.Call, c.Commit.Hash, c.Commit.Subject)
		line = truncate(line, m.width)
		if c.Call == engine.CallDrift {
			line = warn.Render(line)
		}
		b.WriteString(line + "\n")
	}
	if to < len(calls) {
		b.WriteString(faint.Render(fmt.Sprintf("  … %d more", len(calls)-to)) + "\n")
	}
	if desc, once := d.Entry.Description, d.OneOff; desc != "" || once != "" {
		b.WriteString("\n")
		if desc != "" {
			b.WriteString(m.wrap(faint.Render("What happened: "+desc)) + "\n")
		}
		if once != "" {
			b.WriteString(m.wrap(faint.Render("Asked for this reply only: "+once)) + "\n")
		}
	}
	b.WriteString("\n")
	if m.mode == reviewEdit {
		b.WriteString(bold.Render("Edit the reply:") + "\n")
		b.WriteString(m.edit.view(m.width, true))
		if lim, ok := engine.Strictest(m.limits()); ok {
			n := engine.Length(m.edit.String(), lim.Count)
			b.WriteString("\n" + faint.Render(fmt.Sprintf("%d/%d", n, lim.Max)))
		}
		b.WriteString("\n")
	} else {
		b.WriteString(m.wrap(d.Entry.Text) + "\n")
	}
	if r.Stale {
		b.WriteString("\n" + m.wrap(warn.Render("This draft is out of date: the thread has moved on since it was written.")) + "\n")
	}
	return b.String()
}

func (m *Model) limits() []engine.Limits {
	ls, _ := m.app.Limits(m.status.Thread.Outlets)
	return ls
}

func (m *Model) listView() string {
	var b strings.Builder
	if m.final != "" {
		b.WriteString(good.Render(m.final) + "\n\n")
	}
	if u := m.status.Unsent; len(u) > 0 {
		b.WriteString(warn.Render("Not posted everywhere yet:") + "\n")
		for _, p := range u {
			b.WriteString(truncate(fmt.Sprintf("  %s → %s", oneLine(p.Text), strings.Join(p.Outlets, ", ")), m.width) + "\n")
		}
		b.WriteString("\n")
	}
	if len(m.list) == 0 {
		b.WriteString("No drafts waiting. Run Pundit: have your say for a new one.\n")
		return b.String()
	}
	for i, r := range m.list {
		mark := "  "
		if i == m.listIdx {
			mark = "▸ "
		}
		about := plural(len(r.Draft.Batch.Commits), "commit", "commits")
		if r.Draft.Entry.Kind == engine.KindWhistle {
			about = "final whistle"
		}
		head := fmt.Sprintf("%s%s · %s · %s", mark, r.Draft.Created.Local().Format("15:04"), about, r.Score)
		if r.Stale {
			head += " · out of date"
		}
		b.WriteString(head + "\n")
		b.WriteString(faint.Render(truncate("    "+r.Draft.Entry.Text, m.width)) + "\n")
	}
	return b.String()
}

func (m *Model) askView() string {
	var b strings.Builder
	b.WriteString(m.wrap(app.CheckpointMarker+" "+oneLine(m.text.String())) + "\n\n")
	if m.verdict.Known {
		b.WriteString(warn.Render("The pundit thinks this is off the brief:") + "\n")
		b.WriteString(m.wrap(m.verdict.Verdict) + "\n")
	} else {
		b.WriteString(m.wrap(warn.Render("The pundit couldn't say whether this serves the brief.")) + "\n")
	}
	brief := m.status.Thread.CurrentBrief().Text
	b.WriteString("\n" + m.wrap(faint.Render("The brief: "+brief)) + "\n")
	return b.String()
}

// previewLines are the live thread's lines, wrapped to the popup's width.
func (m *Model) previewLines() []string {
	var out []string
	for _, l := range m.preview.Lines() {
		if l == "" {
			out = append(out, "")
			continue
		}
		// A wrapped line keeps its indent, so calls and outlets stay under
		// their entry.
		body := strings.TrimLeft(l, " ")
		indent := strings.Repeat(" ", len(l)-len(body))
		for _, w := range strings.Split(lipgloss.NewStyle().Width(max(10, m.width-len(indent))).Render(body), "\n") {
			out = append(out, indent+strings.TrimRight(w, " "))
		}
	}
	return out
}

// previewRows is how many lines of the preview fit, leaving room for the
// header, the line saying where you are, the keys and any error.
func (m *Model) previewRows() int {
	used := 4 + lipgloss.Height(m.wrap(m.keys()))
	if m.err != nil {
		used += 1 + lipgloss.Height(m.wrap(upperFirst(m.err.Error())))
	}
	return max(3, m.height-used)
}

// maxScroll is as far down as the preview scrolls.
func (m *Model) maxScroll() int {
	if m.screen != scrPreview {
		return 0
	}
	return max(0, len(m.previewLines())-m.previewRows())
}

func (m *Model) previewView() string {
	lines := m.previewLines()
	rows := m.previewRows()
	from := max(0, min(m.scroll, len(lines)-rows))
	to := min(len(lines), from+rows)
	var b strings.Builder
	for _, l := range lines[from:to] {
		switch {
		case l == "On the record:" || l == "The ledger, written blind:":
			l = bold.Render(l)
		case strings.HasPrefix(strings.TrimSpace(l), string(engine.CallDrift)+" "):
			l = warn.Render(l)
		}
		b.WriteString(l + "\n")
	}
	where := "All of it shown."
	if len(lines) > rows {
		where = fmt.Sprintf("Lines %d to %d of %d.", from+1, to, len(lines))
		if to < len(lines) {
			where += " More below."
		}
	}
	b.WriteString(faint.Render(where) + "\n")
	return b.String()
}

func (m *Model) discardView() string {
	p := m.preview
	drafts := "its drafts"
	if p.Drafts > 0 {
		drafts = "its " + plural(p.Drafts, "draft", "drafts")
	}
	parts := []string{
		bold.Render("Discard this thread?"),
		m.wrap("The thread and " + drafts + " are deleted from the pundit's store, as if it never started. A new thread can start on this Space straight after."),
	}
	// The Markdown file has its own choice below, when it can go.
	var sent []string
	for _, n := range p.Thread.Outlets {
		if n == "markdown" && m.canDeleteFile() {
			continue
		}
		for _, e := range p.Thread.Entries {
			if e.Refs[n] != "" {
				sent = append(sent, n)
				break
			}
		}
	}
	if len(sent) > 0 {
		note := "Posts already on " + strings.Join(sent, " and ") + " stay there."
		if slices.Contains(sent, "thoughts") {
			note += " Thoughts can't be unposted."
		}
		parts = append(parts, m.wrap(warn.Render(note)))
	}
	switch {
	case p.MarkdownErr != nil:
		parts = append(parts, m.wrap(faint.Render("The Markdown file is kept: "+p.MarkdownErr.Error())))
	case p.MarkdownFile != "":
		parts = append(parts,
			m.wrap("The thread's Markdown file is kept unless you ask for it to go too:")+"\n"+m.wrap(faint.Render(p.MarkdownFile)),
			"  y  discard it, keep the Markdown file\n  m  discard it and delete the Markdown file")
	}
	return strings.Join(parts, "\n\n") + "\n"
}

func (m *Model) postFailedView() string {
	var b strings.Builder
	pe := m.postErr
	if len(pe.Posted) > 0 {
		b.WriteString(good.Render("Posted to "+strings.Join(pe.Posted, " and ")+".") + "\n")
	}
	for _, n := range sortedKeys(pe.Failed) {
		b.WriteString(m.wrap(bad.Render(fmt.Sprintf("%s didn't take it: %v", n, pe.Failed[n]))) + "\n")
	}
	b.WriteString("\n" + m.wrap(faint.Render("It's saved. Posting again only sends it where it's missing, never twice.")) + "\n")
	return b.String()
}

func (m *Model) wrap(s string) string {
	return lipgloss.NewStyle().Width(m.width).Render(s)
}

func truncate(s string, w int) string {
	r := []rune(s)
	if lipgloss.Width(s) <= w || len(r) <= w {
		return s
	}
	return string(r[:max(0, w-1)]) + "…"
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func upperFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func sortedKeys(m map[string]error) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
