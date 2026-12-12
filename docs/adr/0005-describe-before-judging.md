# 0005. Describe what happened before judging it

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

If a model reads the brief and then the commits, it reads the brief into the
commits. "Add vite build pipeline" becomes "laying groundwork for dark mode".
Models want the work to make sense, and small ones especially.

Recent work on AI-generated diffs ([Intent, Drift and Spotlight](https://arxiv.org/html/2607.29516v1))
gets around this with back-translation: first describe what the change actually
does, then compare that description with the intent.

## Decision

Drafting is two calls:

1. **Describe.** The model sees only the new commit subjects and `diff --stat`, not
   the brief, and writes a short plain description of what happened.
2. **Judge.** The model sees the brief, the latest checkpoint, the description and
   the commits. It returns a call for each commit ([ADR 0006](0006-drift-score-counts-commits.md))
   and the reply, in the pundit's voice.

Each description is stored with its reply. Together they form the thread's
**ledger**: what actually happened, step by step.

## Consequences

- Judgements are harder to fudge, because the description was written blind.
- The ledger is useful on its own: a record of what happened, written without
  knowing what was meant to.
- Two model calls per draft. Locally that's free. On a paid API it roughly doubles
  the cost of a small request.
- The describe prompt has its own golden files.

## Alternatives considered

- **One call.** Cheaper, and it fudges in exactly the way we're trying to prevent.
- **A model per step.** It's possible later, as a config option. A small local
  model describes well enough.
