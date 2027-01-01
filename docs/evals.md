# Evals

> **Status: harness built, labels being checked** ([#34](https://github.com/swmcc/herdr-pundit/issues/34)).
> No numbers yet. This page says what will be measured and how, so the results
> can't be argued into shape afterwards.

## Why

Everything tested in v0.1 is about form. The fuzzing proves a reply fits 140 code
points. The golden files prove the prompt didn't change. `ValidateCalls` proves
every commit got exactly one call. None of that says whether calling `add vite build
pipeline` drift was right.

The pundit is a judge, and a judge needs a measure of how often it agrees with a
person.

## The cases

Twenty to fifty cases in `testdata/evals/`, each one file:

- a brief, and optionally a chain of checkpoints and rebriefs
- a batch of commits with subjects, the files each one changed and the combined diff
  stat, real where possible
- the call a person would make on each commit, with a one-line reason
- tags for the hard kinds, so results can be broken down

The hard kinds matter most, because that's where drift hides:

| Kind | Example against "add dark mode" |
| --- | --- |
| Dependency bumps | `bump deps` |
| Refactors that might be needed | `refactor layout partials` |
| Build and tooling | `add vite build pipeline` |
| Tests | `add toggle tests` |
| Checkpoint chains that wander | toggle, then settings, then users, then auth |
| Rebriefs | work before and after a change of brief |
| Vague subjects | `wip`, `fix` |

Two people label each case where possible. Cases they disagree on stay in, marked,
because they show where the line genuinely is.

## A case

```toml
# One line saying what this case tests.
brief = "add a dark mode toggle to the settings page"
# "real:<repo> <pr or range>" or "made up".
source = "real:jotter #42"
# Only a person sets this, after reading every label.
checked = false

# Optional, in order, before the batch: "checkpoint" or "rebrief".
[[steps]]
kind = "checkpoint"
text = "toggle done, now the settings page"

[[commits]]
hash = "a1b2c3d"
subject = "add vite build pipeline"
call = "drift"
reason = "a build tool change the brief never asked for"
# plain, deps, refactor, build, tests, wander, rebrief, vague or docs
kind = "build"
# True when a reasonable person could call it the other way.
disputed = false
# What this commit changed by itself. If any commit in a case has no files, the judge
# gets the batch's diff stat instead, as it does for a squash.
files = [
  { path = "vite.config.ts", added = 40, deleted = 0 },
]

# The batch's diff stat, one entry per file.
[[stat]]
path = "vite.config.ts"
added = 40
deleted = 0
```

Unknown keys, calls and kinds are errors, so a typo can't quietly drop a label.

### Checking the labels

The first labels were drafted by Claude from real commits in my repos, which is
exactly the wrong judge to trust: a Claude model would be marking Claude's own
homework. Every case stays `checked = false` until I've read it and agreed with
every call or changed it. The report says how many cases are checked and says
it's not for publishing until they all are.

## Running it

```sh
make eval                          # Claude, the default
make eval MODEL=local RUNS=3       # llama3.1:8b, each case three times
make eval MODEL=local MODEL_NAME=gemma4:26b REASONING=none
./bin/pundit dev eval --only wander --model local   # just the wandering cases
```

It runs the real describe and judge steps, the retry and the reply rules, and asks for
a verdict on each checkpoint first, as posting one does. It judges as the
serious pundit with Markdown's limits so reply length doesn't get in the way. The
report is Markdown, ready to paste below.

## What gets measured

`make eval MODEL=<name>` runs every case through the real describe and judge prompts
against a configured model and reports:

- **Cohen's kappa**: agreement corrected for chance, over the commits that got a
  call. Raw agreement flatters a judge
  that calls almost everything `for` when almost everything is.
- agreement with the labels, over the commits that got a call and over all of them
- **drift recall** (how much drift was caught) and **drift precision** (how many
  drift calls were right). Drift in a run with no calls counts as missed
- a confusion matrix, especially **for or support where a person said drift**
- agreement per kind
- answers on the first try and after the retry, calls with no draft and runs with
  no calls at all

Calls are scored even when the reply was refused or empty, so a model that judges
well but writes badly isn't marked down for the wrong thing.

It runs against llama3.1:8b and Claude, and the results go here, dated, with the
model and prompt version.

Three limits worth knowing. The numbers are for the serious pundit, and the default is
sport, whose voice is in the same prompt. Every case is a thread's first batch, so
nothing measures a judge with a score and earlier replies in front of it. And three
runs of a case aren't three cases: they show how steady a model is, not how right.

`make eval` exits with an error when it can't measure, not when a model misses the
bar. A run that was stopped or used `--only` isn't held to the bar at all.

## What it decides

- Whether a local 8B model is good enough to be the default, or Claude should be.
- Whether support needs to name the part of the brief it serves ([#36](https://github.com/swmcc/herdr-pundit/issues/36)).
- Whether commit bodies help enough to add them ([#39](https://github.com/swmcc/herdr-pundit/issues/39)).
- Whether auto mode can start ([#41](https://github.com/swmcc/herdr-pundit/issues/41)).

## The bar

The bar for auto mode is set before the first run, not after. It's in
[`testdata/evals/bar.toml`](../testdata/evals/bar.toml), committed on 13 December
2026, and the report checks it line by line on undisputed calls:

| | Needs | Why |
| --- | --- | --- |
| Cohen's kappa | at least 0.61 | Where "substantial" starts on the Landis and Koch scale. Published LLM judges land between 0.4 and 0.88 against people |
| Drift caught | at least 80% | Drift is normal, so the job is making it visible |
| Drift calls that were drift | at least 70% | Drift isn't always wrong. Crying wolf on good cleanup teaches people to ignore the pundit |
| Runs with no calls | at most 5% | A run with no calls is a gap in the record |

Why precision gets a line of its own: [drift isn't a sin](drift.md#drift-isnt-a-sin).
A judge tuned only to catch drift would call everything drift and score perfectly
on recall.

The kappa bands are a convention, not a law. Landis and Koch gave no evidence for
them. The better yardstick is how well two people agree on the same cases, which
needs a second person to label them. Until then, 0.61 stands.

Sources:
[Landis and Koch's bands](https://en.wikipedia.org/wiki/Cohen%27s_kappa),
[LLM judge agreement in healthcare](https://arxiv.org/pdf/2605.25273),
[judging the judge against human agreement](https://arxiv.org/html/2510.09738v1),
[agreement metrics for LLM judges](https://arxiv.org/html/2606.00093v1).
