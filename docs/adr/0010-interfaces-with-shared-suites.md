# 0010. Outlets and backends are interfaces with shared test suites

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

The pundit should post to places I'll never use, and talk to models I've never
heard of. That only happens if adding one is small and safe for someone who isn't
me.

## Decision

`Outlet` and `Backend` are small Go interfaces. Each has a shared conformance
suite, `outlettest.Run` and `backendtest.Run`, that every implementation must pass
against a fake server. An implementation doesn't write its own versions of those
checks.

## Consequences

- A new outlet is one file, one fake and one test that calls `outlettest.Run`.
- Behaviour is the same everywhere: refs round-trip, limits are refused before
  sending, cancellation works and errors aren't swallowed.
- The suites have to be good, because everything trusts them. They're reviewed like
  production code.

## Alternatives considered

- **Each outlet tests itself.** You get a dozen slightly different ideas of correct.
- **Plugins as separate processes.** It's flexible, and it's far too much for v0.1.
