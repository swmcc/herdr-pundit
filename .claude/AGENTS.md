# Working on the pundit

This is the shared guide for anyone working on this repo, human or agent. It doesn't
matter which tool you use. Claude Code, Codex, Cursor, OpenCode and the rest should
all follow the same rules.

## What the pundit is

A [herdr](https://herdr.dev) plugin. You write a brief and your agents work. The
pundit calls each new commit for the brief, support or drift, keeps score and drafts
a reply in character. You approve it and it goes to Markdown, Thoughts or another
outlet.

The [README](../README.md) is the spec and [docs/drift.md](../docs/drift.md) is the
thinking behind it. Decisions and their reasons are in [docs/adr](../docs/adr/). If
the code and those disagree, one of them is a bug. The plan lives in the
[milestones](https://github.com/swmcc/herdr-pundit/milestones) and
[issues](https://github.com/swmcc/herdr-pundit/issues).

## Architecture

```
cmd/pundit/            the binary herdr calls: subcommands and popups
internal/engine/       pure: threads, drift calls, the score, prompts, reply rules
internal/outlet/       the Outlet interface, outlettest and each outlet
internal/backend/      the Backend interface, backendtest and each backend
internal/config/       pundit.toml, pundits and the built-ins
internal/gitlog/       commits and diff stats since a ref
internal/github/       briefs to start from, through the gh command
internal/store/        thread state and drafts on disk
internal/herdr/        what herdr passes us: the Space and the directories
internal/app/          the glue: draft, approve, post. Calls everything else
internal/eval/         labelled cases, kappa and the bar. See docs/evals.md
internal/ui/           the popups, thin over internal/app
```

**The engine is pure** ([ADR 0003](../docs/adr/0003-pure-engine.md)). It takes plain
values and returns plain values. It never imports another `internal/` package,
`net/http`, `os` or `os/exec`. It never calls `time.Now`. Its only third party
import is `github.com/rivo/uniseg`, for counting graphemes. `boundary_test.go`
enforces all of this. If you want to cross the line, the interface is wrong.

**The engine owns the shared types.** `engine.Limits`, `engine.Commit`,
`engine.Batch`, `engine.Thread` and friends are defined there. The adapters
import them. Never the other way round.

**Popups do the work.** herdr popups can't hand a value back to the action that
opened them. Each action opens a popup, and the popup reads the context, does the
work and saves its own state. See [docs/herdr.md](../docs/herdr.md).

## Commands

| Command | What it does |
| --- | --- |
| `make build` | Build `bin/pundit` |
| `make test` | Run the tests with `-race` |
| `make fuzz` | Fuzz the reply rules for a minute |
| `make golden` | Regenerate prompt golden files. Read the diff |
| `make eval` | Run the labelled cases against a real model. See [docs/evals.md](../docs/evals.md) |
| `make check` | Everything that must pass before a push |
| `make link` | Build and link the plugin into your local herdr |
| `make hooks` | Install the git hooks so the checks run for everyone |

## Go conventions

- Table driven tests. One table per behaviour, row names that say what they prove.
- Fixtures live in `testdata/`. Prompts are checked against golden files.
- No network, no clock, no herdr in tests. `httptest`, an injected clock, fakes.
- Pass `context.Context` to anything that does I/O.
- Return errors with context (`fmt.Errorf("reading thread %s: %w", id, err)`). Don't log and return.
- No goroutine without a clear owner and a way to stop it.
- Keep third party dependencies to a small, well known set.
- Shared conformance suites (`outlettest`, `backendtest`) are written once. Don't
  repeat their checks in an implementation's own tests.

## Security and safety

- Model output is untrusted. Every draft goes through the reply rules and call
  validation before you see it, and only plain text reaches an outlet.
- The pundit sees commit subjects and `git diff --stat` only ([ADR 0007](../docs/adr/0007-subjects-and-stat-only.md)).
- Nothing posts without a keypress ([ADR 0008](../docs/adr/0008-drafts-only.md)).
- Secrets come from environment variables or the system keychain, never from files.

## Writing style

This is my project and it should read like me.

- British English.
- No Oxford commas. "Red, green and blue", not "red, green, and blue".
- No em dashes or en dashes. Use a full stop, a comma or brackets instead.
- Plain words, short sentences, first person where it fits.

This applies to docs, code comments, commit messages, issues and PRs. `make check`
flags dashes and likely Oxford commas in Markdown.

## Git

- One branch per issue, named like `12-fix-check`.
- Rebase on `main` before opening a PR. History is linear: rebase or squash, never a
  merge commit.
- Every PR links to an issue. Use `Closes #N` when it finishes the issue and `Refs #N`
  when it's part of one. The `issue-link` check fails without it.
- Commit messages start with an emoji that fits the change, for example ✨ feature,
  🐛 fix, 🧪 tests, 📝 docs, 🧹 chore, 🔒 security, 🚀 release.
- Never add AI attribution, `Co-Authored-By` lines or "generated with" footers.
  Commits are authored by the maintainer only.
- When an issue closes, tick its item in the README roadmap in the same PR.

## Before every push

`make check` runs the prose check, the install script tests, `gofmt`, `go vet`,
`go test -race`, `staticcheck` and `govulncheck`. If anything fails, fix it before
pushing. Don't skip checks.

## herdr facts worth knowing

- Plugin docs: <https://herdr.dev/docs/plugins/>
- What actions and popups receive is recorded in [docs/herdr.md](../docs/herdr.md).
- The Space comes from `HERDR_PLUGIN_CONTEXT_JSON` (`workspace_id`, `workspace_label`,
  `workspace_cwd`). Popups don't get `HERDR_WORKSPACE_ID`, so always read the JSON.
- Workspace IDs like `w18` don't survive a server restart. Threads are keyed by the
  Space's directory, not its ID.
- Actions and popups run with the plugin root as their working directory, not the
  Space's.
- No background daemons. `[[build]]` runs `scripts/install.sh` on install and update,
  but not on `plugin link`. It must stay plain POSIX sh.
