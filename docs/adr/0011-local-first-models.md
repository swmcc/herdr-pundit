# 0011. Local models first: OpenAI-compatible API and `claude -p`

- **Status:** Accepted, amended by [0013](0013-claude-by-default.md): Claude is the default model for now
- **Date:** 2026-12-12

## Context

The pundit drafts often, and a session might produce dozens of drafts. Paying per
draft, or sending commit history to a third party, is a bad default for a toy you
leave running.

## Decision

Two backends in v0.1:

- **`openai`** for anything speaking the OpenAI chat API: Ollama, LM Studio,
  llama.cpp, vLLM, OpenRouter, Groq and OpenAI. The default config points at
  Ollama on localhost.
- **`claude-cli`**, which runs `claude -p` with no tools and no MCP servers, so it
  can only return text. It uses your existing subscription.

API keys come from environment variables named in the config, never from the file.

## Consequences

- It's free and private by default. Nothing leaves the machine until you approve a post.
- One protocol covers almost every model.
- Small local models are worse at structured output, which is why the score
  validation in [ADR 0006](0006-drift-score-counts-commits.md) and the rules in
  [ADR 0009](0009-reply-rules-in-code.md) exist.

## Alternatives considered

- **Each provider's native SDK.** It's more code for every provider and gains nothing here.
- **The Anthropic API directly.** It's possible later through the `openai` backend
  via a compatible gateway, or as its own backend if there's demand.
