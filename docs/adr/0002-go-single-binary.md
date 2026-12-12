# 0002. Write it in Go, ship one binary

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

herdr plugins run a command. The pundit needs to install cleanly on macOS and
Linux, count emojis correctly, talk HTTP, read the system keychain and run git.
[Sightline](https://github.com/swmcc/herdr-sightline) and
[herdr-graph](https://github.com/swmcc/herdr-graph) already solved the install
story in Go.

## Decision

The pundit is a single Go binary. Releases ship prebuilt binaries for each
platform with checksums. The installer verifies the checksum and falls back to
`go build` if the download fails and Go is installed.

## Consequences

- No runtime to install, and no virtualenv or `node_modules` beside your project.
- Grapheme counting needs a library (`github.com/rivo/uniseg`), since Go's standard
  library counts runes, not what you see on screen.
- Interfaces make outlets and backends easy to add ([ADR 0010](0010-interfaces-with-shared-suites.md)).
- Contributors need Go. That's a smaller ask than most.

## Alternatives considered

- **Python.** Better LLM libraries, but packaging a CLI for other people's machines
  is still painful.
- **Elixir.** I'd enjoy it more. A BEAM release is a heavy thing to drop into a
  plugin directory.
- **Shell and `curl`.** Fine for a prototype. Emoji counting and OAuth in shell are not.
