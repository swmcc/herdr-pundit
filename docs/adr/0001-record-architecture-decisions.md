# 0001. Record architecture decisions

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

The pundit was designed before it was written. The README is the spec, but a spec
says what, not why. Six months from now, someone (probably me) will want to know
why the pundit can't see diffs, or why the score counts commits instead of lines.

It would also be odd for a tool about drift to drift from its own design without
noticing.

## Decision

Significant decisions are recorded as short ADRs in `docs/adr/`, using
[template.md](template.md). A record is never edited after it's accepted, except to
change its status. A changed decision gets a new record that supersedes the old.

## Consequences

- The reasoning survives the people who did it.
- Changing a decision costs a page of writing. That's the point.
- Small decisions don't need one. If in doubt, it doesn't.

## Alternatives considered

- **Decisions in the README.** It's for users, and it should stay short.
- **Decisions in issues.** They're easy to lose and hard to read in order.
