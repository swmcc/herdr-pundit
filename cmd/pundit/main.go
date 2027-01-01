// Command pundit is the binary herdr calls. Each action opens a popup, and the
// popup does the work. See docs/herdr.md.
//
//	pundit popup <start|say|checkpoint|rebrief|drafts|whistle>
//	pundit end
//	pundit dev draft --repo <dir> --brief "..."
//	pundit version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/herdr"
	"github.com/swmcc/herdr-pundit/internal/ui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage:
  pundit popup <start|say|checkpoint|rebrief|drafts|whistle>   the popups herdr opens
  pundit end                                                   end the Space's thread
  pundit dev draft --repo <dir> --brief "..."                  draft a reply without herdr, posting nothing
  pundit version`

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "pundit %s\n", version)
		return 0
	case "popup":
		return popup(args[1:], getenv, stderr)
	case "end":
		return end(getenv, stdout, stderr)
	case "dev":
		return dev(args[1:], getenv, stdout, stderr)
	case "help", "--help", "-h":
		fmt.Fprintln(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "pundit: there's no %s command\n%s\n", args[0], usage)
		return 2
	}
}

// fromHerdr is the Space and the app, wired from what herdr passes.
func fromHerdr(getenv func(string) string) (*app.App, app.Space, error) {
	env, err := herdr.FromEnv(getenv)
	if err != nil {
		return nil, app.Space{}, err
	}
	cfg, err := app.LoadConfig(env.ConfigDir, getenv)
	if err != nil {
		return nil, app.Space{}, err
	}
	a, err := app.New(cfg, env.StateDir)
	if err != nil {
		return nil, app.Space{}, err
	}
	return a, app.Space{Dir: env.Space.Dir, Label: env.Space.Label}, nil
}

func popup(args []string, getenv func(string) string, stderr io.Writer) int {
	if len(args) != 1 || !slices.Contains(ui.Popups, args[0]) {
		fmt.Fprintf(stderr, "pundit popup: which one? %s\n", strings.Join(ui.Popups, ", "))
		return 2
	}
	a, sp, err := fromHerdr(getenv)
	if errors.Is(err, herdr.ErrOutsideHerdr) {
		fmt.Fprintf(stderr, "pundit popup %s: %v\n", args[0], err)
		return 1
	}
	if err != nil {
		// A popup closes when the process exits, so show the error until a key.
		if uiErr := ui.RunError(args[0], err); uiErr != nil {
			fmt.Fprintf(stderr, "pundit popup %s: %v\n", args[0], err)
		}
		return 1
	}
	if err := ui.Run(args[0], a, sp); err != nil {
		fmt.Fprintf(stderr, "pundit popup %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

func end(getenv func(string) string, stdout, stderr io.Writer) int {
	a, sp, err := fromHerdr(getenv)
	if err != nil {
		fmt.Fprintf(stderr, "pundit end: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	t, err := a.End(ctx, sp)
	if err != nil {
		fmt.Fprintf(stderr, "pundit end: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Ended the thread for %s. Final score: %s\n", app.Title(t), t.Score().Line(a.Now()))
	return 0
}
