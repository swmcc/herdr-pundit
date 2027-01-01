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
	"time"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/herdr"
	"github.com/swmcc/herdr-pundit/internal/ui"
)

// pluginID is the pundit's id in herdr-plugin.toml, which names its directories.
const pluginID = "swmcc.pundit"

// shellDirs says where the pundit keeps things when herdr isn't there to say. If the
// herdr plugin has been run on this machine it's the plugin's own directories, so a
// thread started in herdr carries on in a terminal and the other way round.
// Otherwise it's a pundit directory in the usual places. See docs/herdr.md.
func shellDirs(getenv func(string) string) (state, config string, err error) {
	home := getenv("HOME")
	if home == "" {
		return "", "", errors.New("HOME isn't set, so there's nowhere to keep threads")
	}
	state = filepath.Join(home, ".local", "state", "herdr", "plugins", pluginID)
	if isDir(state) {
		return state, filepath.Join(home, ".config", "herdr", "plugins", "config", pluginID), nil
	}
	return filepath.Join(xdg(getenv, "XDG_STATE_HOME", home, ".local/state"), "pundit"),
		filepath.Join(xdg(getenv, "XDG_CONFIG_HOME", home, ".config"), "pundit"), nil
}

// xdg is a base directory from the environment, or its default under home. The spec
// says to ignore one that isn't absolute.
func xdg(getenv func(string) string, name, home, def string) string {
	if d := getenv(name); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(home, filepath.FromSlash(def))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// shellSpace is the repository around dir, standing in for a herdr Space. Any
// directory in the repository is the same thread.
func shellSpace(ctx context.Context, dir string) (app.Space, error) {
	top, err := gitlog.Top(ctx, dir)
	if errors.Is(err, gitlog.ErrNotRepo) {
		return app.Space{}, fmt.Errorf("the pundit reads commits, and %s isn't in a git repository", dir)
	}
	if errors.Is(err, gitlog.ErrNoWorkTree) {
		return app.Space{}, fmt.Errorf("%w. Run it where the files are checked out", err)
	}
	if err != nil {
		return app.Space{}, err
	}
	return app.Space{Dir: top, Label: filepath.Base(top)}, nil
}

// fromShell is the repository and the app, for the pundit run in a terminal.
func fromShell(ctx context.Context, getenv func(string) string) (*app.App, app.Space, error) {
	state, config, err := shellDirs(getenv)
	if err != nil {
		return nil, app.Space{}, err
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, app.Space{}, err
	}
	sp, err := shellSpace(ctx, dir)
	if err != nil {
		return nil, app.Space{}, err
	}
	cfg, err := app.LoadConfig(config, getenv)
	if err != nil {
		return nil, app.Space{}, err
	}
	a, err := app.New(cfg, state)
	if err != nil {
		return nil, app.Space{}, err
	}
	// git gives the real path and herdr may not have, so a thread started there can
	// be under another name for the same place. One started here comes first.
	if _, err := a.Thread(ctx, sp); errors.Is(err, app.ErrNoThread) {
		same, err := a.Store.SameRepo(ctx, sp.Dir)
		if err != nil {
			return nil, app.Space{}, err
		}
		if same != "" {
			sp.Dir = same
		}
	}
	return a, sp, nil
}

// terminal shows a popup in the terminal it's run from, for the repository there.
func terminal(name string, args []string, getenv func(string) string, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "pundit %s doesn't take any arguments: it asks for what it needs\n", name)
		return 2
	}
	a, sp, err := fromShell(context.Background(), getenv)
	if err == nil {
		err = ui.Run(name, a, sp)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pundit %s: %v\n", name, err)
		return 1
	}
	return 0
}

// fromEither is the herdr Space when herdr ran us and the repository in the
// terminal otherwise.
func fromEither(ctx context.Context, getenv func(string) string) (*app.App, app.Space, error) {
	if getenv(herdr.ContextEnv) != "" {
		return fromHerdr(getenv)
	}
	return fromShell(ctx, getenv)
}

// noThread is for a terminal, where the actions app.ErrNoThread names don't exist.
const noThread = "There's no thread here yet. Start one with pundit start."

// hookTimeout is how long a git hook is kept waiting, give or take a second for git
// to let go.
const hookTimeout = 5 * time.Second

// status prints the score and what's waiting. It never asks a model anything, never
// drafts and never posts, so it's safe in a git hook. With --hook it says nothing
// unless there's a thread, ignores the arguments git passes and never fails.
func status(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pundit status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	hook := fs.Bool("hook", false, "for git hooks: quiet when there's no thread, and never fails")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 && !*hook {
		fmt.Fprintln(stderr, "usage: pundit status [--hook]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()

	err := printStatus(ctx, getenv, stdout)
	switch {
	case err == nil, *hook:
		return 0
	case errors.Is(err, app.ErrNoThread):
		fmt.Fprintln(stdout, noThread)
		return 0
	}
	fmt.Fprintf(stderr, "pundit status: %v\n", err)
	return 1
}

func printStatus(ctx context.Context, getenv func(string) string, w io.Writer) error {
	if getenv(herdr.ContextEnv) == "" {
		// Opening the store makes its directories. Looking shouldn't, when there
		// are none to look in.
		state, _, err := shellDirs(getenv)
		if err != nil {
			return err
		}
		if !isDir(state) {
			return app.ErrNoThread
		}
	}
	a, sp, err := fromEither(ctx, getenv)
	if err != nil {
		return err
	}
	st, err := a.Status(ctx, sp)
	if err != nil {
		return err
	}
	batch, err := a.Git.Since(ctx, sp.Dir, st.Thread.LastHead())
	var unreachable *gitlog.UnreachableError
	rewritten := errors.As(err, &unreachable)
	if err != nil && !rewritten && !errors.Is(err, gitlog.ErrNoCommits) {
		return err
	}
	_, err = fmt.Fprintf(w, "🎙️ %s\n   %s\n   %s\n", app.Title(st.Thread), st.Score, waiting(st, len(batch.Commits), rewritten))
	return err
}

// waiting says what there is to do on a thread, in a line.
func waiting(st app.Status, commits int, rewritten bool) string {
	line := "Nothing new to call."
	switch {
	case rewritten:
		line = "The history was rewritten since the pundit last spoke. Have your say to carry on from here."
	case commits > 0:
		line = plural(commits, "new commit", "new commits") + " the pundit hasn't called."
	}
	if st.Drafts > 0 {
		line += " " + plural(st.Drafts, "draft", "drafts") + " waiting."
	}
	if n := len(st.Unsent); n > 0 {
		line += " " + plural(n, "post", "posts") + " not sent everywhere yet."
	}
	return line
}
