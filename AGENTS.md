# AGENTS.md

The full guide for working on this repo lives in [`.claude/AGENTS.md`](.claude/AGENTS.md).
Read it before you change anything. It's kept there so every tool shares one copy.

If you read nothing else, these rules always apply:

- The engine (`internal/engine`) is pure. It never imports another `internal/` package,
  touches the network, the disk or the clock. A test enforces it.
- Model output is untrusted. It goes through the reply rules and call validation before
  anyone sees it. Nothing posts without a keypress.
- The pundit sees commit subjects and `git diff --stat`. Never diffs, never pane output.
- Write in British English. No Oxford commas and no em dashes, in code comments, docs, commits and issues.
- Commit messages start with an emoji. Never add AI attribution or `Co-Authored-By` lines.
- Run `make check` before every push. If it fails, fix it before pushing.
