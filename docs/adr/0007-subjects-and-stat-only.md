# 0007. The pundit sees commit subjects and `diff --stat` only

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

The more the pundit sees, the better it can judge, and the more it can leak. Its
replies go to public outlets. Its model may be remote. Terminal output contains
tokens, paths and customer data. Diffs contain code you haven't published.

## Decision

For each draft the pundit sees only: its persona, the brief and latest checkpoint,
your instructions, the thread so far, and the subjects of new commits with
`git diff --stat`. Never pane output, scrollback, full diffs or your prompts to
the agent.

## Consequences

- Commit subjects and file names were already written for other people to read.
  The pundit reads what you'd show a colleague.
- It can't tell whether code works, only what it was meant to do. That's fine for
  drift ([drift.md](../drift.md)) and stated plainly in the README.
- Bad commit subjects make a bad pundit.

## Alternatives considered

- **Full diffs.** They'd be better judgements and a real leak risk. They'd also blow
  small models' context.
- **Pane output.** It's the most informative and the most dangerous. No.
- **A per-thread opt-in for diffs.** It's possible later, local models only. Not v0.1.
