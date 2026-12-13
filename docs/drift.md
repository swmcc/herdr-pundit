# Drift

A thousand commits can each be correct while the project as a whole stops doing what
you set out to do. Every diff passes review. Every test is green. Three weeks later
you've a new build pipeline, a plugin system and no dark mode.

That's drift, and it's what the pundit is for. The jokes are how it gets your
attention.

## Where this comes from

This is the follow-up to my NIDC 2026 talk, *Getting Shit Done in Two Worlds*
([write-up](https://swm.cc/writing/nidc-takeaway-recipes/),
[slides](https://swm.cc/talks/nidc-2026/)). The talk was about undo: put each
change in a 2×2 by how costly it is if wrong and how hard it is to undo, and give
it the gate it deserves. It closed on the hole in that model:

> A thousand perfectly undoable changes can add up to an architecture nobody on
> earth can undo. … The 2×2 governs changes, not drift. Drift needs its own gate.

If the talk's controls were recipes, this is the next one:

| Control 7 · Detect | The drift gate |
| --- | --- |
| Tag | A pre-mortem for the plan, run continuously against the work |
| Serves | Anyone whose agents commit faster than they can read |
| Gate | Across all four quadrants. Drift doesn't care which box a change was in. |
| Ingredients | A one-line brief, honest commit subjects, a pundit and a human who reads the score |
| Method | Write the brief. Let the agents work. Have the pundit call each commit for, support or drift against the brief. Change the brief on the record when the plan changes. Read the ledger when you're done. |
| Chef's note | Every commit was reviewed. Every commit was undoable. The score still says 1-3. |

## Why reviews and tests miss it

Most checks look at one change at a time:

- **Code review** asks whether this diff is good. It rarely asks whether this diff
  is still the plan.
- **Tests** check what you wrote down. They can't check what you meant and never
  wrote down.
- **Agents** judge each step against the step before. Their context fills up, the
  original goal gets further away and they [drift more the longer they run](https://arxiv.org/abs/2505.02709).

Drift is a property of the path, not of any single step. You can only see it by
keeping the whole path and looking back along it. A pundit thread is exactly that:
the brief, every checkpoint and every reply, in order.

## What's out there already

| Approach | What it catches | What it misses |
| --- | --- | --- |
| Per-diff intent checks ([Intent, Drift and Spotlight](https://arxiv.org/html/2607.29516v1)) | A diff that ignores the request or adds things nobody asked for | Slow drift, where every diff passes on its own |
| Spec-driven development ([Kiro, Spec Kit and Tessl](https://www.martinfowler.com/articles/exploring-gen-ai/sdd-3-tools.html)) | Code that no longer matches a written spec | Needs a full spec up front, and [specs go stale](https://dev.to/kunalsharda/spec-driven-development-with-ai-is-real-now-the-stale-spec-is-the-part-nobody-fixed-2001) |
| Fitness functions and architecture tests ([ArchUnit](https://www.archunit.org/), [agentic entropy](https://codex.danielvaughan.com/2026/08/14/agentic-entropy-architectural-drift-coding-agents-codex-cli-conformity-seeding-spec-growth-engine-defence/)) | Broken structural rules | Anything nobody thought to write a rule for |
| Goal-drift research ([Arike et al.](https://arxiv.org/abs/2505.02709), [coding agents](https://arxiv.org/pdf/2603.03456), [changing intent](https://arxiv.org/pdf/2609.32520)) | How and when agents lose their goal | It's measurement, not a tool you run on your project |

The pundit doesn't replace any of these. It sits in the gap between them: a cheap,
continuous, human-written brief, checked against the whole history rather than the
latest diff.

## How the pundit measures it

### 1. Say what happened before judging it

Before writing a reply, the pundit first describes what the new commits actually
did, in plain words, without looking at the brief. Only then does it compare that
description with the brief. This is the back-translation idea from the per-diff
intent work, applied to a run of commits instead of one.

Doing it in two steps stops the model reading the brief into the commits. "Add vite
build pipeline" is not dark mode, however much the model would like to be helpful.

The description is stored with the reply. Over a thread, these build up into a
**ledger**: what actually happened, step by step, next to what was meant to.

### 2. Every commit gets a call

Each new commit is marked as one of:

| Call | Meaning | Example against "add dark mode" |
| --- | --- | --- |
| **for** | Moves the brief forward | `add theme toggle` |
| **support** | Needed housekeeping, neither for nor against | `fix flaky test` |
| **drift** | Work the brief didn't ask for | `add vite build pipeline` |

The model returns these as structured output, and the engine checks it: every new
commit gets exactly one call, and nothing else is accepted. If the output doesn't
parse or the calls are wrong, the pundit retries once with the problem fed back.
If that fails too there's no draft ([ADR 0014](adr/0014-no-draft-after-two-bad-answers.md)). It never invents a call.

### 3. The score

The thread keeps a running score: **BRIEF** is the number of `for` commits and
**DRIFT** the number of `drift` commits. `support` doesn't count either way.

```
BRIEF 1-3 DRIFT · 40'
```

The minutes are time since the brief. The score is shown in the draft popup, written
to the Markdown outlet and given to the pundit, so a sport pundit can call a 1-3
scoreline for what it is. It is never posted on its own: outlets get the reply,
the score is context.

The score is deliberately crude. It counts commits, not lines, because a one-line
commit can be the whole point and a thousand-line one can be a rename. It's a prompt
to look, not a metric to manage.

That means it depends on how your agents commit. One agent makes one commit and
another makes twenty for the same work, and the scores are nothing alike. So the
draft popup says so under the score, with the size of the new work beside it.

### 4. Always against the brief, never just the last checkpoint

Checkpoints are where drift hides. Each one looks reasonable next to the one before:

```
🌙 Brief:      dark mode, one hour
🙋 Checkpoint: theme toggle next
🙋 Checkpoint: the toggle needs a settings page
🙋 Checkpoint: settings need a user model
🙋 Checkpoint: users need auth
```

Every step follows from the last. The last one has nothing to do with the first.

So every commit is called against the **brief**, with the latest checkpoint as
extra context. When you post a checkpoint, the pundit also says whether the
checkpoint itself still serves the brief. A checkpoint that doesn't is flagged as
it's posted, before any work is done on it.

### 5. Drift isn't a sin

Drift is the normal state of a project, not a failure of character. PMI found
[52% of projects](https://www.pmi.org/learning/library/scope-creep-rising-11308)
had scope creep in 2018, up from 43% five years before. Martin Fowler argues for
[opportunistic refactoring](https://www.martinfowler.com/bliki/OpportunisticRefactoring.html):
tidy what you touch, when you touch it. The cost is review, because a pull request
that mixes a feature with cleanup is harder to read. And agents drift more than
people: one preliminary study found taking a single scope sentence out of the
prompt took an agent's out of scope changes from
[0% to 17%](https://arxiv.org/pdf/2605.18583).

So the pundit doesn't stop drift and doesn't scold it. It makes it visible, so the
choice is yours. Keep it, split it into its own pull request or change the brief.
That's also why the evals hold it to [precision as well as recall](evals.md#the-bar).
A pundit that calls every bit of good cleanup drift gets ignored.

### 6. Changing your mind isn't drift

Plans change for good reasons. If you decide auth really is the job now, run
**Pundit: change the brief**. The old brief stays in the thread, the new one is
posted in your words and marked 🔄, and the score starts again from that point.

That's the line between drift and a decision: a decision is written down by you,
on the record, before the work.

## What it can't do

- **It can't tell you the code works.** It sees commit subjects and `git diff
  --stat`, not the code. Commit 1,000 may still be broken. That's what tests and
  review are for.
- **It's only as good as your commit subjects.** "wip" and "fix" give it nothing.
  Agents usually write better subjects than people do, which helps.
- **It's only as good as the brief.** "Improve things" can't drift because it never
  pointed anywhere.
- **Small models misjudge.** Every call is visible in the draft, and you can
  override a call before approving. How often they misjudge isn't known yet. That's
  what the eval set is for ([#34](https://github.com/swmcc/herdr-pundit/issues/34)).
- **Support can hide drift.** "Bump deps", "refactor layout partials" and even "add
  vite build pipeline" can all be argued as housekeeping. An unsure model will reach
  for support, which counts for neither side, so the score undercounts drift in
  exactly the cases that matter. v0.1.x shows support in the score and makes each
  support call name the part of the brief it serves ([#35](https://github.com/swmcc/herdr-pundit/issues/35)) ([#36](https://github.com/swmcc/herdr-pundit/issues/36)).
- **Some squashes hide commits.** A merge is called by the commits it brought in, and
  a squash by the commits its body lists. A squash that doesn't list them is one
  commit called by its pull request title ([ADR 0016](adr/0016-unpack-merges-and-squashes.md)).
- **The score depends on how agents commit.** One commit or twenty for the same work
  gives very different scores. It's a prompt to look, never a measurement ([#40](https://github.com/swmcc/herdr-pundit/issues/40)).
- **The input is thin on purpose.** Subjects and file names keep it private but cap
  how good the calls can be. Commit bodies are the obvious next input, because
  they're written for people to read ([#39](https://github.com/swmcc/herdr-pundit/issues/39)).
- **It only helps if there's a brief.** People who drift skip briefs too. Taking the
  brief from the pull request or issue would help ([#43](https://github.com/swmcc/herdr-pundit/issues/43)).

## How we'll know it works

Everything tested in v0.1 is about form: a reply fits its outlets, the calls parse,
the prompts haven't changed. None of it says whether a call is right. A system can
pass every one of those checks and still reach the wrong conclusion.

So the next milestone is an eval set, not a feature: twenty to fifty labelled cases,
each a brief, a checkpoint chain and commits with the call a person would make, run
against a local model and Claude with an agreement score. The plan is in
[evals.md](evals.md). Auto mode waits for those numbers, because automating an
unmeasured judge only automates confident wrong opinions.

## Where it goes next

In order:

1. **Evals** (v0.1.x): measure the judge before trusting it ([#34](https://github.com/swmcc/herdr-pundit/issues/34)).
2. **Honest scores** (v0.1.x): support shown and justified, merges unpacked ([#35](https://github.com/swmcc/herdr-pundit/issues/35)) ([#36](https://github.com/swmcc/herdr-pundit/issues/36)) ([#37](https://github.com/swmcc/herdr-pundit/issues/37)).
3. **Final whistle** (v0.1.x): a verdict on the whole thread from the ledger. What
   was meant, what happened and where they parted. The ledger and the verdict are
   the substance. The commentary is how it gets read ([#38](https://github.com/swmcc/herdr-pundit/issues/38)).
4. **Outside herdr** (v0.2): a CLI and a git hook, since the engine doesn't know
   about herdr ([#42](https://github.com/swmcc/herdr-pundit/issues/42)).
5. **Auto mode** (v0.2): a draft whenever an agent finishes, once the evals allow it ([#41](https://github.com/swmcc/herdr-pundit/issues/41)).
6. **Drift across Spaces** (v0.2): one brief, several agents, a score for each.
- **Invariants** (later, maybe): short rules in the brief, like "no new
  dependencies", checked against `diff --stat` and the commit subjects.
- **Quadrant trailers** (later, maybe): read the `Quadrant:` and `Gate:` trailers
  from the talk's control 5, so a drift commit in the costly, hard-to-undo corner is
  called louder than one in let-it-run.

See [ADR 0004](adr/0004-judge-against-the-brief.md),
[ADR 0005](adr/0005-describe-before-judging.md) and
[ADR 0006](adr/0006-drift-score-counts-commits.md) for the reasoning behind these
choices.
