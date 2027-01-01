// Package outlet is somewhere replies go. Each outlet is one small implementation
// of Outlet, and every implementation passes the shared suite in outlettest.
// See docs/adr/0010-interfaces-with-shared-suites.md.
package outlet

import (
	"context"
	"errors"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// ErrTooLong is returned, before anything is sent, for a post over the outlet's
// limit. The reply rules should make it impossible, so seeing it is a bug.
var ErrTooLong = errors.New("post is over the outlet's limit")

// Ref is where a post landed. It's opaque: the outlet that made it owns its
// format, like "thoughts:Qgra5yV0CQHw". The pundit stores it and hands it back.
type Ref string

// Post is one entry, ready to publish.
type Post struct {
	// Text is exactly what's published. Plain text only.
	Text string
	Kind engine.Kind
	At   time.Time
	// Thread is the thread the post belongs to, for outlets that file by thread.
	Thread ThreadInfo
	// Score is the drift score line, for outlets that show it beside the post. It's
	// context, never posted on its own. Empty for anything but a
	// reply or a final whistle.
	Score string
}

// ThreadInfo is what an outlet may want to know about the thread a post is in.
type ThreadInfo struct {
	ID    string
	Space string
	// Brief is the thread's first brief, for titles and file names.
	Brief   string
	Started time.Time
}

// Outlet publishes posts and replies somewhere.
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
