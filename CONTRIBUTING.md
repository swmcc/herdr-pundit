# Contributing

Thanks for looking. The most useful contributions are new pundits, new outlets and
arguments with the design.

> v0.1 isn't released yet. Arguments with the design are especially welcome now,
> while they're cheap.

## Start with an issue

Everything starts with an issue, even small things. Say what you want to change
and why. For anything that changes a decision in [docs/adr](docs/adr/), the issue
becomes a new ADR in the pull request.

## Getting set up

You need Go (the version is in `go.mod`), `make` and git.

```bash
git clone https://github.com/swmcc/herdr-pundit
cd herdr-pundit
make check
```

`make check` runs `go test -race ./...`, `go vet`, `staticcheck` and
`govulncheck`. It must pass before every push. CI runs the same thing.

## Developing

`make link` builds the plugin and links it into your local herdr, and
`make unlink` takes it out again.

To try prompts and models without herdr, run the pipeline on any repository:

```bash
make build
bin/pundit dev draft --repo ~/Code/swm.cc --brief "Adding dark mode tonight" --since abc1234
```

It describes the commits after `--since` (the commit the brief was written at,
the first commit by default), judges them against the brief, runs the reply rules
and prints the calls, the score and the reply. It posts nothing and saves nothing.
`--model` picks another `[models]` entry, `--model-name` swaps the model itself
(`--model claude --model-name haiku`), `--pundit` picks the voice and `--verbose`
prints every prompt and the model's raw answers.

## How the code is laid out

```
internal/engine/       pure logic: threads, drift, prompts, reply rules
internal/outlet/       the Outlet interface, outlettest and each outlet
internal/backend/      the Backend interface, backendtest and each backend
internal/herdr/        what herdr passes actions and popups
internal/gitlog/       commits and diff stats
internal/store/        thread state on disk
internal/app/          the flows: start, draft, approve, post
internal/ui/           the popups, thin over internal/app
```

The engine doesn't touch the outside world, and a test fails the build if it tries
([ADR 0003](docs/adr/0003-pure-engine.md)). If your change needs the engine to read
a file or call a model, pass the result in instead.

## Testing

- **Table driven.** One table per behaviour and one row per case, with a row name that
  says what it proves.
- **Fixtures in `testdata/`.** Real commit logs, diff stats and threads, not inline
  strings.
- **Golden files for prompts.** Run `go test ./... -update` to regenerate them,
  then read the diff. A prompt change should be visible in review.
- **No network, no clock, no herdr.** Use `httptest`, the injected clock and the
  in-memory fakes.
- **Don't repeat the shared suites.** If `outlettest` or `backendtest` already
  checks it, don't check it again.

## Adding a pundit

A pundit is a TOML file in `pundits/`:

```toml
name   = "tactician"
icon   = "📋"
emojis = ["📋", "🧠", "♟️"]
model  = "local"
prompt = """
You're a football manager reviewing the session at half time.
Talk about shape, discipline and whether the team is sticking to the plan.
Calm, specific, a little disappointed.
"""
```

A good pundit has a clear voice and still cares about the brief. Every pundit is
given the drift score and the call for each commit. The voice changes how it says
things, not whether it notices drift.

Include three example drafts in the pull request: one on brief, one drifting and one
with a bad checkpoint.

## Adding an outlet

Here's a worked example, adding Bluesky.

**1. Implement the interface** in `internal/outlet/bluesky/bluesky.go`:

```go
package bluesky

type Bluesky struct {
	baseURL string
	creds   Credentials
	http    *http.Client
}

func New(baseURL string, creds Credentials) *Bluesky { ... }

func (b *Bluesky) Name() string { return "bluesky" }

func (b *Bluesky) Limits() engine.Limits {
	return engine.Limits{Max: 300, Count: engine.Graphemes}
}

func (b *Bluesky) Post(ctx context.Context, p outlet.Post) (outlet.Ref, error)  { ... }
func (b *Bluesky) Reply(ctx context.Context, parent outlet.Ref, p outlet.Post) (outlet.Ref, error) { ... }
```

`Limits` must count the way the service counts. Read its docs, and if they're vague,
test against the real thing once by hand and write down what you found in the
pull request.

**2. Write a fake** in `internal/outlet/bluesky/blueskyfake/`: an `httptest.Server`
that behaves like the real API for the calls you make, including its errors. Give it
three small helpers the shared suite uses to see the far end:

- `Parent(ref outlet.Ref) (outlet.Ref, bool)`: what the post at `ref` was filed
  under. A root post's parent is empty. It returns false if there's no such post.
- `Sent() int`: how many posts and replies have reached it.
- `Fail()`: make every request from now on fail the way the real service does.

**3. Run the shared suite** in `internal/outlet/bluesky/bluesky_test.go`:

```go
func TestBluesky(t *testing.T) {
	outlettest.Run(t, func(t *testing.T) outlettest.Fixture {
		srv := blueskyfake.New(t)
		return outlettest.Fixture{
			Open:   func() outlet.Outlet { return bluesky.New(srv.URL, srv.Credentials()) },
			Parent: srv.Parent,
			Sent:   srv.Sent,
			Fail:   srv.Fail,
		}
	})
}
```

The suite builds a fresh fixture, and so a fresh fake, for every check. `Open` must
return a new outlet each time it's called, so the suite can prove a stored ref still
works in a later run. Limit checks are skipped for an outlet with no limit. To see a
working example, read `internal/outlet/outlettest/outlettest_test.go`.

Only add tests of your own for things specific to the service, like its auth flow.

**4. Register it** in `Outlets` in `internal/app/wire.go`, with its settings in
`internal/config`, and document it in the README's outlet table. The start popup
offers every outlet that's set up.

Backends work the same way, with `backendtest.Run`.

## Commits and pull requests

- Write commit subjects for a reader. The pundit reads them too, and "wip" tells it
  nothing.
- Keep a pull request to one thing.
- Run `make check` before pushing.

## Design changes

If you want to change something an ADR decided, write a new ADR that supersedes it
using [the template](docs/adr/template.md). Say what changed and why the old reasons
no longer hold.
