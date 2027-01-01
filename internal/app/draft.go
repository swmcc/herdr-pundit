package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/store"
)

// SayRequest is what you fill in to have your say.
type SayRequest struct {
	// Instruction is what you want the pundit to focus on. It never reaches an
	// outlet.
	Instruction string
	// Standing keeps Instruction for every reply until you change it. Otherwise
	// it's for this reply only. A blank standing instruction clears it.
	Standing bool
}

// HistoryError means the commit the thread last reached is gone from HEAD's
// history, so the history was rewritten. Reanchor carries on from HEAD.
type HistoryError struct {
	Err *gitlog.UnreachableError
}

func (e *HistoryError) Error() string {
	return "the history was rewritten since the pundit last spoke (" + e.Err.Error() + "). Re-anchor at HEAD to carry on from here"
}

func (e *HistoryError) Unwrap() error { return e.Err }

// Say sets the instruction and drafts a reply to the new commits. It posts
// nothing: the draft waits for a keypress.
func (a *App) Say(ctx context.Context, sp Space, req SayRequest) (Review, error) {
	oneOff := oneLine(req.Instruction)
	if req.Standing {
		_, err := a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
			if !live(*t) {
				return ErrNoThread
			}
			t.Instruction = oneOff
			return nil
		})
		if err != nil {
			return Review{}, err
		}
		oneOff = ""
	}
	return a.draft(ctx, sp, oneOff)
}

// draft writes a reply to everything since the pundit last spoke and saves it.
// It replaces any reply already waiting, since it covers those commits too. A final
// whistle covers none, so it stays, and goes out of date once this is approved.
func (a *App) draft(ctx context.Context, sp Space, oneOff string) (Review, error) {
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return Review{}, err
	}
	a.progress("Reading the new commits")
	batch, err := a.Git.Since(ctx, sp.Dir, t.LastHead())
	var unreachable *gitlog.UnreachableError
	switch {
	case errors.As(err, &unreachable):
		return Review{}, &HistoryError{Err: unreachable}
	case err != nil:
		return Review{}, fmt.Errorf("reading the new commits: %w", err)
	case batch.Empty():
		return Review{}, ErrNothingNew
	}
	limits, err := a.Limits(t.Outlets)
	if err != nil {
		return Review{}, err
	}
	p, be, err := a.pundit(t)
	if err != nil {
		return Review{}, err
	}
	g, err := a.Generate(ctx, Request{Thread: t, Pundit: p, Backend: be, Batch: batch, OneOff: oneOff, Limits: limits})
	if err != nil {
		return Review{}, err
	}

	now := a.now()
	d, err := a.saveDraft(ctx, sp, store.Draft{
		ThreadID: t.ID,
		Entry: engine.Entry{
			Kind:        engine.KindReply,
			Text:        g.Reply,
			Head:        batch.To,
			Pundit:      p.Name,
			Calls:       g.Calls,
			Description: g.Description,
		},
		Batch:    batch,
		Score:    scoreWith(t, g.Calls).Line(now),
		Created:  now,
		Attempts: g.Attempts,
		OneOff:   oneOff,
	})
	if err != nil {
		return Review{}, err
	}
	if err := a.dropDrafts(ctx, t.ID, func(old store.Draft) bool {
		return old.ID == d.ID || old.Entry.Kind == engine.KindWhistle
	}); err != nil {
		return Review{}, err
	}
	return a.review(t, d), nil
}

// saveDraft saves a draft on the Space's thread, unless the thread went while the
// draft was being written.
func (a *App) saveDraft(ctx context.Context, sp Space, d store.Draft) (store.Draft, error) {
	d, err := a.Store.SaveDraft(ctx, sp.Dir, d)
	if errors.Is(err, store.ErrThreadChanged) {
		return store.Draft{}, fmt.Errorf("the draft wasn't kept: %w", ErrThreadGone)
	}
	return d, err
}

// Review is a draft as the popup shows it.
type Review struct {
	Draft store.Draft
	// Score is the score line once this draft's calls count.
	Score string
	// Stale is set when the thread has moved on since the draft was written. A
	// stale draft can be tried again or skipped, never approved.
	Stale bool
}

func (a *App) review(t engine.Thread, d store.Draft) Review {
	return Review{
		Draft: d,
		Score: scoreWith(t, d.Entry.Calls).Line(a.now()),
		Stale: d.ThreadID != t.ID || d.Batch.From != t.LastHead() || approved(t, d.ID),
	}
}

// approved is whether the thread already has the entry a draft became. The head
// alone can't say, because a final whistle doesn't move it.
func approved(t engine.Thread, id string) bool {
	for _, e := range t.Entries {
		if id != "" && e.DraftID == id {
			return true
		}
	}
	return false
}

// Drafts lists the drafts waiting on the Space's thread, oldest first.
func (a *App) Drafts(ctx context.Context, sp Space) ([]Review, error) {
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return nil, err
	}
	ds, err := a.Store.Drafts(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Review, len(ds))
	for i, d := range ds {
		out[i] = a.review(t, d)
	}
	return out, nil
}

// shown is the live thread behind a draft you've already been shown. If there
// isn't one now, it went in another popup since.
func (a *App) shown(ctx context.Context, sp Space) (engine.Thread, error) {
	t, err := a.Thread(ctx, sp)
	if errors.Is(err, ErrNoThread) {
		return engine.Thread{}, ErrThreadGone
	}
	return t, err
}

// find returns the live thread and one of its drafts.
func (a *App) find(ctx context.Context, sp Space, id string) (engine.Thread, store.Draft, error) {
	t, err := a.shown(ctx, sp)
	if err != nil {
		return engine.Thread{}, store.Draft{}, err
	}
	ds, err := a.Store.Drafts(ctx, t.ID)
	if err != nil {
		return engine.Thread{}, store.Draft{}, err
	}
	for _, d := range ds {
		if d.ID == id {
			return t, d, nil
		}
	}
	return engine.Thread{}, store.Draft{}, ErrDraftGone
}

// checkReply runs the reply rules on text for the thread's pundit and outlets.
func (a *App) checkReply(t engine.Thread, text string) (string, error) {
	limits, err := a.Limits(t.Outlets)
	if err != nil {
		return "", err
	}
	p, _, err := a.Config.Pundit(t.Pundit)
	if err != nil {
		return "", err
	}
	reply, vs := engine.CheckReply(text, p, limits)
	if len(vs) > 0 {
		return "", &RuleError{Violations: vs}
	}
	return reply, nil
}

// Edit replaces a draft's reply with your own text. The reply rules still
// apply: an edit that breaks one is refused and the draft is left as it was.
func (a *App) Edit(ctx context.Context, sp Space, id, text string) (Review, error) {
	t, d, err := a.find(ctx, sp, id)
	if err != nil {
		return Review{}, err
	}
	reply, err := a.checkReply(t, text)
	if err != nil {
		return Review{}, err
	}
	d.Entry.Text = reply
	if d, err = a.saveDraft(ctx, sp, d); err != nil {
		return Review{}, err
	}
	return a.review(t, d), nil
}

// Override changes the call on one commit in a draft.
func (a *App) Override(ctx context.Context, sp Space, id, hash string, c engine.Call) (Review, error) {
	t, d, err := a.find(ctx, sp, id)
	if err != nil {
		return Review{}, err
	}
	calls, err := engine.OverrideCall(d.Entry.Calls, hash, c)
	if err != nil {
		return Review{}, err
	}
	d.Entry.Calls = calls
	d.Score = scoreWith(t, calls).Line(a.now())
	if d, err = a.saveDraft(ctx, sp, d); err != nil {
		return Review{}, err
	}
	return a.review(t, d), nil
}

// Retry throws a draft away and writes a fresh one, describe and judge both,
// asking for the same one-off instruction the draft was. The standing one comes
// from the thread as always. If that fails the old draft stays. Retrying a final
// whistle asks for the verdict again.
func (a *App) Retry(ctx context.Context, sp Space, id string) (Review, error) {
	_, d, err := a.find(ctx, sp, id)
	if err != nil {
		return Review{}, err
	}
	if d.Entry.Kind == engine.KindWhistle {
		return a.Whistle(ctx, sp)
	}
	return a.draft(ctx, sp, d.OneOff)
}

// Skip bins a draft. A reply's commits aren't called, so the next one covers them.
func (a *App) Skip(ctx context.Context, sp Space, id string) error {
	t, err := a.shown(ctx, sp)
	if err != nil {
		return err
	}
	return a.Store.DeleteDraft(ctx, t.ID, id)
}

// Approve adds a draft's reply to the thread and posts it to every outlet, as a
// reply to the root. The reply rules are checked once more first, so nothing
// that breaks one is ever posted. If an outlet fails, the error is a *PostError
// and the reply stays recorded against the outlets that took it: PostUnsent
// sends it to the rest, and never twice to any.
func (a *App) Approve(ctx context.Context, sp Space, id string) error {
	t, d, err := a.find(ctx, sp, id)
	if err != nil {
		return err
	}
	reply, err := a.checkReply(t, d.Entry.Text)
	if err != nil {
		return err
	}
	_, err = a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
		if !live(*t) {
			// It was live a moment ago, when the draft was found.
			return fmt.Errorf("nothing was posted from here: %w", ErrThreadGone)
		}
		if t.ID != d.ThreadID || t.LastHead() != d.Batch.From || approved(*t, d.ID) {
			return ErrStaleDraft
		}
		e := d.Entry
		e.Text = reply
		if e.Kind != engine.KindWhistle {
			e.Kind = engine.KindReply
			e.Head = d.Batch.To
		}
		e.At = a.now()
		e.DraftID = d.ID
		e.Refs = nil
		return t.AddReply(e)
	})
	if err != nil {
		return err
	}
	if err := a.Store.DeleteDraft(ctx, d.ThreadID, d.ID); err != nil {
		return err
	}
	return a.post(ctx, sp, d.ThreadID)
}

// dropDrafts deletes a thread's waiting drafts, all but those keep picks. A nil
// keep deletes them all.
func (a *App) dropDrafts(ctx context.Context, threadID string, keep func(store.Draft) bool) error {
	ds, err := a.Store.Drafts(ctx, threadID)
	if err != nil {
		return err
	}
	for _, d := range ds {
		if keep != nil && keep(d) {
			continue
		}
		if err := a.Store.DeleteDraft(ctx, threadID, d.ID); err != nil {
			return err
		}
	}
	return nil
}

// Calls renders a draft's calls one to a line, as the popup shows them.
func Calls(calls []engine.CommitCall) string {
	var b strings.Builder
	for _, c := range calls {
		fmt.Fprintf(&b, "  %-8s %s  %s\n", c.Call, c.Commit.Hash, oneLine(c.Commit.Subject))
	}
	return b.String()
}
