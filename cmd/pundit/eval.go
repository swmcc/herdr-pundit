package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/eval"
)

// evalOptions are dev eval's flags.
type evalOptions struct {
	cases, pundit, model, modelName, reasoning, outlets, only, config, title string
	runs, jobs                                                               int
}

// devEval runs every labelled case through the real pipeline and prints how often
// the judge agreed. See docs/evals.md.
func devEval(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	var o evalOptions
	fs := flag.NewFlagSet("pundit dev eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.cases, "cases", "testdata/evals", "the directory of labelled cases")
	fs.StringVar(&o.pundit, "pundit", "serious", "the pundit to judge as")
	fs.StringVar(&o.model, "model", "", "a [models] name to use instead of the pundit's own")
	fs.StringVar(&o.modelName, "model-name", "", "override that model's own name, like haiku or llama3.2")
	fs.StringVar(&o.reasoning, "reasoning", "", "override that model's reasoning, like none for gemma4 (openai models only)")
	fs.StringVar(&o.outlets, "outlets", "markdown", "the outlets whose limits the reply must fit")
	fs.StringVar(&o.only, "only", "", "run only the cases whose name has this in it")
	fs.StringVar(&o.config, "config", getenv(herdrConfigEnv), "the config directory with pundit.toml")
	fs.StringVar(&o.title, "title", "", "the report's heading (default: the model and today's date)")
	fs.IntVar(&o.runs, "runs", 1, "how many times to run each case, since models don't answer the same way twice")
	fs.IntVar(&o.jobs, "jobs", 4, "how many cases to run at once")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if o.runs < 1 || o.jobs < 1 {
		fmt.Fprintln(stderr, "pundit dev eval: --runs and --jobs must be at least 1")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := runEval(ctx, o, getenv, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "pundit dev eval: %v\n", err)
		return 1
	}
	return 0
}

func runEval(ctx context.Context, o evalOptions, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, p, model, be, err := devSetup(o.config, o.pundit, o.model, o.modelName, o.reasoning, getenv)
	if err != nil {
		return err
	}
	names, limits, err := devOutlets(o.outlets)
	if err != nil {
		return err
	}
	cases, err := eval.Load(os.DirFS(o.cases), ".")
	if err != nil {
		return err
	}
	var picked []*eval.Case
	for i := range cases {
		if strings.Contains(cases[i].Name, o.only) {
			picked = append(picked, &cases[i])
		}
	}
	if len(picked) == 0 {
		return fmt.Errorf("no case name has %q in it", o.only)
	}

	bar, err := eval.LoadBar(os.DirFS(o.cases), ".")
	if err != nil {
		return err
	}

	now := time.Now()
	a := &app.App{Config: cfg, Now: func() time.Time { return now }}
	start := now.Add(-25 * time.Minute)
	total := len(picked) * o.runs
	fmt.Fprintf(stderr, "Running %d cases %d times each as %s on %s\n", len(picked), o.runs, p.Name, app.DescribeModel(model))

	type job struct {
		c   *eval.Case
		run int
	}
	jobs := make(chan job)
	var outcomes []eval.Outcome
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range min(o.jobs, total) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				out, err := evalCase(ctx, a, p, be, limits, j.c, start)
				out.Run = j.run
				if ctx.Err() != nil {
					// Stopped part way: this run says nothing about the model.
					continue
				}
				mu.Lock()
				outcomes = append(outcomes, out)
				line := describeOutcome(out)
				if err != nil {
					line += ": " + err.Error()
				}
				fmt.Fprintf(stderr, "%3d/%d %s %s\n", len(outcomes), total, j.c.Name, line)
				mu.Unlock()
			}
		}()
	}
feed:
	for run := range o.runs {
		for _, c := range picked {
			select {
			case jobs <- job{c, run}:
			case <-ctx.Done():
				break feed
			}
		}
	}
	close(jobs)
	wg.Wait()

	title := o.title
	if title == "" {
		title = fmt.Sprintf("%s, %s", app.DescribeModel(model), now.Format("2 January 2006"))
	}
	stopped := ctx.Err() != nil
	if stopped {
		if len(outcomes) == 0 {
			return ctx.Err()
		}
	}
	r := eval.Score(outcomes)
	r.Setup = fmt.Sprintf("Judged as the %s pundit, with replies held to %s. Prompts from pundit %s.", p.Name, strings.Join(names, " and "), version)
	if model.Reasoning != "" {
		r.Setup += fmt.Sprintf(" Reasoning set to %s.", model.Reasoning)
	}
	var partial []string
	if o.only != "" {
		partial = append(partial, fmt.Sprintf("only cases with %q in the name", o.only))
	}
	if stopped {
		partial = append(partial, fmt.Sprintf("stopped after %d of %d runs", len(outcomes), total))
	}
	r.Partial = strings.Join(partial, ", ")
	fmt.Fprint(stdout, r.Markdown(title, bar))
	switch {
	case stopped:
		return ctx.Err()
	case r.NoCalls().Rate() == 1:
		return errors.New("no run came back with any calls, so there's nothing to measure. The progress lines above say why")
	}
	return nil
}

// evalCase runs one case through Generate and says what came back. The error is
// why there were no calls or no draft, for the progress line.
func evalCase(ctx context.Context, a *app.App, p engine.Pundit, be backend.Backend, limits []engine.Limits, c *eval.Case, start time.Time) (eval.Outcome, error) {
	out := eval.Outcome{Case: c}
	t, err := c.Thread(start, func(t *engine.Thread, s eval.Step, head string, at time.Time) error {
		return a.Replay(ctx, t, p, be, engine.Kind(s.Kind), s.Text, head, at)
	})
	if err != nil {
		// Load has checked the steps, so it's the model that let a checkpoint down.
		out.Failed = "model error"
		return out, err
	}
	g, err := a.Generate(ctx, app.Request{Thread: t, Pundit: p, Backend: be, Batch: c.Batch(start), Limits: limits})
	cs, attempts := g.Calls, g.Attempts
	var nd *app.NoDraftError
	switch {
	case err == nil:
	case errors.Is(err, app.ErrNothingToSay):
		out.NoReply = "nothing to say"
	case errors.As(err, &nd):
		cs, attempts = nd.Calls, 2
		if len(cs) == 0 {
			out.Failed = "no draft"
		} else {
			out.NoReply = "reply refused"
		}
	default:
		out.Failed = "model error"
	}
	out.Attempts = attempts
	if out.Failed == "" {
		out.Calls = map[string]engine.Call{}
		for _, cc := range cs {
			out.Calls[cc.Commit.Hash] = cc.Call
		}
	}
	return out, err
}

func describeOutcome(o eval.Outcome) string {
	if o.Failed != "" {
		return o.Failed
	}
	agree := 0
	for _, l := range o.Case.Commits {
		if o.Calls[l.Hash] == l.Call {
			agree++
		}
	}
	s := fmt.Sprintf("%d of %d agree", agree, len(o.Case.Commits))
	if o.NoReply != "" {
		s += ", " + o.NoReply
	}
	return s
}
