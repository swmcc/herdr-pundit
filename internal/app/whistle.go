package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/store"
)

// ErrNothingPlayed means no reply has been approved, so there's no ledger to give a
// verdict on.
var ErrNothingPlayed = errors.New("there's nothing to give a verdict on yet, because no reply has been approved. Run Pundit: have your say first")

// Whistle drafts the final whistle: a verdict on the whole thread from its ledger.
// It posts nothing and doesn't end the thread. Like any draft it waits for a
// keypress. It replaces an earlier whistle that's still waiting and leaves a
// waiting reply alone, because that one still has commits to call.
func (a *App) Whistle(ctx context.Context, sp Space) (Review, error) {
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return Review{}, err
	}
	if len(t.FullLedger()) == 0 {
		return Review{}, ErrNothingPlayed
	}
	a.progress("Looking for work that hasn't been called")
	batch, err := a.Git.Since(ctx, sp.Dir, t.LastHead())
	var unreachable *gitlog.UnreachableError
	switch {
	case errors.As(err, &unreachable):
		return Review{}, &HistoryError{Err: unreachable}
	case err != nil:
		return Review{}, fmt.Errorf("reading the new commits: %w", err)
	}
	// The batch is only the work left out. It goes nowhere, so a pundit too old to
	// know about whistles can't skip that work by approving one.
	batch.From, batch.To = t.LastHead(), t.LastHead()

	limits, err := a.Limits(t.Outlets)
	if err != nil {
		return Review{}, err
	}
	p, be, err := a.pundit(t)
	if err != nil {
		return Review{}, err
	}
	a.progress("Weighing up the whole thread")
	limit, _ := engine.Strictest(limits)
	now := a.now()
	score := t.Score().Line(now)
	first := engine.WhistlePrompt(engine.WhistleInput{Thread: t, Pundit: p, ScoreLine: score, Limit: limit, Now: now})
	prompt := first
	for attempt := 1; ; attempt++ {
		answer, err := a.complete(ctx, be, "whistle", prompt)
		if err != nil {
			return Review{}, err
		}
		reply, problem := checkWhistle(answer, p, limits)
		if problem != "" {
			if attempt >= attempts {
				return Review{}, &NoDraftError{Problem: problem}
			}
			a.progress("Asking again: " + problem)
			prompt = engine.RetryPrompt(first, answer, problem)
			continue
		}
		d, err := a.saveDraft(ctx, sp, store.Draft{
			ThreadID: t.ID,
			Entry:    engine.Entry{Kind: engine.KindWhistle, Text: reply, Head: t.LastHead(), Pundit: p.Name},
			Batch:    batch,
			Score:    score,
			Created:  a.now(),
			Attempts: attempt,
		})
		if err != nil {
			return Review{}, err
		}
		if err := a.dropDrafts(ctx, t.ID, func(old store.Draft) bool {
			return old.ID == d.ID || old.Entry.Kind != engine.KindWhistle
		}); err != nil {
			return Review{}, err
		}
		return a.review(t, d), nil
	}
}

// checkWhistle reads a whistle answer and returns the tidied verdict, or a problem
// in words for the model's retry.
func checkWhistle(answer string, p engine.Pundit, limits []engine.Limits) (reply, problem string) {
	raw, err := engine.ParseWhistle(answer)
	if err != nil {
		return "", err.Error()
	}
	reply, vs := engine.CheckReply(raw, p, limits)
	if len(vs) > 0 {
		return "", engine.Explain(vs)
	}
	return reply, ""
}
