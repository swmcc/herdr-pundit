package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/store"
)

// ErrNoMarkdownFile means a discard was asked to delete a Markdown file the
// thread doesn't have.
var ErrNoMarkdownFile = errors.New("this thread has no Markdown file to delete")

// threadFiles is an outlet that keeps each thread in a file it can delete, like
// markdown. It refuses any ref outside its own root.
type threadFiles interface {
	File(outlet.Ref) (string, error)
	Remove(context.Context, outlet.Ref) error
}

// Preview is what the pundit has recorded on the Space's live thread, for the
// start popup to show before you end it or throw it away.
type Preview struct {
	Thread engine.Thread
	// Score is the score line now.
	Score string
	// Drafts is how many drafts are waiting.
	Drafts int
	// MarkdownFile is the thread's Markdown file, if it has one under the root.
	MarkdownFile string
	// MarkdownErr is why the thread's Markdown file can't be deleted, if it has
	// one that can't.
	MarkdownErr error
	// Now is when the preview was taken.
	Now time.Time
}

// Preview returns the Space's live thread as it stands, or ErrNoThread.
func (a *App) Preview(ctx context.Context, sp Space) (Preview, error) {
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return Preview{}, err
	}
	ds, err := a.Store.Drafts(ctx, t.ID)
	if err != nil {
		return Preview{}, err
	}
	now := a.now()
	p := Preview{Thread: t, Score: t.Score().Line(now), Drafts: len(ds), Now: now}
	if files, ref, ok := a.markdownFile(t); ok {
		p.MarkdownFile, p.MarkdownErr = files.File(ref)
	}
	return p, nil
}

// markdownFile is the markdown outlet and the ref to the thread's file, if the
// thread has one and the outlet can delete it.
func (a *App) markdownFile(t engine.Thread) (threadFiles, outlet.Ref, bool) {
	if len(t.Entries) == 0 {
		return nil, "", false
	}
	ref := t.Entries[0].Refs["markdown"]
	files, ok := a.Outlets["markdown"].(threadFiles)
	if ref == "" || !ok {
		return nil, "", false
	}
	return files, outlet.Ref(ref), true
}

// Discarded says what a discard deleted.
type Discarded struct {
	// MarkdownFile is the Markdown file that was deleted, if one was.
	MarkdownFile string
}

// Discard deletes the Space's thread and its drafts from the store, as if it
// never started. id is the thread you were shown, so a thread started in
// another popup since is never thrown away by mistake.
//
// Posts already on an outlet stay there: Thoughts can't unpost. The Markdown
// file is deleted only when deleteMarkdown is set, and only if it's inside the
// Markdown root. A file that isn't is refused before anything is deleted.
func (a *App) Discard(ctx context.Context, sp Space, id string, deleteMarkdown bool) (Discarded, error) {
	t, err := a.Thread(ctx, sp)
	if err != nil {
		return Discarded{}, err
	}
	if t.ID != id {
		return Discarded{}, fmt.Errorf("nothing was discarded: %w", store.ErrThreadChanged)
	}
	var (
		files threadFiles
		ref   outlet.Ref
		path  string
	)
	if deleteMarkdown {
		var ok bool
		if files, ref, ok = a.markdownFile(t); !ok {
			return Discarded{}, ErrNoMarkdownFile
		}
		if path, err = files.File(ref); err != nil {
			return Discarded{}, fmt.Errorf("nothing was discarded: %w", err)
		}
	}

	// Holding the post lock means nothing is halfway to an outlet while the
	// thread goes. It's always taken before the thread's own lock.
	release, err := a.Store.PostLock(ctx, sp.Dir)
	if err != nil {
		return Discarded{}, err
	}
	err = a.Store.DeleteThread(ctx, sp.Dir, id)
	release()
	if err != nil {
		return Discarded{}, fmt.Errorf("nothing was discarded: %w", err)
	}
	if !deleteMarkdown {
		return Discarded{}, nil
	}
	// The thread has gone, so cancelling now mustn't leave its file half asked
	// for. Removing one file is quick.
	if err := files.Remove(context.WithoutCancel(ctx), ref); err != nil {
		return Discarded{}, fmt.Errorf("the thread is discarded, but its Markdown file wasn't deleted: %w", err)
	}
	return Discarded{MarkdownFile: path}, nil
}

// Lines renders the preview one line to a string, plain text, oldest entry
// first. The popup wraps and scrolls them.
func (p Preview) Lines() []string {
	t := p.Thread
	var started time.Time
	if len(t.Entries) > 0 {
		started = t.Entries[0].At
	}
	stamp := func(at time.Time) string {
		if !started.IsZero() && !sameDay(started, at) {
			return at.Format("2 Jan 15:04")
		}
		return at.Format("15:04")
	}

	out := []string{
		"Score now: " + p.Score,
		fmt.Sprintf("Pundit: %s. Outlets: %s.", t.Pundit, andList(t.Outlets)),
	}
	switch p.Drafts {
	case 0:
		out = append(out, "No drafts waiting.")
	case 1:
		out = append(out, "1 draft waiting.")
	default:
		out = append(out, fmt.Sprintf("%d drafts waiting.", p.Drafts))
	}
	switch {
	case p.MarkdownErr != nil:
		out = append(out, "Markdown file: "+p.MarkdownErr.Error())
	case p.MarkdownFile != "":
		out = append(out, "Markdown file: "+p.MarkdownFile)
	}

	out = append(out, "", "On the record:")
	for i, e := range t.Entries {
		head := fmt.Sprintf("%s  %s", stamp(e.At), kindName(e.Kind))
		if e.Kind == engine.KindReply || e.Kind == engine.KindWhistle {
			head += "  " + scoreAt(t, i).Line(e.At)
		}
		out = append(out, head, "  "+oneLine(e.Text))
		if e.Kind == engine.KindCheckpoint && e.OffBrief {
			out = append(out, "  Off the brief: "+oneLine(e.Verdict))
		}
		for _, c := range e.Calls {
			out = append(out, fmt.Sprintf("    %-8s %s  %s", c.Call, c.Commit.Hash, oneLine(c.Commit.Subject)))
		}
		out = append(out, "  "+reached(t.Outlets, e.Refs))
	}

	ledger := t.FullLedger()
	out = append(out, "", "The ledger, written blind:")
	if len(ledger) == 0 {
		out = append(out, "  Nothing yet. No reply has been approved.")
	}
	for _, l := range ledger {
		desc := oneLine(l.Description)
		if desc == "" {
			desc = "(no description)"
		}
		out = append(out, fmt.Sprintf("%s  %s", stamp(l.At), desc))
	}
	return out
}

// reached says which outlets an entry got to and which it didn't.
func reached(outlets []string, refs map[string]string) string {
	var on, off []string
	for _, n := range outlets {
		if refs[n] != "" {
			on = append(on, n)
		} else {
			off = append(off, n)
		}
	}
	switch {
	case len(off) == 0:
		return "On " + andList(on) + "."
	case len(on) == 0:
		return "Not posted anywhere yet."
	}
	return "On " + andList(on) + ". Not on " + andList(off) + " yet."
}

func kindName(k engine.Kind) string {
	switch k {
	case engine.KindBrief:
		return "Brief"
	case engine.KindCheckpoint:
		return "Checkpoint"
	case engine.KindRebrief:
		return "New brief"
	case engine.KindReply:
		return "Reply"
	case engine.KindWhistle:
		return "Final whistle"
	}
	return string(k)
}

// andList joins names as "a, b and c", with no Oxford comma.
func andList(names []string) string {
	switch len(names) {
	case 0:
		return "none"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func sameDay(a, b time.Time) bool {
	b = b.In(a.Location())
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}
