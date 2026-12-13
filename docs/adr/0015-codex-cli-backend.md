# 0015. Add a `codex-cli` backend that can only return text

- **Status:** Accepted
- **Date:** 2026-12-13

## Context

The evals ([#34](https://github.com/swmcc/herdr-pundit/issues/34)) need a judge from
another model family, so a call that only Claude gets right can be told apart from
one any good model gets right. Codex is the obvious one, and a lot of people already
have it signed in. Like `claude -p` in [ADR 0011](0011-local-first-models.md), it
means no API key and no new bill.

Codex is a coding agent. Left to its defaults it would run shell commands and load
`AGENTS.md`, hooks and plugins. It would save the session too.

## Decision

A `codex-cli` backend that runs `codex exec` once per prompt. All it may do is
return text. It's run like this:

- In a new, empty temporary directory, removed afterwards.
- `-s read-only`, `--ephemeral`, `--ignore-rules` and `--ignore-user-config`, so no
  writes, no saved session, no rules and no MCP servers from your config.
- With the shell, hooks, plugins, apps, sub agents, image viewing, browsers and
  image generation switched off with `--disable`, web search off and `AGENTS.md`
  not loaded.
- The prompt goes on stdin. `codex exec` has no system prompt flag, so the system
  prompt comes first, marked as instructions, then the input. The tags around each
  end in a random tag made for that call, so a commit subject can't close the input
  and pass itself off as instructions. When the engine wants JSON it gets the same
  instruction `claude-cli` adds.
- The reply is read from the file `-o` writes, not stdout, which also carries
  progress and a token count.
- `-m` only when the config names a model. Otherwise Codex picks.

`models.codex` is built in with no model set. Nothing uses it by default
([ADR 0013](0013-claude-by-default.md) stands): a pundit uses it with `model = "codex"`.

## Consequences

- Commit subjects, file names and the brief go to OpenAI when a pundit uses it.
  Nothing else changes about what the pundit sees ([ADR 0007](0007-subjects-and-stat-only.md)).
- Each call takes a few seconds, a little slower than `claude -p`.
- codex refuses a `--disable` name it doesn't know. If a release renames one of
  those features, every call fails with that error until the list is updated.
  That's on purpose: it fails loudly rather than switching a tool back on.
- The flags were checked against codex-cli 0.150.1. Codex moves fast, so they need
  checking again when it changes.

## Alternatives considered

- **The OpenAI API through the `openai` backend.** It works today with a key, but
  that's a separate bill, and the point is to use the sign in people already have.
- **`--output-schema` for JSON.** It would hold Codex to a shape, but no other
  backend does that and the engine already validates every call.
