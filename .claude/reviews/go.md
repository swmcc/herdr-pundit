# Go review

Use this before any PR with Go changes. Report findings with the file and line, and
say how sure you are.

## The boundary

- [ ] Nothing in `internal/engine` imports another `internal/` package, a third
      party package, `net/http`, `os` or `os/exec`, or calls `time.Now`
- [ ] New behaviour lives on the right side of the line. Threads, drift calls, the
      score, prompts and the reply rules belong in the engine

## Correctness

- [ ] Every goroutine has an owner and stops when its context is cancelled
- [ ] No data races. Shared state is guarded or owned by one goroutine
- [ ] Errors are wrapped with context and handled once, not logged and returned
- [ ] Model output is untrusted. It goes through the reply rules and call validation
      before anyone sees it, and only plain text reaches an outlet
- [ ] Nothing reaches a model that ADR 0007 says it mustn't: no diffs, no pane output
- [ ] Nothing posts without a keypress
- [ ] Timers and tickers are stopped

## Tests

- [ ] New behaviour has table driven tests
- [ ] Prompt changes come with updated golden files, and the diff reads right
- [ ] Tests pass with `-race`

## Readability

- [ ] Names say what things are. No `mgr`, `util` or `helper`
- [ ] Comments explain why, not what
- [ ] Comments and docs follow the writing style in [AGENTS.md](../AGENTS.md)
