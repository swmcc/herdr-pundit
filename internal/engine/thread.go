package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrThreadEnded is returned when something is added to a thread that has ended.
	ErrThreadEnded = errors.New("the thread has ended")
	// ErrEmptyText is returned when an entry has nothing to say.
	ErrEmptyText = errors.New("the entry has no text")
	// ErrNoBrief is returned when a thread has no brief to hang an entry off.
	ErrNoBrief = errors.New("the thread has no brief")
)

// NewThread starts a thread with the brief as its root. Head is the commit the
// Space had reached when the brief was written, and the first batch starts there.
// An empty head means the repo had no commits yet.
func NewThread(id, repo, space, pundit string, outlets []string, brief, head string, at time.Time) Thread {
	return Thread{
		ID:      id,
		Repo:    repo,
		Space:   space,
		Pundit:  pundit,
		Outlets: append([]string(nil), outlets...),
		Entries: []Entry{{Kind: KindBrief, Text: brief, Head: head, At: at}},
	}
}

// Checkpoint adds what you're about to do next, in your words. It never changes
// what counts as the brief: every commit is still called against the brief. See
// docs/adr/0004-judge-against-the-brief.md.
func (t *Thread) Checkpoint(text, head string, at time.Time) (Entry, error) {
	return t.add(Entry{Kind: KindCheckpoint, Text: text, Head: head, At: at})
}

// Rebrief replaces the brief on the record. The old brief stays in the thread and
// the score starts again from here.
func (t *Thread) Rebrief(text, head string, at time.Time) (Entry, error) {
	return t.add(Entry{Kind: KindRebrief, Text: text, Head: head, At: at})
}

// AddReply adds one of the pundit's replies or its final whistle, once you've
// approved it.
func (t *Thread) AddReply(e Entry) error {
	switch {
	case e.Kind != KindReply && e.Kind != KindWhistle:
		return fmt.Errorf("adding a reply: the entry is a %s, not a reply", e.Kind)
	case e.Kind == KindWhistle && len(e.Calls) > 0:
		return errors.New("adding a final whistle: it can't call commits")
	}
	e.Calls = append([]CommitCall(nil), e.Calls...)
	_, err := t.add(e)
	return err
}

func (t *Thread) add(e Entry) (Entry, error) {
	if t.Ended {
		return Entry{}, fmt.Errorf("adding a %s: %w", e.Kind, ErrThreadEnded)
	}
	if t.briefIndex() < 0 {
		return Entry{}, fmt.Errorf("adding a %s: %w", e.Kind, ErrNoBrief)
	}
	if strings.TrimSpace(e.Text) == "" {
		return Entry{}, fmt.Errorf("adding a %s: %w", e.Kind, ErrEmptyText)
	}
	t.Entries = append(t.Entries, e)
	return e, nil
}

// End ends the thread. Nothing more can be added to it. Ending twice is fine.
func (t *Thread) End() { t.Ended = true }

// CurrentBrief is the brief every commit is called against: the latest brief or
// rebrief. Checkpoints never change it. A thread with no brief returns a zero Entry.
func (t Thread) CurrentBrief() Entry {
	i := t.briefIndex()
	if i < 0 {
		return Entry{}
	}
	return t.Entries[i]
}

// LatestCheckpoint is the newest checkpoint since the current brief. It's context
// for the pundit, never the standard. A rebrief clears it.
func (t Thread) LatestCheckpoint() (Entry, bool) {
	brief := t.briefIndex()
	for i := len(t.Entries) - 1; i > brief; i-- {
		if t.Entries[i].Kind == KindCheckpoint {
			return t.Entries[i], true
		}
	}
	return Entry{}, false
}

// LastHead is where the next batch starts: the head of the latest reply, brief or
// rebrief. Checkpoints don't move it, because the work before a checkpoint still
// needs calling. A rebrief does, because the work before it was done under the old
// brief and mustn't count towards the new score.
func (t Thread) LastHead() string {
	for i := len(t.Entries) - 1; i >= 0; i-- {
		switch t.Entries[i].Kind {
		case KindBrief, KindRebrief, KindReply:
			return t.Entries[i].Head
		}
	}
	return ""
}

// briefIndex is the index of the current brief, or -1 if there isn't one.
func (t Thread) briefIndex() int {
	for i := len(t.Entries) - 1; i >= 0; i-- {
		if k := t.Entries[i].Kind; k == KindBrief || k == KindRebrief {
			return i
		}
	}
	return -1
}

// Reanchor moves where the next batch starts to head. It's for when the history
// was rewritten under the thread (a rebase, an amend or a reset) and LastHead is no
// longer in it. The work in between is never called. It changes the head of the
// entry LastHead reads, so nothing new is posted.
func (t *Thread) Reanchor(head string) error {
	if t.Ended {
		return fmt.Errorf("re-anchoring: %w", ErrThreadEnded)
	}
	for i := len(t.Entries) - 1; i >= 0; i-- {
		switch t.Entries[i].Kind {
		case KindBrief, KindRebrief, KindReply:
			t.Entries[i].Head = head
			return nil
		}
	}
	return fmt.Errorf("re-anchoring: %w", ErrNoBrief)
}

// sinceBrief is the entries after the current brief.
func (t Thread) sinceBrief() []Entry {
	return t.Entries[t.briefIndex()+1:]
}
