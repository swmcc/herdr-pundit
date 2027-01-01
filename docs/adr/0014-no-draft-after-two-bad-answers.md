# 0014. Make no draft after two bad answers

- **Status:** Accepted
- **Date:** 2026-12-12
- **Amends:** [0006](0006-drift-score-counts-commits.md), which said the pundit drafts without a score

## Context

ADR 0006 says that when the model gets the calls wrong, the pundit "retries once and
then drafts without a score". The code has never done that. `Generate` in
`internal/app/generate.go` gives up with no draft at all, which is what ADR 0009
already says for a reply that breaks a rule twice. The two records disagree, and
the code sides with 0009 (#47).

The code is right. A draft without calls can't be scored, and you can't review it
honestly either: the draft popup is where you see each call and overrule one, and
there would be nothing to see. Approving it would add a reply to the thread that
the score knows nothing about.

## Decision

Drafting asks the model twice at most, then either has a draft that's complete or
has none. Each kind of failure ends like this:

- **A judge answer that doesn't parse, gets the calls wrong or breaks a reply
  rule** gets one retry, with every problem fed back at once. If the second answer
  has a problem too, there's no draft and the popup says what was wrong with it.
- **Good calls and an empty reply** mean the pundit had nothing worth saying.
  There's no draft and no retry.
- **The backend failing** (the model isn't running, the network is down, the key is
  turned down) isn't retried, because it isn't the answer's fault. There's no draft
  and the popup shows the error.

In every case nothing is saved. Drafts already waiting stay, the thread doesn't
move on and the next draft covers the same commits. A draft is never saved without
a valid call for every commit, and the pundit never guesses one.

A call that leaves its commit's hash out is still valid when there's no doubt which
commit it means. Either it's the only call on the only commit, whatever subject it
gives, or it repeats a subject that exactly one of the commits has ([#61](https://github.com/swmcc/herdr-pundit/issues/61)).
The call itself is always the model's.

## Consequences

- Every draft you see has a call for every commit, so the score is always complete.
- A small model that can't get the calls right twice gives you an error rather than
  a reply. Ask again with **Pundit: have your say**, or pick another model.
- The rest of ADR 0006 stands: one call per commit, the score counts commits and
  you can change any call before approving.

## Alternatives considered

- **Draft without a score, as 0006 said.** The reply would go into the thread with
  commits nobody called, and the score would quietly skip them.
- **Call the uncertain commits `support`.** That's guessing, and support is already
  where drift can hide ([#35](https://github.com/swmcc/herdr-pundit/issues/35)).
