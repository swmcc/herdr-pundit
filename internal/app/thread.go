package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/github"
)

// PunditChoice is one pundit you can pick for a new thread.
type PunditChoice struct {
	Name string
	Icon string
	// Model says what it runs on, like "llama3.1:8b (local)".
	Model string
}

// OutletChoice is one outlet you can pick for a new thread.
type OutletChoice struct {
	Name    string
	Default bool
	Limits  engine.Limits
}

// Choices are the pundits and outlets a new thread can have, and the default
// pundit. Outlets that aren't set up aren't offered.
func (a *App) Choices() (pundits []PunditChoice, outlets []OutletChoice, defaultPundit string) {
	for _, n := range a.Config.PunditNames() {
		p, m, _ := a.Config.Pundit(n)
		pundits = append(pundits, PunditChoice{Name: p.Name, Icon: p.Icon, Model: DescribeModel(m)})
	}
	defaults := map[string]bool{}
	for _, n := range a.Config.Defaults.Outlets {
		defaults[n] = true
	}
	names := make([]string, 0, len(a.Outlets))
	for n := range a.Outlets {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		outlets = append(outlets, OutletChoice{Name: n, Default: defaults[n], Limits: a.Outlets[n].Limits()})
	}
	return pundits, outlets, a.Config.Defaults.Pundit
}

// DescribeModel says what a model is in a few words, like "llama3.1:8b (local)".
func DescribeModel(m config.Model) string {
	name := m.Model
	if name == "" {
		name = m.Name
	}
	switch m.Backend {
	case config.BackendClaudeCLI:
		return name + " (claude)"
	case config.BackendCodexCLI:
		if m.Model == "" {
			return "codex's default (codex)"
		}
		return name + " (codex)"
	}
	if u, err := url.Parse(m.BaseURL); err == nil {
		host := u.Hostname()
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return name + " (local)"
		}
		return name + " (" + host + ")"
	}
	return name
}

// SuggestBriefs finds briefs to start from in the branch's issue and pull request.
// They're only offered: a brief is posted when you submit it, in whatever words you
// leave it in.
func (a *App) SuggestBriefs(ctx context.Context, sp Space) ([]github.Suggestion, error) {
	if a.Briefs == nil {
		return nil, github.ErrNothingFound
	}
	return a.Briefs(ctx, sp.Dir)
}

// StartRequest is what you fill in to start a thread.
type StartRequest struct {
	Brief   string
	Pundit  string
	Outlets []string
}

// Start begins the Space's thread: the brief, in your words, posted as the root
// on every outlet you picked. The submit keypress is the approval. The thread is
// saved before anything is posted, so an outlet that fails can be posted to
// again later without the others getting the brief twice.
func (a *App) Start(ctx context.Context, sp Space, req StartRequest) (engine.Thread, error) {
	brief := oneLine(req.Brief)
	if brief == "" {
		return engine.Thread{}, errors.New("write a brief first: what are you about to do?")
	}
	if _, _, err := a.Config.Pundit(req.Pundit); err != nil {
		return engine.Thread{}, err
	}
	var outlets []string
	seen := map[string]bool{}
	for _, n := range req.Outlets {
		if !seen[n] {
			seen[n] = true
			outlets = append(outlets, n)
		}
	}
	if len(outlets) == 0 {
		return engine.Thread{}, errors.New("pick at least one outlet, so the thread has somewhere to go")
	}
	if err := a.fits("The brief", brief, outlets); err != nil {
		return engine.Thread{}, err
	}
	if t, found, err := a.Store.Load(ctx, sp.Dir); err != nil {
		return engine.Thread{}, err
	} else if found && live(t) {
		return engine.Thread{}, ErrLiveThread
	}
	head, err := a.head(ctx, sp.Dir)
	if err != nil {
		return engine.Thread{}, err
	}

	t, err := a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
		if live(*t) {
			return ErrLiveThread
		}
		*t = engine.NewThread(newID(), sp.Dir, sp.Label, req.Pundit, outlets, brief, head, a.now())
		return nil
	})
	if err != nil {
		return engine.Thread{}, err
	}
	return t, a.post(ctx, sp, t.ID)
}

// Verdict is the pundit's view of a checkpoint. Known is false when the model
// couldn't give a usable answer twice, so nobody knows.
type Verdict struct {
	engine.CheckpointVerdict
	Known bool
}

// checkpointText is what a checkpoint is posted as.
func checkpointText(text string) string { return CheckpointMarker + " " + oneLine(text) }

// rebriefText is what a new brief is posted as.
func rebriefText(text string) string { return RebriefMarker + " " + oneLine(text) }

// JudgeCheckpoint asks the pundit whether a checkpoint still serves the brief. It
// posts nothing. A checkpoint that won't fit an outlet is refused before the
// model is asked.
func (a *App) JudgeCheckpoint(ctx context.Context, sp Space, text string) (Verdict, error) {
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return Verdict{}, err
	}
	if oneLine(text) == "" {
		return Verdict{}, errors.New("say what you're about to do next")
	}
	if err := a.fits("The checkpoint", checkpointText(text), t.Outlets); err != nil {
		return Verdict{}, err
	}
	p, be, err := a.pundit(t)
	if err != nil {
		return Verdict{}, err
	}
	return a.checkCheckpoint(ctx, t, p, be, text, a.now())
}

// Replay adds a checkpoint or a rebrief to t as posting it would, verdict and all,
// saving and posting nothing. It's for the evals, so they judge a thread like the
// ones a real draft sees.
func (a *App) Replay(ctx context.Context, t *engine.Thread, p engine.Pundit, be backend.Backend, kind engine.Kind, text, head string, at time.Time) error {
	if kind == engine.KindRebrief {
		_, err := t.Rebrief(rebriefText(text), head, at)
		return err
	}
	v, err := a.checkCheckpoint(ctx, *t, p, be, text, at)
	if err != nil {
		return err
	}
	return addCheckpoint(t, checkpointText(text), head, at, v)
}

// addCheckpoint puts a posted checkpoint in the thread with the verdict beside it.
func addCheckpoint(t *engine.Thread, posted, head string, at time.Time, v Verdict) error {
	if _, err := t.Checkpoint(posted, head, at); err != nil {
		return err
	}
	e := &t.Entries[len(t.Entries)-1]
	e.OffBrief, e.Verdict = v.Known && v.OffBrief, v.Verdict
	return nil
}

// checkCheckpoint is the model's half of JudgeCheckpoint.
func (a *App) checkCheckpoint(ctx context.Context, t engine.Thread, p engine.Pundit, be backend.Backend, text string, now time.Time) (Verdict, error) {
	a.progress("Checking the checkpoint against the brief")
	first := engine.CheckpointPrompt(t, p, oneLine(text), now)
	prompt := first
	for attempt := 1; attempt <= attempts; attempt++ {
		answer, err := a.complete(ctx, be, "checkpoint", prompt)
		if err != nil {
			return Verdict{}, err
		}
		v, perr := engine.ParseCheckpoint(answer)
		if perr == nil {
			v.Verdict = clean(v.Verdict, maxVerdict)
			return Verdict{CheckpointVerdict: v, Known: true}, nil
		}
		prompt = engine.RetryPrompt(first, answer, perr.Error())
	}
	return Verdict{}, nil
}

// PostCheckpoint posts a checkpoint as 🙋 and your words, with the pundit's
// verdict kept beside it in the thread. The verdict isn't posted.
func (a *App) PostCheckpoint(ctx context.Context, sp Space, text string, v Verdict) error {
	posted := checkpointText(text)
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return err
	}
	if err := a.fits("The checkpoint", posted, t.Outlets); err != nil {
		return err
	}
	head, err := a.head(ctx, sp.Dir)
	if err != nil {
		return err
	}
	t, err = a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
		if !live(*t) {
			return ErrNoThread
		}
		return addCheckpoint(t, posted, head, a.now(), v)
	})
	if err != nil {
		return err
	}
	return a.post(ctx, sp, t.ID)
}

// Rebrief replaces the brief on the record, posted as 🔄 and your words. The
// score starts again, and any waiting drafts go, because they were judged
// against the old brief.
func (a *App) Rebrief(ctx context.Context, sp Space, text string) error {
	if oneLine(text) == "" {
		return errors.New("write the new brief first")
	}
	posted := rebriefText(text)
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return err
	}
	if err := a.fits("The new brief", posted, t.Outlets); err != nil {
		return err
	}
	head, err := a.head(ctx, sp.Dir)
	if err != nil {
		return err
	}
	t, err = a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
		if !live(*t) {
			return ErrNoThread
		}
		_, err := t.Rebrief(posted, head, a.now())
		return err
	})
	if err != nil {
		return err
	}
	// The new brief is saved, so it's posted even if the old drafts couldn't go.
	return errors.Join(a.dropDrafts(ctx, t.ID, nil), a.post(ctx, sp, t.ID))
}

// End ends the Space's thread. Nothing is posted, and its waiting drafts go.
// Cancelling ctx stops it before the thread ends or not at all, so an error that
// says it was cancelled means the thread is still live.
func (a *App) End(ctx context.Context, sp Space) (engine.Thread, error) {
	t, err := a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
		if !live(*t) {
			return ErrNoThread
		}
		t.End()
		return nil
	})
	if err != nil {
		return engine.Thread{}, err
	}
	tidy, done := context.WithTimeout(context.WithoutCancel(ctx), bookkeeping)
	defer done()
	if err := a.Store.DeleteDrafts(tidy, sp.Dir, t.ID); err != nil {
		return t, fmt.Errorf("the thread ended, but its drafts weren't deleted: %w", err)
	}
	return t, nil
}

// Reanchor carries on from HEAD after the history was rewritten under the
// thread. The commits between the old head and HEAD are never called, and
// waiting drafts go, because they cover commits that are no longer there.
func (a *App) Reanchor(ctx context.Context, sp Space) error {
	head, err := a.head(ctx, sp.Dir)
	if err != nil {
		return err
	}
	t, err := a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
		if !live(*t) {
			return ErrNoThread
		}
		return t.Reanchor(head)
	})
	if err != nil {
		return err
	}
	return a.dropDrafts(ctx, t.ID, nil)
}

// Status is what a popup shows about the Space's thread.
type Status struct {
	Thread engine.Thread
	// Score is the score line now.
	Score string
	// Unsent are entries that didn't reach an outlet.
	Unsent []Unposted
	// Drafts is how many drafts are waiting.
	Drafts int
}

// Status returns the Space's live thread and how it stands.
func (a *App) Status(ctx context.Context, sp Space) (Status, error) {
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return Status{}, err
	}
	ds, err := a.Store.Drafts(ctx, t.ID)
	if err != nil {
		return Status{}, err
	}
	return Status{Thread: t, Score: t.Score().Line(a.now()), Unsent: Unsent(t), Drafts: len(ds)}, nil
}

// Title is a thread's name for a popup's header: the Space and the brief.
func Title(t engine.Thread) string {
	brief := t.CurrentBrief().Text
	brief = strings.TrimSpace(strings.TrimPrefix(brief, RebriefMarker))
	if r := []rune(brief); len(r) > 40 {
		brief = string(r[:40]) + "…"
	}
	if t.Space == "" {
		return brief
	}
	return fmt.Sprintf("%s · %s", t.Space, brief)
}
