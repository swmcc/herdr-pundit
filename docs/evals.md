# Evals

> **Status: planned** ([#34](https://github.com/swmcc/herdr-pundit/issues/34)). No
> numbers yet. This page says what will be measured and how, so the results can't be
> argued into shape afterwards.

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
- a batch of commits with subjects and a diff stat, real where possible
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

## What gets measured

`make eval MODEL=<name>` runs every case through the real describe and judge prompts
against a configured model and reports:

- agreement with the labels, overall and per call
- a confusion matrix, especially **support where a person said drift**
- agreement per kind
- how often the output failed to parse, before and after the one retry

It runs against llama3.1:8b and Claude, and the results go here, dated, with the
model and prompt version.

## What it decides

- Whether a local 8B model is good enough to be the default, or Claude should be.
- Whether support needs to name the part of the brief it serves ([#36](https://github.com/swmcc/herdr-pundit/issues/36)).
- Whether commit bodies help enough to add them ([#39](https://github.com/swmcc/herdr-pundit/issues/39)).
- Whether auto mode can start ([#41](https://github.com/swmcc/herdr-pundit/issues/41)).

The bar for auto mode is set before the first run, not after.
