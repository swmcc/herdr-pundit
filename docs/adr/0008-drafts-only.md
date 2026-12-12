# 0008. Nothing posts without a keypress

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

The pundit writes in public, in your name or next to it, using a model that
sometimes says strange things. A bad post is cheap to make and hard to take back.

## Decision

In v0.1 every reply is a draft. It's posted only when you press `a`. There is no
automatic mode. The draft shows the reply, the score and the call for each commit,
and you can approve, edit, retry or skip it.

## Consequences

- No surprises in public.
- It's less of a live commentary. Auto mode is on the v0.2 roadmap, with a rate
  limit, and will need its own ADR.

## Alternatives considered

- **Auto-post with an undo window.** Outlets don't take things back reliably, and
  the window would always be the wrong length.
