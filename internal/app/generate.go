package app

import (
	"context"
	"errors"
	"strings"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/engine"
)

const (
	// maxDescription caps the describe step's answer. It's asked for 60 words.
	maxDescription = 600
	// maxVerdict caps a checkpoint verdict. It's asked for one short line.
	maxVerdict = 200
	// attempts is how many times the model is asked: once, and one retry with
	// the problem fed back. See docs/adr/0009-reply-rules-in-code.md.
	attempts = 2
)

// Generation is what the model made of a batch, checked and ready to draft.
type Generation struct {
	// Description is what the commits did, written before the brief was seen.
	Description string
	// Calls has exactly one valid call for every commit in the batch.
	Calls []engine.CommitCall
	// Reply follows every reply rule for every outlet, icon and all.
	Reply string
	// Attempts is how many times the judge was asked.
	Attempts int
}

// Request is everything Generate needs. It's a plain value, so the dev command
// can run the pipeline on a thread that was never saved.
type Request struct {
	Thread  engine.Thread
	Pundit  engine.Pundit
	Backend backend.Backend
	Batch   engine.Batch
	// OneOff is an instruction for this reply only.
	OneOff string
	// Limits are every outlet's limits. The reply has to fit them all.
	Limits []engine.Limits
}

// Generate runs the two steps: describe the batch blind, then judge it against
// the brief. A judge answer that doesn't parse, gets the calls wrong or breaks a
// reply rule gets one retry with the problem fed back. A second bad answer is a
// *NoDraftError. An empty reply with good calls is ErrNothingToSay, returned with
// the calls so the evals can score them. A backend error isn't retried: it's the
// model or the network, not the answer.
func (a *App) Generate(ctx context.Context, r Request) (Generation, error) {
	if r.Batch.Empty() {
		return Generation{}, ErrNothingNew
	}

	a.progress("Describing what the commits did")
	answer, err := a.complete(ctx, r.Backend, "describe", engine.DescribePrompt(r.Batch))
	if err != nil {
		return Generation{}, err
	}
	description := clean(unquote(answer), maxDescription)

	a.progress("Judging the commits against the brief")
	now := a.now()
	limit, _ := engine.Strictest(r.Limits)
	first := engine.JudgePrompt(engine.JudgeInput{
		Thread:      r.Thread,
		Pundit:      r.Pundit,
		Batch:       r.Batch,
		Description: description,
		OneOff:      r.OneOff,
		ScoreLine:   r.Thread.Score().Line(now),
		Limit:       limit,
		Now:         now,
	})
	prompt := first
	for attempt := 1; ; attempt++ {
		answer, err := a.complete(ctx, r.Backend, "judge", prompt)
		if err != nil {
			return Generation{}, err
		}
		calls, reply, problem, err := check(r, answer)
		if err != nil {
			return Generation{Description: description, Calls: calls, Attempts: attempt}, err
		}
		if problem == "" {
			return Generation{Description: description, Calls: calls, Reply: reply, Attempts: attempt}, nil
		}
		if attempt >= attempts {
			return Generation{}, &NoDraftError{Problem: problem, Calls: calls}
		}
		a.progress("Asking again: " + problem)
		prompt = engine.RetryPrompt(first, answer, problem)
	}
}

// check reads a judge answer. It returns the calls and the tidied reply, or a
// problem in words for the model's retry. Every problem with the calls and the
// reply is listed at once, so the retry can fix them all. Calls that were fine
// come back even when the reply wasn't.
func check(r Request, answer string) (calls []engine.CommitCall, reply, problem string, err error) {
	j, perr := engine.ParseJudge(answer)
	if perr != nil {
		return nil, "", perr.Error(), nil
	}
	var problems []string
	calls, cerr := engine.ValidateCalls(r.Batch, j.Calls)
	if cerr != nil {
		problems = append(problems, cerr.Error()+".")
	}
	if strings.TrimSpace(j.Reply) == "" {
		if cerr != nil {
			return nil, "", strings.Join(problems, " "), nil
		}
		return calls, "", "", ErrNothingToSay
	}
	reply, vs := engine.CheckReply(j.Reply, r.Pundit, r.Limits)
	if len(vs) > 0 {
		problems = append(problems, engine.Explain(vs))
	}
	if len(problems) > 0 {
		if cerr != nil {
			calls = nil
		}
		return calls, "", strings.Join(problems, " "), nil
	}
	return calls, reply, "", nil
}

// complete asks the model, and shows the trace if there's one.
func (a *App) complete(ctx context.Context, be backend.Backend, step string, p engine.Prompt) (string, error) {
	answer, err := be.Complete(ctx, p)
	if a.Trace != nil {
		a.Trace(step, p, answer, err)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
			return "", ctxErr
		}
		return "", &ModelError{Step: step, Err: err}
	}
	return answer, nil
}

// ModelError is a backend failing, not a bad answer: the model isn't running,
// the network is down or the key was turned down.
type ModelError struct {
	Step string
	Err  error
}

func (e *ModelError) Error() string {
	return "asking the model to " + e.Step + ": " + e.Err.Error()
}

func (e *ModelError) Unwrap() error { return e.Err }

// quotes are the marks small models put round subjects, though the describe prompt
// says not to. Apostrophes stay.
var quotes = strings.NewReplacer(`"`, "", "“", "", "”", "", "«", "", "»", "", "`", "")

// unquote takes the quotation marks out of a description, so a subject lifted whole
// doesn't read as something the developer said.
func unquote(s string) string { return quotes.Replace(s) }
