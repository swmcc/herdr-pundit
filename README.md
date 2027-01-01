# 🎙️ herdr-pundit

<p align="center">
  <img src="docs/hero.jpg" alt="Pundit: you set the brief, the pundit has opinions. A live commentary thread scoring a dark mode session, brief 1, drift 3" width="100%">
</p>

**A commentator for your coding sessions. You set the brief, your agents do the work and the pundit has opinions, mostly about drift.**

A [herdr](https://herdr.dev) plugin. Start a thread with what you're about to build,
pick a pundit, then get on with it. Whenever you ask, the pundit looks at what's
been committed since it last spoke, compares it with what you said you'd do, keeps
score and drafts a reply in character. You approve it, edit it or bin it. Approved replies go
to a Markdown file, to [Thoughts](https://github.com/swmcc/thoughts) or anywhere else someone
has written an outlet for.

> **Status: v0.1, experimental.** The whole loop works: brief, calls, score, draft,
> approve and post, to Markdown or Thoughts, from popups in herdr. What hasn't been
> measured yet is whether the calls are right. Until the eval set exists, treat a
> drift call as an opinion, not a verdict. That's the next milestone,
> [v0.1.x](#v01x--calibrate). Claude is the default model. Small local models work
> but are rough: sometimes they give no draft at all
> ([#61](https://github.com/swmcc/herdr-pundit/issues/61)). Opinions on the design
> are very welcome.

```
🌙 Adding dark mode to swm.cc tonight. Should take an hour.
├── 🎙️ Three commits in and not a single colour touched! The crowd is restless ⚽
├── 🙋 Checkpoint: theme toggle next. Ten minutes, tops.
├── 🎙️ Forty minutes on the toggle. Ten minutes, he said. TEN 🟥
└── 🎙️ A CSS variable! Scenes! The comeback is on 🏆
```

---

## Why

A thousand commits can each be correct while the project as a whole stops doing
what you set out to do. Every diff passes review and every test is green. Three
weeks later you've a new build pipeline, a plugin system and no dark mode.

That's drift. Reviews and tests look at one change at a time, so they can't see it.
Agents judge each step against the step before, so they walk straight into it.
Drift is a property of the path, not of any single step. You only see it by
looking back along the whole path.

A pundit thread is that path: your brief, your checkpoints and every reply, in
order. Each commit gets called against the brief: **for** it, **support**, or
**drift**. The thread keeps score.

```
BRIEF 1-3 DRIFT · 40'
```

Mostly it's for fun. Pick the sarcastic one and it's a heckler with a good memory.
Pick the serious one and it's a reviewer that keeps asking whether this is still the
brief. Either way you end up with a timestamped ledger of what you meant to do and
what actually happened, which is handy when you come to write about it.

It isn't a commit-to-social-media bot. Those summarise. The pundit judges the work
against the brief, in a voice you chose, in a thread you started. More on how in
[docs/drift.md](docs/drift.md).

## The premise: the drift gate

At [NIDC 2026](https://nidevconf.com/) I gave a talk called *Getting Shit Done in
Two Worlds*. The [companion write-up](https://swm.cc/writing/nidc-takeaway-recipes/)
and the [slides](https://swm.cc/talks/nidc-2026/) cover the model behind it:
**govern the undo, not the headcount.** Judge each change on two questions, how bad
it is if it's wrong and how hard it is to undo, and put the gate where the answer
says.

The talk ends by admitting where that model breaks:

> The 2×2 judges each change on its own. But a thousand perfectly undoable changes
> can add up to an architecture nobody on earth can undo. Every change was
> reversible. The mess isn't.
>
> So the 2×2 governs changes, not drift. Drift needs its own gate.

The pundit is a go at that gate. The talk's six controls work per change. This
one works on the path:

| | The 2×2 | The pundit |
| --- | --- | --- |
| Looks at | One change | The whole thread since the brief |
| Asks | How bad if wrong? How hard to undo? | Is this still what we meant to build? |
| Gate | Let it run … put a human in the way | A draft, a score and a human who reads them |
| Control type | Prevent, detect or correct | Detect |

In the talk, the drift gate was a senior engineer asking, on a schedule, "would we
build it this way today?" The pundit doesn't replace that person. It makes sure the
question gets asked while the work is happening, instead of three weeks later.

### The reading behind it

The talk, in the order it happened:

| | Piece | What it adds |
| --- | --- | --- |
| 1 | [Getting Shit Done in Two Worlds](https://swm.cc/notes/nidc-2026-getting-shit-done-in-two-worlds/) | The setup: a governed team of ten and a consultancy of one, both going all in on agents in the same year |
| 2 | [Counting What the Agents Wrote](https://swm.cc/notes/counting-what-the-machine-wrote/) | A quarter of a million lines in a year, 68% agent co-authored after midnight. Drift has plenty to work with |
| 3 | [The Grey](https://swm.cc/notes/the-grey/) | AI shrank the build. The waiting for humans around it didn't move |
| 4 | [The talk itself](https://swm.cc/talks/nidc-2026/) | Slides with speaker notes as captions |
| 5 | [Govern the Undo, Not the Headcount](https://swm.cc/writing/nidc-takeaway-recipes/) | The 2×2, six controls as recipes and where it breaks: drift. **This project starts from that last section** |
| 6 | [Writing a Talk Like Shipping Software](https://swm.cc/writing/writing-a-talk-like-shipping-software/) | How the talk was built |
| 7 | [Retiring Thrawn](https://swm.cc/writing/retiring-thrawn/) | Why the plan moved into a plain markdown file. A brief is the same idea, one line long |

And the essays the talk grew out of:

- [Your Architecture Is the Bottleneck, Not the Model](https://swm.cc/writing/your-architecture-is-the-bottleneck/)
- [Execution Stopped Being the Bottleneck](https://swm.cc/writing/execution-stopped-being-the-bottleneck/)
- [The Platform Ate My Roadmap](https://swm.cc/writing/the-platform-ate-my-roadmap/)

## What you get (v0.1)

- **A brief.** The root of every thread is your own words about what you're about
  to do.
- **A drift score.** Every commit is called for the brief, support or drift. The
  score is always against the brief, never just the latest checkpoint, so slow
  drift shows up.
- **A ledger.** Before judging, the pundit writes down what the commits actually
  did without looking at the brief. Those notes build into a record of what really
  happened.
- **Pundits.** Each one is a persona with its own voice, emojis and model. Three
  ship with the plugin and you can add your own.
- **Instructions on the side.** Tell the pundit what to focus on in a popup. Your
  agent never sees these and your prompt to the agent never goes through the
  pundit. Two separate channels.
- **Checkpoints.** Say what you're about to do next, on the record. The pundit
  holds you to it, and tells you if the checkpoint itself has wandered off the brief.
- **Changing your mind isn't drift.** Change the brief on the record and the score
  starts again.
- **Drafts, always.** Nothing is posted until you press a key.
- **Claude by default, local one line away.** The built-in pundits run on Claude
  haiku through `claude -p` and your subscription, because in real runs a local 8B
  model got calls wrong and made things up. Any OpenAI-compatible endpoint works
  too, so Ollama, LM Studio or llama.cpp keep everything on your machine. See
  [ADR 0013](docs/adr/0013-claude-by-default.md).
- **Outlets.** Markdown and Thoughts in v0.1. Each outlet is one small Go
  interface with a shared test suite, so adding Bluesky or anything else is one
  file and one test file.

## Install

```bash
herdr plugin install swmcc/herdr-pundit
```

Requires herdr 0.9.1 or later on macOS or Linux. The pundit is a single Go binary.
The install downloads the right one for your machine and checks it against the
release checksums. If that fails and Go is installed, it builds from source.

The built-in pundits use [Claude Code](https://claude.com/claude-code)'s `claude`
command, so it needs to be installed and signed in. To keep everything on your
machine instead, install [Ollama](https://ollama.com), pull a model and point the
pundits at it (see [Models](#models)):

```bash
ollama pull llama3.1:8b
```

## Quick start

1. In the Space you're working in, run **Pundit: start a thread**.

   ```
   ╭─ 🎙️ New thread · swm.cc ──────────────────────────────────╮
   │ Brief:                                                    │
   │ Adding dark mode to swm.cc tonight. Should take an hour.  │
   │                                                           │
   │ Pundit:   ▸ 🎙️ sport        haiku (claude)                 │
   │             😏 sarcastic    haiku (claude)                 │
   │             🧐 serious      haiku (claude)                 │
   │                                                           │
   │ Outlets:  [x] markdown   [x] thoughts                     │
   ╰───────────────────────────────────────────────────────────╯
   ```

   The brief is posted as the root of the thread, in your words.

   If you've written it down already, press Ctrl-G to start from the issue or pull
   request the branch is for. It uses GitHub's [`gh`](https://cli.github.com)
   command, so that needs to be installed and signed in. A linked issue comes
   first, or the one the branch is named after (`43-brief-from-pr`), then the pull
   request. Each press offers the next, and what you'd typed is the last. Edit it
   as you like: nothing's posted until you press Enter. It works the same in
   **Pundit: change the brief**.

   If the Space already has a live thread, the popup shows what the pundit has
   recorded instead: the brief and any new briefs, checkpoints and replies in
   order with their times and calls, the score, the ledger, how many drafts are
   waiting and which outlets each entry reached. `↑↓` scrolls it.

   ```
   🎙️ swm.cc · dark mode

   Score now: BRIEF 0-2 DRIFT · 25'
   Pundit: sport. Outlets: markdown and thoughts.
   No drafts waiting.

   On the record:
   20:00  Brief
     🌙 Adding dark mode to swm.cc tonight. Should take an hour.
     On markdown and thoughts.
   20:25  Reply  BRIEF 0-2 DRIFT · 25'
     🎙️ Three commits in and not a single colour touched! The crowd is restless ⚽
       drift    a41c9e2  add vite build pipeline
       support  e9f20aa  bump deps
       drift    7be03d1  refactor layout partials
     On markdown. Not on thoughts yet.

   [↑↓] scroll   [e] end it   [x] discard it all   [esc] close, changing nothing
   ```

   - `e` ends the thread. The record stays, in the pundit's store and on the
     outlets, and any waiting drafts go. Then `n` starts a new thread straight
     away, or Esc closes.
   - `x` throws it all away, after asking. `y` deletes the thread and its drafts
     from the pundit's store, as if it never started. Posts already sent stay
     where they are, because Thoughts can't unpost. If the thread has a Markdown
     file, `m` deletes that too. Only a file inside the Markdown root is ever
     deleted. Any other key backs out.
   - Esc closes and changes nothing.

2. Prompt your agent as normal and let it work.

3. When you want the pundit's view, run **Pundit: have your say**. Add an
   instruction if you like, or leave it blank.

   ```
   ╭─ 🎙️ swm.cc · dark mode ───────────────────────────────────╮
   │ Instruction (optional):                                   │
   │ Be brutal about the lack of tests.                        │
   │                                                           │
   │ Applies:  ▸ until I change it                             │
   │             this reply only                               │
   ╰───────────────────────────────────────────────────────────╯
   ```

4. The draft appears, with the score and the call for each new commit:

   ```
   BRIEF 0-2 DRIFT · 25'   new work: 9 files, +412 -96
   It counts commits, so one big commit or twenty small ones score differently.
     drift    a41c9e2  add vite build pipeline
     support  e9f20aa  bump deps
     drift    7be03d1  refactor layout partials

   🎙️ Three commits in and not a single colour touched! The crowd is restless ⚽

   [a] approve   [e] edit   [c] change a call   [r] try again   [s] skip
   ```

   Press `a` and it goes to every outlet the thread uses. `e` lets you rewrite
   the reply, and the rules below still apply to your edit. `c` picks a commit
   and `f`, `s` or `d` changes its call to for, support or drift. `r` throws the
   draft away and asks again, with the same one-off instruction if you gave one.
   The draft shows that instruction so you can see what it was asked for. `s` bins it, and the next draft covers the same
   commits. Esc stops the model while it's thinking.

   If an outlet fails, what reached the others is recorded and the popup offers
   to post again. Posting again only sends a post where it's missing, never
   twice. If Thoughts has signed you out, press `i` to sign in and it carries on.
   Anything still unsent goes out with your next post, or from **Pundit: drafts**.

   If the history was rewritten since the pundit last spoke (a rebase, say), it
   says so and offers to carry on from HEAD. The commits in between aren't called.

5. Before the next bit of work, run **Pundit: checkpoint** and say what you're
   about to do. It's posted as a reply in your words, marked 🙋. If the
   checkpoint doesn't serve the brief, the pundit says so and asks before it's
   posted.

6. If the plan really has changed, run **Pundit: change the brief**. The new brief
   is posted marked 🔄 and the score starts again. That's the difference between
   a decision and drift: you wrote it down first.

7. When you're done, run **Pundit: final whistle** for a verdict on the whole
   thread: what was meant, what happened and where they parted. It's written from
   the ledger, so it covers the replies you've approved and says if newer commits
   are left out. It's a draft like any other. It doesn't change the score or end
   the thread, so run **Pundit: end the thread** when you're finished.

To bind the actions to keys:

```toml
# ~/.config/herdr/config.toml
[[keys.command]]
key = "prefix+p"
type = "plugin_action"
command = "swmcc.pundit.say"
description = "pundit: have your say"
```

## Outside herdr

The same popups run in a terminal, for the git repository you're in:

```bash
go install github.com/swmcc/herdr-pundit/cmd/pundit@latest

pundit start        # then say, checkpoint, rebrief, drafts and whistle
pundit status       # the score and what's waiting
pundit end
```

If you use the herdr plugin too, they share threads and config, as long as the
Space's directory is the top of the repository. Start the thread in either one. Without it, threads are kept in
`~/.local/state/pundit` and config is in `~/.config/pundit` (or under
`XDG_STATE_HOME` and `XDG_CONFIG_HOME`). If you add the plugin later it starts with
its own, so end any live thread first.

To see the score each time you commit, save this as `post-commit` in the directory
`git rev-parse --git-path hooks` prints, and make it executable. It works as
`pre-push` too:

```sh
#!/bin/sh
pundit status --hook >&2 || true
```

```
🎙️ swm.cc · Adding dark mode to swm.cc tonight.
   BRIEF 0-2 DRIFT · 25'
   3 new commits the pundit hasn't called.
```

The hook only counts. It never asks a model, drafts or posts, and it's silent when
there's no thread. Keep the `|| true`: without it, git refuses to push whenever it
can't find `pundit`.

## Actions

| Action | What it does |
| --- | --- |
| **Pundit: start a thread** | Write the brief, pick a pundit and outlets, post the root. On a Space with a live thread, show what's recorded and end it or discard it |
| **Pundit: have your say** | Optional instruction, then draft a reply now |
| **Pundit: checkpoint** | Post what you're about to do next, in your words |
| **Pundit: change the brief** | Replace the brief on the record and restart the score |
| **Pundit: drafts** | Approve, edit, retry or skip waiting drafts |
| **Pundit: final whistle** | Draft a verdict on the whole thread from its ledger |
| **Pundit: end the thread** | Stop the thread for this Space |

In v0.1 a Space has at most one thread and a thread belongs to one Space.

## What the pundit sees

Each draft takes two steps.

**Describe.** The model sees only the subjects of new commits since the last reply
and the files each one changed, with line counts. Not the brief. It writes down what actually happened. Doing
this blind stops it reading the brief into the commits.

**Judge.** The model sees, and nothing else:

1. The pundit's persona prompt and its emojis
2. The brief and the latest checkpoint
3. Your standing instruction, plus a one-off if you gave one
4. The thread so far, with the ledger and the score
5. The description from the first step, the commit subjects and the files each one changed

It returns a call for each commit and the reply.

It never sees pane output, terminal scrollback, full diffs or your prompts to the
agent. Commit subjects and file names are already written for other people to read.
Your terminal isn't.

A merge is shown as the commits it brought in, not as the merge. A squash is shown
as the commits its body lists, when GitHub or `git merge --squash` wrote the list,
with hashes like `a41c9e2.1`. Otherwise it's one commit with the pull request's
title. Nothing else is taken from a body, with one catch: a description that opens
with bullets laid out exactly like GitHub's list is read as one
([ADR 0016](docs/adr/0016-unpack-merges-and-squashes.md)).

If there's nothing new, or the model decides there's nothing worth saying, there's
no draft. That's the pundit working properly.

## Pundits

A pundit is a TOML file. Three ship with the plugin. Put your own in the plugin's
config directory (`herdr plugin config-dir swmcc.pundit`) under `pundits/`. A file
there with the same name as a built-in replaces it.

```toml
# pundits/sport.toml
name   = "sport"
icon   = "🎙️"
emojis = ["⚽", "🏆", "🟥", "📣", "🔥"]
model  = "claude"    # a [models] entry from pundit.toml
prompt = """
You're a live sports commentator calling a coding session.
Commits are plays and the brief is the match plan.
Get excited about small wins. Treat drifting from the brief like a shock
substitution.
"""
```

| Built-in | Voice |
| --- | --- |
| 🎙️ `sport` | Live commentary. Everything is a match. |
| 😏 `sarcastic` | Has seen it all before, mostly from you. |
| 🧐 `serious` | A reviewer. Drift from the brief, risks and missing tests. |

Every reply starts with the pundit's icon, so readers can tell who's talking.

## Models

Models are named in `pundit.toml` and pundits refer to them by name. These three
are built in, and the built-in pundits use `claude`:

```toml
# pundit.toml
[models.claude]
backend = "claude-cli"                    # runs `claude -p`, uses your subscription
model   = "haiku"                         # or "sonnet", "opus" or a full model name

[models.codex]
backend = "codex-cli"                     # runs `codex exec`, uses your Codex sign in
                                          # no model: Codex's default, or set one

[models.local]
backend  = "openai"                       # any OpenAI-compatible API
base_url = "http://localhost:11434/v1"    # Ollama
model    = "llama3.1:8b"
```

Some local models, like gemma4, think before they answer and can use up the whole
reply doing it. Turn that off with `reasoning`. Leave it out for models that don't
think, because some servers refuse it:

```toml
[models.local]
backend   = "openai"
base_url  = "http://localhost:11434/v1"
model     = "gemma4:26b"
reasoning = "none"                        # or minimal, low, medium or high
```

To run a built-in pundit locally instead, copy it into your `pundits/` folder with
`model = "local"`, or redefine `[models.claude]` to point at something else. The
default will change back to local when the evals say a local model is good enough
([#34](https://github.com/swmcc/herdr-pundit/issues/34)).

| Backend | Covers |
| --- | --- |
| `openai` | Ollama, LM Studio, llama.cpp, vLLM, OpenRouter, Groq, OpenAI and anything else that speaks the OpenAI chat API |
| `claude-cli` | `claude -p`, with no tools and no MCP servers, so it can only write text |
| `codex-cli` | `codex exec`, read-only, ephemeral, with no shell, hooks, plugins or config, so it can only write text ([ADR 0015](docs/adr/0015-codex-cli-backend.md)) |

API keys come from environment variables named in the config, never from the file
itself.

## Drift

The short version, with the full reasoning in [docs/drift.md](docs/drift.md):

| Call | Meaning | Against "add dark mode" |
| --- | --- | --- |
| **for** | Moves the brief forward | `add theme toggle` |
| **support** | Needed housekeeping | `fix flaky test` |
| **drift** | Work the brief didn't ask for | `add vite build pipeline` |

- **The score is for and drift commits since the brief.** Support counts for
  neither, but it's shown in brackets whenever there is any: `BRIEF 1-3 DRIFT (4 support)`. It counts commits, not lines, because size doesn't say whether something
  is the point.
- **Always against the brief.** Checkpoints are where drift hides: each looks fine
  next to the last, and five later you're building auth. See
  [ADR 0004](docs/adr/0004-judge-against-the-brief.md).
- **Calls are checked in code.** Every new commit gets exactly one call. If the
  model gets that wrong twice there's no draft, and the pundit never guesses one
  ([ADR 0014](docs/adr/0014-no-draft-after-two-bad-answers.md)).
- **You can overrule it.** Change any call in the draft before approving.
- **It's a prompt to look, not a metric.** Split your commits to game it and the
  sarcastic pundit will notice.
- **It depends on how your agents commit.** One big commit and twenty small ones for
  the same work score very differently, so never compare scores between threads or
  agents. The draft says so under the score, and shows how many files and lines the
  new work changed beside it. The size is there to help you read the score. It
  doesn't change it.
- **Support is where drift could hide.** An unsure model can call drift support,
  and support counts for neither side. v0.1.x shows support in the score and makes
  every support call say which part of the brief it serves ([#35](https://github.com/swmcc/herdr-pundit/issues/35)) ([#36](https://github.com/swmcc/herdr-pundit/issues/36)).

It can't tell you the code works. It sees subjects and file names, not code. Tests
and review do that job. The pundit does the one they can't: noticing you've stopped
building what you meant to.

## The rules every reply follows

Small models ignore instructions, so these are enforced in code, not asked for in
the prompt:

- **It fits every outlet the thread uses.** Each outlet says how long a post can be
  and how it counts. Thoughts allows 140 code points, Bluesky 300 graphemes. A
  draft has to fit the strictest one.
- **Emojis count properly.** 🧑‍💻 is one emoji on screen but three code points to
  Thoughts. Counting is done the way each outlet does it.
- **At most two emojis**, plus the pundit's icon.
- **No wrapping quotes, no hashtags and no @-mentions.**
- **No lifted lines.** A reply can't share five or more words in a row with the
  pundit's own voice notes. Small models copy the persona's examples into a reply,
  facts and all, so a reply about a score change ends up announcing a build
  pipeline nobody wrote.
- **A reply that breaks a rule gets one retry.** If that breaks one too, there's no
  draft.

## Outlets

An outlet is somewhere replies go. v0.1 ships two:

| Outlet | Where | Limit |
| --- | --- | --- |
| `markdown` | One file per thread, `~/pundit/<space>/<date>-<slug>.md` by default | None |
| `thoughts` | A [Thoughts](https://github.com/swmcc/thoughts) site, through its MCP server | 140 code points |

Markdown files go somewhere else with `root` under `[outlets.markdown]` in
`pundit.toml`. A new thread starts with the outlets in `[defaults] outlets`, and
you can change them in the start popup.

### Thoughts

Point the pundit at your site in `pundit.toml`. Without a `url` the outlet isn't
offered.

```toml
# pundit.toml
[outlets.thoughts]
url = "https://thoughts.swm.cc"   # https, or http on localhost for a local site

[defaults]
outlets = ["markdown", "thoughts"]
```

The pundit signs in to Thoughts as its own OAuth client, the same way Claude Code
does. The first time it posts, Thoughts says you're signed out and the popup
offers to sign in: press `i`, it opens your browser, you sign in and press Allow. After
that, posts are marked as written by an agent and show `herdr-pundit` as the
client.

Here's what happens, following what the Thoughts server really does:

- The pundit reads the site's OAuth metadata and listens on `127.0.0.1`. The first
  time it picks a random port and registers a public client called `herdr-pundit` for
  that exact address, because Thoughts matches redirect addresses port and all.
- It remembers the client and the port in its state directory, so each machine has one
  client. It only registers another if that one or its file is gone, or something
  else is using the port. See [ADR 0017](docs/adr/0017-one-thoughts-client-per-machine.md).
- Your browser opens the authorisation page, with PKCE. You sign in to Thoughts'
  admin if you need to and press Allow. The answer comes back to the pundit and it
  swaps the code for tokens. Thoughts has no scopes: a token can post and reply.
- Posts go through the MCP server at `/mcp`, with the `create_thought` and
  `reply_to_thought` tools.

Tokens are kept in the macOS Keychain or the Secret Service on Linux, never in a
file. An access token lasts an hour. Refresh tokens rotate and each one works once,
so refreshing is done under a lock. Two pundits refreshing at once would otherwise
lock you out.

If Thoughts turns the pundit down (you deleted its client or the refresh token
expired after 90 days), posting fails with a clear "signed out" error and the
popup offers to sign in again. Thoughts has no admin page for clients yet, so
deleting them means a Rails console, and this signs out every machine:
`Oauth::Client.where(client_name: "herdr-pundit").destroy_all`.

### Writing an outlet

Bluesky, Mastodon, Slack, a webhook: if it can take a post and a reply, it can be an
outlet. An outlet implements one interface:

```go
type Outlet interface {
	// Name is the key used in config, like "markdown" or "bluesky".
	Name() string

	// Limits says how long a post can be and how to count it.
	Limits() engine.Limits

	// Post publishes a root post and returns a reference to it.
	Post(ctx context.Context, p Post) (Ref, error)

	// Reply publishes p as a reply to parent and returns a reference to it.
	Reply(ctx context.Context, parent Ref, p Post) (Ref, error)
}
```

`Ref` is an opaque string the outlet owns, like `thoughts:Qgra5yV0CQHw` or
`markdown:/home/you/pundit/swm.cc/2026-12-12-dark-mode.md#4`. The pundit stores it and
hands it back. It never looks inside.

Then it runs the shared outlet tests:

```go
func TestBluesky(t *testing.T) {
	outlettest.Run(t, func(t *testing.T) outlettest.Fixture {
		srv := blueskyfake.New(t) // an httptest server, never the real network
		return outlettest.Fixture{
			Open:   func() outlet.Outlet { return bluesky.New(srv.URL, srv.Credentials()) },
			Parent: srv.Parent, // what the fake filed a post under
			Sent:   srv.Sent,   // how many posts reached the fake
			Fail:   srv.Fail,   // make every later request fail
		}
	})
}
```

The suite builds a fresh fixture for every check. `Parent`, `Sent` and `Fail` let it
see the far end, so it can tell where a post really landed and whether anything was
sent at all.

`outlettest.Run` checks every outlet behaves the same way: a reply lands under the
right parent, refs survive a round trip, posts at the limit go through, posts over
it are refused before anything is sent, emoji are counted the outlet's way, a
cancelled context stops the request and errors from the far end come back as errors
rather than being swallowed. Pass those and the outlet works with everything else.
See [CONTRIBUTING.md](CONTRIBUTING.md).

Backends work the same way, with `backendtest.Run`.

## How it's built

Go, for the same reasons as [Sightline](https://github.com/swmcc/herdr-sightline)
and [herdr-graph](https://github.com/swmcc/herdr-graph): one binary that installs
cleanly as a herdr plugin, proper Unicode handling for counting emojis and an
interface type that makes outlets and backends easy to add.

```
cmd/pundit/            the binary herdr calls
internal/engine/       briefs, threads, prompts and the reply rules. Pure: no I/O.
internal/outlet/       the Outlet interface and outlettest
internal/outlet/markdown/
internal/outlet/thoughts/
internal/backend/      the Backend interface and backendtest
internal/backend/openai/
internal/backend/claudecli/
internal/backend/codexcli/
internal/config/       pundit.toml, pundits and the built-ins
internal/github/       briefs to start from, through the gh command
internal/herdr/        what herdr passes actions and popups: the Space and directories
internal/ui/           the popups, thin over internal/app
internal/gitlog/       commits and diff stats since a ref
internal/store/        thread state on disk
internal/app/          the glue: draft, approve, post
```

Why it's built this way is recorded in [docs/adr](docs/adr/).

**The engine knows nothing about herdr, git, models or outlets.** It takes plain
values in and gives plain values out. A test fails the build if `internal/engine`
imports any of the other packages. That keeps the interesting logic easy to test
and lets the pundit move if herdr ever stops being where you work.

## Testing

The goal is tests you can trust without reading them twice, and no repetition
between them.

- **One shared suite per interface.** `outlettest` and `backendtest` are written
  once and run against every implementation. An outlet doesn't write its own
  versions of the same checks.
- **Table driven.** One table per behaviour, one row per case, with a name that
  says what the row proves.
- **Fixtures, not inline strings.** Real commit logs, diff stats and threads live in
  `testdata/`. Prompts the engine builds are checked against golden files, updated
  with `go test ./... -update`, and every change to one shows up in review.
- **Fuzzed where it matters.** The reply rules are fuzzed with Go's native fuzzing:
  whatever the model returns, an approved draft never breaks an outlet's limit,
  however the emojis are built.
- **No network, no clock, no herdr.** HTTP is `httptest`. Time comes from an
  injected clock. herdr and git are behind interfaces with in-memory fakes. Tests
  run offline and in any order.
- **Fast and race free.** `go test -race ./...` on every push and every pull
  request.
- **The engine boundary is a test**, not a convention.

`make check` runs the tests, `go vet`, `staticcheck` and `govulncheck`. It must pass
before every push.

## Safety

- **Nothing posts without a keypress** in v0.1. There is no automatic mode yet.
- **The pundit sees commit subjects and file names, not code or terminal output.**
  Don't put secrets in commit messages.
- **A thread is opt-in per Space.** Spaces without a thread are never read.
- **Local models keep everything on your machine** until you approve a post. The
  default Claude model sends the commit subjects, file names and your brief to
  Anthropic through `claude -p`, just as your coding agent already does. A pundit
  on `codex` sends the same to OpenAI through `codex exec`.
- **Model output is untrusted.** Every draft goes through the reply rules before you
  see it, and only plain text reaches an outlet.
- **Tokens live in the system keychain.** Delete the `herdr-pundit` client in
  Thoughts and the pundit is signed out.

## What it doesn't do

- **Read your code.** It sees `diff --stat`, not the diff. That's deliberate.
- **Post on its own.** Not in v0.1.
- **Delete posts.** Outlets publish, they don't take things back. Use the site.
- **Replace code review or tests.** It can tell you you've drifted, not that the
  code works.

## Roadmap

### v0.1 · Kick-off

The smallest pundit worth using: one Space, one thread, manual, drafts.

- [x] Prove what herdr passes to a `workspace` action (Space id, cwd) and whether popups can return a value ([docs/herdr.md](docs/herdr.md))
- [x] Project skeleton, manifest, Makefile and CI
- [x] The engine boundary test
- [x] Engine: threads, briefs, checkpoints and changing the brief
- [x] Engine: drift calls, validation and the score
- [x] Engine: the describe and judge prompts, with golden files
- [x] Engine: the ledger
- [x] Engine: the reply rules, fuzzed
- [x] `gitlog`: commits and diff stats since the last reply
- [x] `Backend` interface and `backendtest`
- [x] `openai` backend
- [x] `claude-cli` backend
- [x] `Outlet` interface and `outlettest`
- [x] `markdown` outlet
- [x] `thoughts` outlet, with OAuth sign-in, keychain and locked refresh
- [x] Built-in pundits: sport, sarcastic and serious
- [x] Thread state and drafts on disk, keyed by the Space's directory
- [x] Popups: start, have your say, checkpoint, change the brief and drafts
- [x] Start on a Space with a live thread shows what's recorded, and ends or discards it ([#51](https://github.com/swmcc/herdr-pundit/issues/51))
- [x] CONTRIBUTING.md, with a worked example of adding an outlet ([#19](https://github.com/swmcc/herdr-pundit/issues/19))
- [x] Release binaries and checksums ([#20](https://github.com/swmcc/herdr-pundit/issues/20))
- [x] Release v0.1 ([#21](https://github.com/swmcc/herdr-pundit/issues/21))

### v0.1.x · Calibrate

Find out whether the judge is right before it does anything on its own. Everything
in v0.1 tests the form of a reply. Nothing yet tests whether a call is correct.

- [ ] An eval set: labelled commits, an agreement score and `make eval`, run
  against a local model and Claude ([#34](https://github.com/swmcc/herdr-pundit/issues/34)). See [docs/evals.md](docs/evals.md)
- [x] Show support in the score, so it can't hide drift ([#35](https://github.com/swmcc/herdr-pundit/issues/35))
- [x] A `codex-cli` backend, so Codex can judge and be evaluated ([#63](https://github.com/swmcc/herdr-pundit/issues/63))
- [ ] A support call names the part of the brief it serves ([#36](https://github.com/swmcc/herdr-pundit/issues/36))
- [x] Merge and squash commits: call the commits inside, not the merge ([#37](https://github.com/swmcc/herdr-pundit/issues/37))
- [x] **Pundit: final whistle**, a verdict on the brief from the whole ledger ([#38](https://github.com/swmcc/herdr-pundit/issues/38))
- [ ] ADR: let the pundit read commit bodies, measured with the evals first ([#39](https://github.com/swmcc/herdr-pundit/issues/39))
- [x] Say plainly that the score depends on how agents commit ([#40](https://github.com/swmcc/herdr-pundit/issues/40))
- [x] Small local models drop the commit hash from their calls ([#61](https://github.com/swmcc/herdr-pundit/issues/61))
- [ ] Thoughts: one OAuth client per machine, and a way to revoke it ([#32](https://github.com/swmcc/herdr-pundit/issues/32))

No new outlets until the eval set exists.

### v0.2 · Live commentary

- [ ] Prove `pane.agent_status_changed` can trigger a plugin `[[events]]` command
- [ ] Auto mode: a draft each time an agent in the Space finishes, with a rate
  limit. Only once the evals say the default model agrees with people often enough ([#41](https://github.com/swmcc/herdr-pundit/issues/41))
- [x] The pundit outside herdr: a `pundit` CLI and a git hook ([#42](https://github.com/swmcc/herdr-pundit/issues/42))
- [x] Take the brief from the pull request or issue ([#43](https://github.com/swmcc/herdr-pundit/issues/43))
- [ ] One thread across several Spaces, with a branch per Space
- [ ] A pundit per Space, so a thread can have a commentary team
- [ ] A drift score per Space when one brief spans several agents
- [ ] Show the pundit beside the Space in the sidebar

### v0.3 · More voices

- [ ] **Pundit: comment on this**, for selected text, always as a draft
- [ ] More built-in pundits
- [ ] Invariants: short rules in the brief, like "no new dependencies", checked
  against the diff stat
- [ ] Read the `Quadrant:` and `Gate:` trailers from the NIDC talk's control 5, and
  call drift louder in the hard-to-undo corners
- [ ] 🙋 Help wanted, once the evals exist: a Bluesky outlet
- [ ] 🙋 Help wanted, once the evals exist: a Mastodon outlet

## Contributing

Ideas and issues are welcome, especially new pundits and new outlets. Everything
starts with an issue. See [CONTRIBUTING.md](CONTRIBUTING.md).
