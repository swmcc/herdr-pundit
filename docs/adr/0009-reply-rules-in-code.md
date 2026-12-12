# 0009. Reply rules are enforced in code, not in the prompt

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

Replies have to fit every outlet in the thread: 140 code points for Thoughts, 300
graphemes for Bluesky. They should have at most two emojis, no wrapping quotes, no
hashtags and no @-mentions. Small models read these rules and break them anyway.

## Decision

The rules live in `internal/engine` as code. Every model reply is checked. A reply
that breaks a rule gets one retry with the reason. If that one breaks a rule too,
there's no draft. Length is counted the way each outlet counts it, by asking the
outlet for its `Limits`.

The rules are fuzzed: whatever the model returns, an approved draft never breaks an
outlet's limit.

## Consequences

- You never see a draft you can't post.
- An occasional "nothing to say" when a model can't comply twice.
- Emoji counting is properly hard (🧑‍💻 is one grapheme and three code points), so
  this is where the fuzzing earns its keep.

## Alternatives considered

- **Truncate.** It cuts the punchline, which is always at the end.
- **Ask more firmly.** It works on large models, until it doesn't.
