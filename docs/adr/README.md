# Architecture decision records

Each record says what was decided, why and what it costs. Records are numbered and
never rewritten: a decision that changes gets a new record that supersedes the old
one.

| # | Decision | Status |
| --- | --- | --- |
| [0001](0001-record-architecture-decisions.md) | Record architecture decisions | Accepted |
| [0002](0002-go-single-binary.md) | Write it in Go, ship one binary | Accepted |
| [0003](0003-pure-engine.md) | The engine is pure, and a test enforces it | Accepted |
| [0004](0004-judge-against-the-brief.md) | Judge every commit against the brief, not the last checkpoint | Accepted |
| [0005](0005-describe-before-judging.md) | Describe what happened before judging it | Accepted |
| [0006](0006-drift-score-counts-commits.md) | The drift score counts commits | Amended by 0014 |
| [0007](0007-subjects-and-stat-only.md) | The pundit sees commit subjects and `diff --stat` only | Accepted |
| [0008](0008-drafts-only.md) | Nothing posts without a keypress | Accepted |
| [0009](0009-reply-rules-in-code.md) | Reply rules are enforced in code, not in the prompt | Accepted |
| [0010](0010-interfaces-with-shared-suites.md) | Outlets and backends are interfaces with shared test suites | Accepted |
| [0011](0011-local-first-models.md) | Local models first: OpenAI-compatible API and `claude -p` | Amended by 0013 |
| [0012](0012-thoughts-oauth-keychain.md) | Thoughts signs in with OAuth and keeps tokens in the keychain | Superseded by 0017 |
| [0013](0013-claude-by-default.md) | Claude by default, until the evals say otherwise | Accepted |
| [0014](0014-no-draft-after-two-bad-answers.md) | Make no draft after two bad answers | Accepted |
| [0015](0015-codex-cli-backend.md) | Add a `codex-cli` backend that can only return text | Accepted |
| [0016](0016-unpack-merges-and-squashes.md) | Unpack merges and squashes, and take only subjects from a squash's body | Accepted |
| [0017](0017-one-thoughts-client-per-machine.md) | Keep one Thoughts client per machine | Accepted |

To add one, copy [template.md](template.md), take the next number and open a pull
request. The discussion happens on the pull request.
