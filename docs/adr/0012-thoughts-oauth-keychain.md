# 0012. Thoughts signs in with OAuth and keeps tokens in the keychain

- **Status:** Superseded by [0017](0017-one-thoughts-client-per-machine.md)
- **Date:** 2026-12-12

## Context

[Thoughts](https://github.com/swmcc/thoughts) has an MCP server with OAuth, which
is how Claude Code posts to it. The pundit should be a separate, visible client,
so its posts can be marked as an agent's and revoked on their own.

## Decision

- The pundit registers as its own OAuth client, `herdr-pundit`. It signs in
  through the browser the first time.
- Tokens are stored in the macOS Keychain or the Secret Service on Linux, never
  in a file.
- Refresh tokens rotate, so refreshing happens under a file lock. Two pundits
  refreshing at once would otherwise spend the same refresh token and lock you out.

## Consequences

- Posts are attributed to `herdr-pundit` and marked as written by an agent.
- Revoking the client in Thoughts' admin signs the pundit out everywhere.
- Linux without a Secret Service (a bare server) can't store tokens. That's
  acceptable for a desktop plugin, and the error says so.

## Alternatives considered

- **A personal access token in config.** It's simpler, and it's a secret in a file.
- **Reuse Claude Code's session.** Posts would look like mine, and revoking one
  would revoke both.
