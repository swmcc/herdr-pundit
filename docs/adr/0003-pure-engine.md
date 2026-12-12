# 0003. The engine is pure, and a test enforces it

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

The interesting logic is threads, briefs, checkpoints, the drift score, building
prompts and the reply rules. The awkward parts are herdr, git, models, the network
and the clock. If the two mix, the interesting logic becomes hard to test and
impossible to move.

## Decision

`internal/engine` takes plain values and returns plain values. It doesn't import
any other `internal/` package, `net/http`, `os` or `os/exec`. It never calls
`time.Now`. Time is passed in. Its one third party import is
`github.com/rivo/uniseg`, because counting graphemes is part of the reply rules and
the standard library can't do it.

A test in `internal/engine` parses the package with `go/parser` and fails if a
forbidden import or a call to `time.Now` appears. The boundary is a test, not a convention.

## Consequences

- The engine is tested with table-driven tests and golden files, with no fakes at all.
- Everything with side effects lives in thin adapters, tested against fakes.
- If herdr stops being where I work, the engine moves to a new host unchanged.
- Some plumbing has to pass values in that would be easier to fetch. That's the price.

## Alternatives considered

- **A convention in CONTRIBUTING.md.** Conventions are kept until the first deadline.
- **A separate Go module.** It's stronger, but awkward to work on for one project.
