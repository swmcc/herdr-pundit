@AGENTS.md

## Claude Code specifics

- The issue workflow is in `.claude/workflows/work-issue.md` and releases in
  `.claude/workflows/release.md`.
- Use the `go-reviewer` agent before opening a PR with Go changes.
- Hooks run `gofmt` after Go edits and the prose check after Markdown edits. If the
  prose check complains, fix the wording rather than ignoring it.
