# 0017. Keep one Thoughts client per machine

- **Status:** Accepted
- **Date:** 2027-01-01
- **Supersedes:** [0012](0012-thoughts-oauth-keychain.md)

## Context

ADR 0012 said the pundit registers as its own OAuth client and that you revoke it in
Thoughts' admin. The server does neither quite like that. It matches redirect URIs
exactly, port included, and the pundit listened on a random port. So every sign in
registered another `herdr-pundit` client and they piled up. And Thoughts has no
admin page for clients, so there's nowhere to revoke one
([#32](https://github.com/swmcc/herdr-pundit/issues/32)).

## Decision

- The pundit registers once per machine and site, as a public client called
  `herdr-pundit`. It remembers the client's ID and redirect address in its state
  directory and listens on the same port next time.
- Before it opens your browser it asks the site for the sign in page. Thoughts
  checks the client first and answers 400 if it's been deleted.
- It registers a new client only if there's none remembered, the site has forgotten
  it or the port is taken.
- The rest of 0012 stands. Tokens are kept in the macOS Keychain or the Secret
  Service on Linux, never in a file. Refresh tokens rotate, so refreshing happens
  under a file lock.

## Consequences

- One client per machine in Thoughts, so revoking one signs out that machine only.
- Revoking still means a Rails console until Thoughts has a page for it. That's work
  for the Thoughts repository.
- The client ID and port are in a plain file. They aren't secrets: a public client
  can do nothing until you sign in to Thoughts and press Allow.
- If another program has the port, or another pundit is signing in, a client is left
  behind for that sign in. Making the second pundit wait would hold up its popup for
  minutes.
- A sign in page left open from before can answer on the same port. Its state is wrong,
  so it's turned away and the pundit keeps waiting for the right one.
- Clients registered before this stay in Thoughts until you delete them.
- A Linux machine without a Secret Service still can't store tokens.

## Alternatives considered

- **A fixed port for everyone.** It's simpler, but two users on one machine or any
  other program on that port would break it, with no way round.
- **Get Thoughts to ignore the port on loopback addresses.** RFC 8252 says servers
  must, and it's the better fix. It changes Thoughts for every client, and the pundit
  would still need to remember its ID.
- **Keep the client in the keychain with the tokens.** Signing out deletes those, and
  the client would be lost with them.
