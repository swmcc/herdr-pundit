# 0013. Claude by default, until the evals say otherwise

- **Status:** Accepted
- **Date:** 2026-12-12
- **Amends:** [0011](0011-local-first-models.md), which made a local model the default

## Context

ADR 0011 made a local Ollama model the default, so drafting would be free and
nothing would leave the machine. The first real runs on this repo, against the
same commit:

| Brief | llama3.1:8b | Claude haiku |
| --- | --- | --- |
| A vague test brief | drift | support |
| Exactly what the commit did | **support** (wrong) | for |
| Something unrelated | drift | drift |

In the have-your-say popup, llama3.1:8b also wrote a reply about a build pipeline
that didn't exist, copied from the sport pundit's example line (#49). A pundit that
makes things up in public is worse than one that costs a little.

Three runs aren't an eval, but they're enough to stop defaulting to the model that
got it wrong.

## Decision

- The built-in pundits use `models.claude`: the `claude-cli` backend with `haiku`.
  Haiku because it called every case right, it's quick, and a 140 character reply
  doesn't need a bigger model. `sonnet` or `opus` are one word away.
- `models.local` stays built in, so a local pundit is one line of config.
- This is revisited when the eval set ([#34](https://github.com/swmcc/herdr-pundit/issues/34))
  has numbers. If a local model agrees with people often enough, it goes back to
  being the default.

## Consequences

- Drafting needs Claude Code installed and signed in. Without it, the popup shows the error from `claude`.
- Commit subjects, file names and the brief go to Anthropic, the same data your
  coding agent already sends. Nothing else changes about what the pundit sees
  ([ADR 0007](0007-subjects-and-stat-only.md)).
- Each draft is two short calls against your subscription.
- `claude -p` loads your global `~/.claude` memory, so a pundit may know your name.

## Alternatives considered

- **Keep local as the default and warn.** Most people never change a default, so
  most people would get the wrong calls.
- **Opus.** Slower and heavier for a one line reply, with no evidence it calls
  better than haiku here. The evals can settle it.
