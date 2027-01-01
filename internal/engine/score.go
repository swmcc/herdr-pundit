package engine

import (
	"fmt"
	"strings"
	"time"
)

// minHashLen is the shortest hash the model may echo back, as git allows.
const minHashLen = 4

// CallError says everything that was wrong with the model's calls, in words the
// app can hand back to the model on its one retry.
type CallError struct {
	Problems []string
}

func (e *CallError) Error() string {
	return "the calls are wrong: " + strings.Join(e.Problems, "; ")
}

// ValidateCalls checks the model's calls against the batch. Every commit must get
// exactly one call of for, support or drift, and no call may name a commit outside
// the batch. The model may echo a hash longer or shorter than ours, so hashes match
// by prefix either way, but a prefix that matches more than one commit is rejected.
// A call with no hash is accepted only when there's no doubt which commit it means,
// see findCommit.
// The result is in batch order. On failure the error is a *CallError listing every
// problem, not just the first. See docs/adr/0006-drift-score-counts-commits.md.
func ValidateCalls(b Batch, raw []RawCall) ([]CommitCall, error) {
	var problems []string
	got := make([]Call, len(b.Commits))
	seen := make([]bool, len(b.Commits))

	for _, r := range raw {
		i, problem := findCommit(b.Commits, r, len(raw) == 1)
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		hash := b.Commits[i].Hash
		if seen[i] {
			problems = append(problems, fmt.Sprintf("commit %s has more than one call", hash))
			continue
		}
		seen[i] = true
		c := Call(strings.ToLower(strings.TrimSpace(r.Call)))
		if !c.Valid() {
			problems = append(problems, fmt.Sprintf("commit %s has the call %q, which isn't for, support or drift", hash, r.Call))
			continue
		}
		got[i] = c
	}
	for i, c := range b.Commits {
		if !seen[i] {
			problems = append(problems, fmt.Sprintf("commit %s has no call", c.Hash))
		}
	}
	if len(problems) > 0 {
		return nil, &CallError{Problems: problems}
	}

	calls := make([]CommitCall, len(b.Commits))
	for i, c := range b.Commits {
		calls[i] = CommitCall{Commit: c, Call: got[i]}
	}
	return calls, nil
}

// OverrideCall changes the call on one commit, when you disagree with the pundit in
// the draft. It returns a new slice and leaves calls alone.
func OverrideCall(calls []CommitCall, hash string, c Call) ([]CommitCall, error) {
	if !c.Valid() {
		return nil, fmt.Errorf("overriding %s: %q isn't for, support or drift", hash, c)
	}
	commits := make([]Commit, len(calls))
	for i, cc := range calls {
		commits[i] = cc.Commit
	}
	i, problem := matchCommit(commits, hash)
	if problem != "" {
		return nil, fmt.Errorf("overriding %s: %s", hash, problem)
	}
	out := append([]CommitCall(nil), calls...)
	out[i].Call = c
	return out, nil
}

// findCommit finds the one commit a call is on. Small models sometimes leave the
// hash out. That's fine when it's the only call on the only commit, or when the
// call repeats a subject that exactly one commit has. Anything else is a problem:
// the commit is never guessed, and a wrong hash is never put right from the subject.
func findCommit(commits []Commit, r RawCall, only bool) (int, string) {
	if strings.TrimSpace(r.Commit) != "" {
		return matchCommit(commits, r.Commit)
	}
	if only && len(commits) == 1 {
		return 0, ""
	}
	found := -1
	if subject := promptOneLine(r.Subject); subject != "" {
		for i, c := range commits {
			if promptOneLine(c.Subject) != subject {
				continue
			}
			if found >= 0 {
				found = -1
				break
			}
			found = i
		}
	}
	if found < 0 {
		return -1, `a call has no commit hash, copy it from the list of new commits into "commit"`
	}
	return found, ""
}

// matchCommit finds the one commit a hash names. An exact match wins, otherwise the
// hash and ours may be a prefix of each other. It returns a problem in plain words
// if there's no single match.
func matchCommit(commits []Commit, hash string) (int, string) {
	h := strings.ToLower(strings.TrimSpace(hash))
	if h == "" {
		return -1, "a call has no commit hash"
	}
	if len(h) < minHashLen {
		return -1, fmt.Sprintf("commit %q is too short to tell which commit it is, use at least %d characters", hash, minHashLen)
	}
	var matches []int
	for i, c := range commits {
		ours := strings.ToLower(c.Hash)
		if ours == h {
			return i, ""
		}
		if ours != "" && (strings.HasPrefix(ours, h) || strings.HasPrefix(h, ours)) {
			matches = append(matches, i)
		}
	}
	switch len(matches) {
	case 0:
		return -1, fmt.Sprintf("commit %q isn't one of the new commits", hash)
	case 1:
		return matches[0], ""
	}
	names := make([]string, len(matches))
	for j, m := range matches {
		names[j] = commits[m].Hash
	}
	return -1, fmt.Sprintf("commit %q could be any of %s, use the full hash", hash, strings.Join(names, ", "))
}

// Score is the thread's running score since the current brief. BRIEF counts for
// calls and DRIFT counts drift calls. Support counts for neither, but it's kept so
// you can see it was counted.
type Score struct {
	For     int
	Support int
	Drift   int
	// Since is when the current brief was written.
	Since time.Time
}

// Score counts the calls in the replies since the current brief. Checkpoints don't
// touch it and a rebrief restarts it.
func (t Thread) Score() Score {
	s := Score{Since: t.CurrentBrief().At}
	for _, e := range t.sinceBrief() {
		if e.Kind != KindReply {
			continue
		}
		for _, c := range e.Calls {
			switch c.Call {
			case CallFor:
				s.For++
			case CallSupport:
				s.Support++
			case CallDrift:
				s.Drift++
			}
		}
	}
	return s
}

// Line renders the score as it's shown, BRIEF 1-3 DRIFT (4 support) · 40', where
// the minutes are whole minutes since the brief. Support counts for neither side,
// so it's where an unsure model can hide drift. It's shown whenever there is any,
// so nobody can miss it. With no brief time it leaves the minutes off.
func (s Score) Line(now time.Time) string {
	line := fmt.Sprintf("BRIEF %d-%d DRIFT", s.For, s.Drift)
	if s.Support > 0 {
		line += fmt.Sprintf(" (%d support)", s.Support)
	}
	if s.Since.IsZero() {
		return line
	}
	mins := int(now.Sub(s.Since) / time.Minute)
	if mins < 0 {
		mins = 0
	}
	return fmt.Sprintf("%s · %d'", line, mins)
}
