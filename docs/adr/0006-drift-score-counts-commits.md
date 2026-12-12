# 0006. The drift score counts commits

- **Status:** Accepted, amended by [0014](0014-no-draft-after-two-bad-answers.md): two bad answers make no draft
- **Date:** 2026-12-12

## Context

A drift score makes drift visible at a glance, and it's the joke the sport pundit
has been waiting for: `BRIEF 1-3 DRIFT`. It needs to be something a small local
model can produce reliably, and something you can check by eye.

## Decision

- Each new commit gets exactly one call: `for`, `support` or `drift`.
- The model returns calls as structured output. The engine checks that every new
  commit has exactly one valid call. If not, it retries once and then drafts
  without a score. It never guesses one.
- The score is the count of `for` commits against `drift` commits since the brief
  (or since the brief last changed). `support` counts for neither.
- Every call is shown in the draft popup, and you can change one before approving.
- The score goes to the Markdown outlet and into the pundit's prompt. It's never
  posted to an outlet on its own.

## Consequences

- It's crude, on purpose. It counts commits, not lines, because size doesn't tell
  you whether something is the point.
- It's only as good as the commit subjects. "wip" will get `support` or nonsense.
- It's not a metric to manage. Anyone optimising for it will split commits, and
  will be told so by the sarcastic pundit.

## Alternatives considered

- **A 0 to 100 drift percentage.** It looks precise but isn't. Small models give
  different numbers each run.
- **Weight by lines changed.** It rewards renames and punishes one-line fixes.
- **Embedding distance between brief and commits.** It's cheap and opaque, and you
  can't argue with it.
