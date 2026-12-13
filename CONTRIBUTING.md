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
make setup
make check
```

`make setup` installs `staticcheck` and `govulncheck` at the pinned versions
(`make tools`) and the git hooks (`make hooks`). `make check` runs the prose check,
the install script tests, `gofmt`, `go vet`, `go test -race ./...`, `staticcheck`
and `govulncheck`. It must pass before every push. CI runs the same thing.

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
(`--model claude --model-name sonnet`), `--pundit` picks the voice and `--verbose`
prints every prompt and the model's raw answers. `--outlets` sets whose limits the
reply must fit (`markdown,thoughts` by default) and `--config` reads `pundit.toml`
and your pundits from another directory.

## How the code is laid out

```
cmd/pundit/            the binary herdr calls: subcommands and popups
internal/engine/       pure logic: threads, drift, prompts, reply rules
internal/outlet/       the Outlet interface, outlettest and each outlet
internal/backend/      the Backend interface, backendtest and each backend
internal/config/       pundit.toml, pundits and the built-ins
internal/herdr/        what herdr passes actions and popups
internal/gitlog/       commits and diff stats
internal/store/        thread state and drafts on disk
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
- **Golden files for prompts.** Run `make golden` to regenerate them, then read the
  diff. A prompt change should be visible in review. The Markdown outlet has a
  golden file too: `go test ./internal/outlet/markdown -update`. Only those two
  packages know the `-update` flag, so `go test ./... -update` fails.
- **No network, no clock, no herdr.** Use `httptest`, the injected clock and the
  in-memory fakes.
- **Don't repeat the shared suites.** If `outlettest` or `backendtest` already
  checks it, don't check it again.

## Adding a pundit

A pundit is a TOML file. The built-in ones are in `internal/config/pundits/` and are
embedded in the binary. Your own go in `pundits/` in the plugin's config directory
(`herdr plugin config-dir swmcc.pundit`), and one with the same name as a built-in
replaces it. This is `tactician.toml`:

```toml
name   = "tactician"
icon   = "📋"
emojis = ["📋", "🧠", "♟️"]
model  = "claude"
prompt = """
You're a football manager reviewing the session at half time.
Talk about shape, discipline and whether the team is sticking to the plan.
Calm, specific, a little disappointed.
"""
```

Those five fields are all there is, and an unknown one is an error. `name` must
match the file name. `icon` is one emoji and starts every reply. `emojis` can list
at most five. `model` names a `[models]` entry: `claude` (the default, `claude -p`
with haiku), `codex` (`codex exec` with Codex's default model) and `local` (Ollama
with `llama3.1:8b`) are built in, and `pundit.toml` can add more. `prompt` is the voice.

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
pull request. An outlet with no limit returns `engine.Limits{}`, like Markdown.
`Post` and `Reply` return `outlet.ErrTooLong` for a post over the limit, before
anything is sent, and stop when the context is cancelled.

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
works in a later run. Limit checks are skipped for an outlet with no limit. To see
working examples, read `internal/outlet/outlettest/outlettest_test.go` (an in-memory
outlet) and `internal/outlet/thoughts/thoughts_test.go` (a real one, with its fake
in `fake_test.go`).

Only add tests of your own for things specific to the service, like its auth flow.

**4. Register it** in the `Outlets` function in `internal/app/wire.go`, which builds
every outlet that's set up. Its settings go in `internal/config`: a field on
`Config`, an `[outlets.bluesky]` table in `fileConfig` and its checks in `apply`. Add
its limits to `devLimits` in `cmd/pundit/dev.go` so the dev command can hold a
reply to them, and document it in the README's outlet table. The start popup
offers every outlet `Outlets` returns.

Backends work the same way, with `backendtest.Run` and a `backendtest.Harness`.
They're made in `NewBackend`, in the same file.

## Commits and pull requests

- Write commit subjects for a reader. The pundit reads them too, and "wip" tells it
  nothing.
- Keep a pull request to one thing.
- Run `make check` before pushing.

## Design changes

If you want to change something an ADR decided, write a new ADR that supersedes it
using [the template](docs/adr/template.md). Say what changed and why the old reasons
no longer hold.
