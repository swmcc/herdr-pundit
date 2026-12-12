# 0004. Judge every commit against the brief, not the last checkpoint

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

Checkpoints say what you're about to do next. The obvious design judges new work
against the latest checkpoint, since it's the most recent and specific statement
of intent.

That design can't see drift. Each checkpoint looks reasonable next to the one
before, so a chain of reasonable checkpoints can walk anywhere: dark mode, then a
toggle, then a settings page, then a user model, then auth. Judged step by step,
nothing ever drifted. See [drift.md](../drift.md).

## Decision

- Every commit is called against the **brief**. The latest checkpoint is context,
  not the standard.
- When a checkpoint is posted, the pundit says whether the checkpoint itself still
  serves the brief, and flags it if not.
- Changing the brief is an explicit action, **Pundit: change the brief**. The old
  brief stays in the thread, the new one is marked 🔄 and the score restarts.

## Consequences

- Slow drift shows up, which is the whole point.
- A legitimate change of plan needs one extra step. That step is the difference
  between a decision and drift, so it's worth it.
- The prompt always carries the brief, so it can't be trimmed away as the thread
  grows.

## Alternatives considered

- **Judge against the latest checkpoint.** This misses exactly the drift we care about.
- **Judge against every checkpoint.** It's noisy, and old checkpoints are often
  done and irrelevant.
- **Let the model decide when the brief has changed.** That's drift with extra steps.
