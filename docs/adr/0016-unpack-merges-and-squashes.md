# 0016. Unpack merges and squashes, and take only subjects from a squash's body

- **Status:** Accepted
- **Date:** 2026-12-31

## Context

The score counts commits ([0006](0006-drift-score-counts-commits.md)), and gitlog
followed first parents only. So a merged branch was one commit called "Merge pull
request #12 from ...", however much work was in it. A squash is worse: the original
commits aren't in the history at all. Their subjects are often still there, but in
the squash's body, and [0007](0007-subjects-and-stat-only.md) says the pundit sees
subjects and `git diff --stat` only.

## Decision

- A merge is replaced by the commits it brought in. Merges are never called.
- A squash is replaced by the commits its body lists, if a tool wrote the list.
  Otherwise it's called by its own subject, which is the pull request's title.
- gitlog reads bodies on your machine to find that list. Only the subjects leave
  it. The rest of the body is dropped there and never reaches a prompt, the store
  or an outlet.
- Two formats count as a list, and nothing else does:
  - **git's**, from `git merge --squash`: "Squashed commit of the following:" and
    then `git log` output.
  - **GitHub's**, on a subject ending in `(#12)`: the body starts with the list,
    it has at least two commits, and each is on its own line after `* ` with a blank
    line either side.
- A commit out of a squash gets the squash's hash and its place in the list, like
  `a41c9e2.1`, because it has no hash in this history and every call needs one.

What the pundit sees is still meant to be commit subjects and the stat, as in 0007.
The first consequence below is where that can slip.

## Consequences

- GitHub's list is only Markdown. A pull request description that opens with `* `
  bullets, each with a blank line between, looks exactly like one, and so does a lone
  bullet with blank lines round it in a commit's body. Those lines would be read as
  subjects. It's rare, and it's text already written for other people, but it isn't
  impossible.
- Squashes made another way (GitLab, an interactive rebase or an edited title with
  no number) are called by their own subject.
- Merging `main` into the branch you're working on brings in everyone else's
  commits, and they're called against your brief too. Before, that was one commit.
  There's no limit on how many, so a big one may be more than a small model can call.
- Squash a branch, merge `main` back into it and carry on, and the same work is
  called twice: as the original commits and as the ones the squash lists.
- A fix made in the merge itself, like a conflict, isn't shown to the judge, because the
  files it sees are listed by commit and a merge isn't one of them.
- Git only knows what a whole squash changed. A batch with one in it gets the files of
  the batch, not of each commit.
- Merge, squash and rebase workflows score the same work the same way, when the
  squash lists its commits.

## Alternatives considered

- **Pass the whole body to the model.** That's [#39](https://github.com/swmcc/herdr-pundit/issues/39),
  and it waits for the evals.
- **Ask GitHub for the pull request's commits.** It's exact, but it needs the
  network, a token and GitHub.
- **Take every bullet in the body.** Descriptions are full of bullets, and they're
  prose.
- **Skip merges of `main`.** Git doesn't record which branch was which, so it would
  be a guess from the subject. Worth another look if it bites.
