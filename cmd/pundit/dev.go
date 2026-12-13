package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/outlet/thoughts"
)

// devLimits are the outlets' limits, so a dev draft can be held to them without
// setting any outlet up.
var devLimits = map[string]engine.Limits{
	"markdown": {},
	"thoughts": {Max: thoughts.MaxLength, Count: engine.CodePoints},
}

// devOptions are dev draft's flags.
type devOptions struct {
	repo, brief, since, pundit, model, modelName, outlets, instruction, config string
	minutes                                                                    int
	verbose                                                                    bool
}

// dev runs the pipeline outside herdr, for trying prompts and models. It never
// posts and never saves anything.
func dev(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "eval" {
		return devEval(args[1:], getenv, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "draft" {
		fmt.Fprintln(stderr, "usage: pundit dev draft --repo <dir> --brief \"...\" [flags]")
		fmt.Fprintln(stderr, "       pundit dev eval --model <name> [flags]")
		return 2
	}
	var o devOptions
	fs := flag.NewFlagSet("pundit dev draft", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.repo, "repo", ".", "the git repository to read")
	fs.StringVar(&o.brief, "brief", "", "the brief, as you'd write it when starting a thread")
	fs.StringVar(&o.since, "since", "", "the commit the brief was written at (default: the repository's first commit, so everything after it)")
	fs.StringVar(&o.pundit, "pundit", "", "the pundit (default: pundit.toml's default)")
	fs.StringVar(&o.model, "model", "", "a [models] name to use instead of the pundit's own")
	fs.StringVar(&o.modelName, "model-name", "", "override that model's own name, like haiku or llama3.2")
	fs.StringVar(&o.outlets, "outlets", "markdown,thoughts", "the outlets whose limits the reply must fit")
	fs.StringVar(&o.instruction, "instruction", "", "an instruction for this reply")
	fs.StringVar(&o.config, "config", getenv(herdrConfigEnv), "the config directory with pundit.toml")
	fs.IntVar(&o.minutes, "minutes", 25, "how long ago the brief was written, for the score line")
	fs.BoolVar(&o.verbose, "verbose", false, "print every prompt and the model's raw answers to stderr")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if strings.TrimSpace(o.brief) == "" {
		fmt.Fprintln(stderr, "pundit dev draft: --brief is needed")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := devDraft(ctx, o, getenv, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "pundit dev draft: %v\n", err)
		return 1
	}
	return 0
}

const herdrConfigEnv = "HERDR_PLUGIN_CONFIG_DIR"

func devDraft(ctx context.Context, o devOptions, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, p, model, be, err := devSetup(o.config, o.pundit, o.model, o.modelName, getenv)
	if err != nil {
		return err
	}
	outlets, limits, err := devOutlets(o.outlets)
	if err != nil {
		return err
	}

	repo, err := filepath.Abs(o.repo)
	if err != nil {
		return err
	}
	since := o.since
	if since == "" {
		if since, err = rootCommit(ctx, repo); err != nil {
			return err
		}
	}
	batch, err := gitlog.Since(ctx, repo, since)
	if err != nil {
		return err
	}

	now := time.Now()
	t := engine.NewThread("dev", repo, filepath.Base(repo), p.Name, outlets, o.brief, since, now.Add(-time.Duration(o.minutes)*time.Minute))
	a := &app.App{Config: cfg, Now: func() time.Time { return now }}
	if o.verbose {
		a.Trace = func(step string, pr engine.Prompt, answer string, err error) {
			fmt.Fprintf(stderr, "===== %s: system =====\n%s\n===== %s: user =====\n%s\n===== %s: answer =====\n%s\n", step, pr.System, step, pr.User, step, answer)
			if err != nil {
				fmt.Fprintf(stderr, "===== %s: error =====\n%v\n", step, err)
			}
		}
	}
	a.Progress = func(s string) { fmt.Fprintf(stderr, "… %s\n", s) }

	fmt.Fprintf(stdout, "Brief:   %s\n", o.brief)
	fmt.Fprintf(stdout, "Pundit:  %s %s on %s\n", p.Icon, p.Name, app.DescribeModel(model))
	fmt.Fprintf(stdout, "Outlets: %s\n", strings.Join(outlets, ", "))
	fmt.Fprintf(stdout, "Commits: %d since %s\n\n", len(batch.Commits), short(since))

	g, err := a.Generate(ctx, app.Request{Thread: t, Pundit: p, Backend: be, Batch: batch, OneOff: o.instruction, Limits: limits})
	var nd *app.NoDraftError
	switch {
	case errors.Is(err, app.ErrNothingNew), errors.Is(err, app.ErrNothingToSay):
		fmt.Fprintf(stdout, "No draft: %v.\n", err)
		return nil
	case errors.As(err, &nd):
		fmt.Fprintf(stdout, "No draft: %v\n", err)
		return err
	case err != nil:
		return err
	}

	if err := t.AddReply(engine.Entry{Kind: engine.KindReply, Text: g.Reply, Head: batch.To, At: now, Calls: g.Calls}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "What happened (written blind):\n  %s\n\n", g.Description)
	fmt.Fprintln(stdout, t.Score().Line(now))
	fmt.Fprint(stdout, app.Calls(g.Calls))
	fmt.Fprintf(stdout, "\n%s\n\n", g.Reply)
	for _, n := range outlets {
		if l := devLimits[n]; !l.Unlimited() {
			fmt.Fprintf(stdout, "%s: %d of %d characters\n", n, engine.Length(g.Reply, l.Count), l.Max)
		}
	}
	fmt.Fprintf(stdout, "Judged in %s. Nothing was posted.\n", plural(g.Attempts, "attempt", "attempts"))
	return nil
}

// devSetup loads the config and picks the pundit and its model, with the dev
// commands' overrides.
func devSetup(dir, pundit, modelKey, modelName string, getenv func(string) string) (*config.Config, engine.Pundit, config.Model, backend.Backend, error) {
	cfg, err := app.LoadConfig(dir, getenv)
	if err != nil {
		return nil, engine.Pundit{}, config.Model{}, nil, err
	}
	if pundit == "" {
		pundit = cfg.Defaults.Pundit
	}
	p, model, err := cfg.Pundit(pundit)
	if err != nil {
		return nil, engine.Pundit{}, config.Model{}, nil, err
	}
	if modelKey != "" {
		m, ok := cfg.Models[modelKey]
		if !ok {
			return nil, engine.Pundit{}, config.Model{}, nil, fmt.Errorf("there's no model called %q in [models]", modelKey)
		}
		model = m
	}
	if modelName != "" {
		model.Model = modelName
	}
	be, err := app.NewBackend(model)
	if err != nil {
		return nil, engine.Pundit{}, config.Model{}, nil, err
	}
	return cfg, p, model, be, nil
}

// devOutlets turns a comma separated list of outlet names into their limits.
func devOutlets(list string) ([]string, []engine.Limits, error) {
	var outlets []string
	var limits []engine.Limits
	for _, n := range strings.Split(list, ",") {
		n = strings.TrimSpace(n)
		l, ok := devLimits[n]
		if !ok {
			return nil, nil, fmt.Errorf("there's no outlet called %q (have markdown and thoughts)", n)
		}
		outlets = append(outlets, n)
		limits = append(limits, l)
	}
	return outlets, limits, nil
}

// rootCommit is the repository's first commit on HEAD's first parent line.
func rootCommit(ctx context.Context, repo string) (string, error) {
	b, err := gitlog.Since(ctx, repo, "")
	if err != nil {
		return "", err
	}
	if len(b.Commits) == 0 {
		return "", gitlog.ErrNoCommits
	}
	return b.Commits[0].Hash, nil
}

func short(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
