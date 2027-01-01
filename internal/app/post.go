package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/outlet/thoughts"
)

// PostError says which outlets took everything and which didn't. What did go
// out is recorded, so posting again only sends what's missing.
type PostError struct {
	// Posted are the outlets that took everything they were sent.
	Posted []string
	// Failed is why each other outlet didn't.
	Failed map[string]error
}

func (e *PostError) Error() string {
	names := e.failedNames()
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = fmt.Sprintf("%s: %v", n, e.Failed[n])
	}
	msg := "couldn't post to " + strings.Join(parts, "; ")
	if len(e.Posted) > 0 {
		msg = "posted to " + strings.Join(e.Posted, " and ") + ", but " + msg
	}
	return msg
}

func (e *PostError) failedNames() []string {
	names := make([]string, 0, len(e.Failed))
	for n := range e.Failed {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// SignedOut lists the outlets that need you to sign in again.
func (e *PostError) SignedOut() []string {
	var out []string
	for _, n := range e.failedNames() {
		if errors.Is(e.Failed[n], thoughts.ErrSignedOut) {
			out = append(out, n)
		}
	}
	return out
}

// Unposted is an entry that hasn't reached every outlet yet.
type Unposted struct {
	Index   int
	Kind    engine.Kind
	Text    string
	Outlets []string
}

// Unsent lists the thread's entries that are missing from one of its outlets,
// oldest first.
func Unsent(t engine.Thread) []Unposted {
	var out []Unposted
	for i, e := range t.Entries {
		var missing []string
		for _, n := range t.Outlets {
			if e.Refs[n] == "" {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			out = append(out, Unposted{Index: i, Kind: e.Kind, Text: e.Text, Outlets: missing})
		}
	}
	return out
}

// PostUnsent posts whatever the thread has that didn't reach an outlet before.
// Everything it sends was approved already, when it was first posted.
func (a *App) PostUnsent(ctx context.Context, sp Space) error {
	return a.post(ctx, sp, "")
}

// post sends every entry to every outlet that doesn't have it yet, in order,
// and records each ref as soon as it lands. The root goes as a post and the rest
// as replies to it. Once an outlet fails, nothing more goes to it this time, so
// its entries never arrive out of order. It holds the post lock throughout, so
// two popups can't both send the same entry.
//
// id is the thread the caller has just saved to. If that thread has gone by the
// time the lock is free, nothing is sent and the error is ErrThreadGone. An empty
// id posts for whatever thread the Space has.
//
// Cancelling ctx stops the next send, never the bookkeeping: once an outlet has
// taken a post its ref is always recorded, or posting again would send it twice.
// So the lock, the load and the record run on a context that isn't cancelled,
// with a timeout of its own.
func (a *App) post(ctx context.Context, sp Space, id string) error {
	book, done := context.WithTimeout(context.WithoutCancel(ctx), bookkeeping)
	defer done()
	release, err := a.Store.PostLock(book, sp.Dir)
	if err != nil {
		return err
	}
	defer release()

	t, found, err := a.Store.Load(book, sp.Dir)
	if err != nil {
		return err
	}
	if id != "" && (!found || t.ID != id) {
		return fmt.Errorf("nothing was posted from here: %w", ErrThreadGone)
	}
	if !found || t.ID == "" || len(t.Entries) == 0 {
		return ErrNoThread
	}
	info := outlet.ThreadInfo{ID: t.ID, Space: t.Space, Brief: t.Entries[0].Text, Started: t.Entries[0].At}

	pe := &PostError{Failed: map[string]error{}}
	for _, name := range t.Outlets {
		o, ok := a.Outlets[name]
		if !ok {
			pe.Failed[name] = notSetUp(name)
			continue
		}
		sent := 0
		for i := range t.Entries {
			e := t.Entries[i]
			if e.Refs[name] != "" {
				continue
			}
			if err := ctx.Err(); err != nil {
				pe.Failed[name] = fmt.Errorf("cancelled before it went out: %w", err)
				break
			}
			if sent == 0 {
				a.progress("Posting to " + name)
			}
			p := outlet.Post{Text: e.Text, Kind: e.Kind, At: e.At, Thread: info}
			if e.Kind == engine.KindReply || e.Kind == engine.KindWhistle {
				p.Score = scoreAt(t, i).Line(e.At)
			}
			var ref outlet.Ref
			if i == 0 {
				ref, err = o.Post(ctx, p)
			} else {
				ref, err = o.Reply(ctx, outlet.Ref(t.Entries[0].Refs[name]), p)
			}
			if err != nil {
				pe.Failed[name] = err
				break
			}
			if t, err = a.record(book, sp, t.ID, i, name, ref); err != nil {
				return fmt.Errorf("posted to %s but couldn't record it, so check %s before posting again: %w", name, name, err)
			}
			sent++
		}
		if pe.Failed[name] == nil {
			pe.Posted = append(pe.Posted, name)
		}
	}
	if len(pe.Failed) > 0 {
		return pe
	}
	return nil
}

// bookkeeping bounds the work that ignores cancelling: the lock, load and record
// around posting, and the tidying up after a thread ends.
const bookkeeping = 30 * time.Second

// record saves where entry i landed on an outlet.
func (a *App) record(ctx context.Context, sp Space, id string, i int, name string, ref outlet.Ref) (engine.Thread, error) {
	return a.Store.Update(ctx, sp.Dir, func(t *engine.Thread) error {
		if t.ID != id || i >= len(t.Entries) {
			return errors.New("the thread changed while posting")
		}
		e := &t.Entries[i]
		if e.Refs == nil {
			e.Refs = map[string]string{}
		}
		e.Refs[name] = string(ref)
		return nil
	})
}

// SignIn signs in to an outlet that needs it, like Thoughts. It opens your
// browser and waits for you.
func (a *App) SignIn(ctx context.Context, name string) error {
	o, ok := a.Outlets[name]
	if !ok {
		return notSetUp(name)
	}
	s, ok := o.(interface {
		SignIn(context.Context) error
	})
	if !ok {
		return fmt.Errorf("%s doesn't need signing in", name)
	}
	return s.SignIn(ctx)
}
