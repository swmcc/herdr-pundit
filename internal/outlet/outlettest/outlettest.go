// Package outlettest is the conformance suite every outlet runs against a fake.
// An outlet doesn't write its own versions of these checks.
// See docs/adr/0010-interfaces-with-shared-suites.md.
//
// A test hands Run a function that builds a fresh Fixture for each check: an
// outlet talking to a fresh far end, plus a little window onto that far end so
// the suite can see what landed there.
//
//	func TestBluesky(t *testing.T) {
//		outlettest.Run(t, func(t *testing.T) outlettest.Fixture {
//			srv := blueskyfake.New(t)
//			return outlettest.Fixture{
//				Open:   func() outlet.Outlet { return bluesky.New(srv.URL, srv.Credentials()) },
//				Parent: srv.Parent,
//				Sent:   srv.Sent,
//				Fail:   srv.Fail,
//			}
//		})
//	}
package outlettest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
)

// Fixture is one outlet and a window onto its far end. Run builds a fresh one for
// every check, so checks never see each other's posts.
type Fixture struct {
	// Open returns an outlet talking to this fixture's far end. Every call must
	// return a new value that shares nothing with the last one but the far end,
	// so the suite can prove a stored ref works in a later run.
	Open func() outlet.Outlet

	// Parent reports what the far end filed the post at ref under. ok is false if
	// the far end has no such post. A root post has an empty parent.
	Parent func(ref outlet.Ref) (parent outlet.Ref, ok bool)

	// Sent is how many posts and replies have reached the far end so far.
	Sent func() int

	// Fail makes the far end refuse every request from now on, the way the real
	// service fails (a 500, a full disk).
	Fail func()
}

// Run checks the outlet the fixtures build behaves like every other outlet.
// Each check is a subtest.
func Run(t *testing.T, newFixture func(t *testing.T) Fixture) {
	t.Helper()

	fresh := func(t *testing.T) Fixture {
		t.Helper()
		f := newFixture(t)
		if f.Open == nil || f.Parent == nil || f.Sent == nil || f.Fail == nil {
			t.Fatal("outlettest: a Fixture needs Open, Parent, Sent and Fail")
		}
		return f
	}

	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			f := fresh(t)
			o := f.Open()
			if c.limited && o.Limits().Unlimited() {
				t.Skipf("%s has no length limit", o.Name())
			}
			c.run(t, f, o)
		})
	}
}

type check struct {
	name    string
	limited bool
	run     func(t *testing.T, f Fixture, o outlet.Outlet)
}

var checks = []check{
	{name: "a root post returns a ref", run: rootPostReturnsRef},
	{name: "a reply lands under the right parent", run: replyLandsUnderParent},
	{name: "a ref survives a round trip", run: refRoundTrip},
	{name: "a cancelled context stops the request", run: cancelledContext},
	{name: "errors from the far end come back", run: farEndErrors},
	{name: "a post exactly at the limit goes through", limited: true, run: atLimit},
	{name: "a post one over the limit is refused before sending", limited: true, run: overLimit},
	{name: "emoji are counted the outlet's way at the limit", limited: true, run: emojiAtLimit},
}

// started is the suite's fixed clock. Nothing here reads the real one.
var started = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)

var thread = outlet.ThreadInfo{
	ID:      "t1",
	Space:   "outlettest",
	Brief:   "Add a dark mode toggle to the settings page",
	Started: started,
}

func brief(text string) outlet.Post {
	return outlet.Post{Text: text, Kind: engine.KindBrief, At: started, Thread: thread}
}

func reply(text string) outlet.Post {
	return outlet.Post{
		Text:   text,
		Kind:   engine.KindReply,
		At:     started.Add(42 * time.Minute),
		Thread: thread,
		Score:  "For 3 · Support 1 · Drift 0",
	}
}

func mustPost(t *testing.T, o outlet.Outlet, p outlet.Post) outlet.Ref {
	t.Helper()
	ref, err := o.Post(context.Background(), p)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	if ref == "" {
		t.Fatal("Post returned an empty ref")
	}
	return ref
}

func mustReply(t *testing.T, o outlet.Outlet, parent outlet.Ref, p outlet.Post) outlet.Ref {
	t.Helper()
	ref, err := o.Reply(context.Background(), parent, p)
	if err != nil {
		t.Fatalf("Reply to %s: %v", parent, err)
	}
	if ref == "" {
		t.Fatal("Reply returned an empty ref")
	}
	return ref
}

func wantParent(t *testing.T, f Fixture, ref, want outlet.Ref) {
	t.Helper()
	got, ok := f.Parent(ref)
	if !ok {
		t.Fatalf("the far end has no post at %s", ref)
	}
	if got != want {
		t.Fatalf("post %s is filed under %q, want %q", ref, got, want)
	}
}

func rootPostReturnsRef(t *testing.T, f Fixture, o outlet.Outlet) {
	if o.Name() == "" {
		t.Error("Name is empty")
	}
	ref := mustPost(t, o, brief("Add a dark mode toggle to the settings page"))
	wantParent(t, f, ref, "")
	if got := f.Sent(); got != 1 {
		t.Errorf("the far end has %d posts, want 1", got)
	}
}

func replyLandsUnderParent(t *testing.T, f Fixture, o outlet.Outlet) {
	// Two threads, so a reply filed under the wrong one shows.
	a := mustPost(t, o, brief("Add a dark mode toggle to the settings page"))
	b := mustPost(t, o, brief("Fix the flaky login test"))

	r1 := mustReply(t, o, a, reply("🎙️ A clean start, all on the brief"))
	wantParent(t, f, r1, a)

	r2 := mustReply(t, o, r1, reply("🎙️ Still on it, nothing to see here"))
	wantParent(t, f, r2, r1)

	wantParent(t, f, b, "")
	if r1 == a || r2 == r1 || a == b {
		t.Errorf("refs aren't distinct: %s %s %s %s", a, b, r1, r2)
	}
}

func refRoundTrip(t *testing.T, f Fixture, o outlet.Outlet) {
	stored := string(mustPost(t, o, brief("Add a dark mode toggle to the settings page")))

	// A later run: a new outlet value, and only the stored string to go on.
	later := f.Open()
	r := mustReply(t, later, outlet.Ref(stored), reply("🎙️ Picked up where we left off"))
	wantParent(t, f, r, outlet.Ref(stored))
}

func cancelledContext(t *testing.T, f Fixture, o outlet.Outlet) {
	root := mustPost(t, o, brief("Add a dark mode toggle to the settings page"))
	before := f.Sent()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := o.Post(ctx, brief("Never sent")); !errors.Is(err, context.Canceled) {
		t.Errorf("Post with a cancelled context: got %v, want context.Canceled", err)
	}
	if _, err := o.Reply(ctx, root, reply("🎙️ Never sent")); !errors.Is(err, context.Canceled) {
		t.Errorf("Reply with a cancelled context: got %v, want context.Canceled", err)
	}
	if got := f.Sent(); got != before {
		t.Errorf("the far end went from %d to %d posts after a cancelled context", before, got)
	}
}

func farEndErrors(t *testing.T, f Fixture, o outlet.Outlet) {
	root := mustPost(t, o, brief("Add a dark mode toggle to the settings page"))
	f.Fail()

	if ref, err := o.Post(context.Background(), brief("Into the void")); err == nil {
		t.Errorf("Post to a failing far end returned %q and no error", ref)
	}
	if ref, err := o.Reply(context.Background(), root, reply("🎙️ Into the void")); err == nil {
		t.Errorf("Reply to a failing far end returned %q and no error", ref)
	}
}

func atLimit(t *testing.T, f Fixture, o outlet.Outlet) {
	l := o.Limits()
	text := strings.Repeat("a", l.Max)
	root := mustPost(t, o, brief(text))
	mustReply(t, o, root, reply(text))
}

func overLimit(t *testing.T, f Fixture, o outlet.Outlet) {
	l := o.Limits()
	root := mustPost(t, o, brief("Add a dark mode toggle to the settings page"))
	before := f.Sent()

	text := strings.Repeat("a", l.Max+1)
	if _, err := o.Post(context.Background(), brief(text)); !errors.Is(err, outlet.ErrTooLong) {
		t.Errorf("Post one over the limit: got %v, want outlet.ErrTooLong", err)
	}
	if _, err := o.Reply(context.Background(), root, reply(text)); !errors.Is(err, outlet.ErrTooLong) {
		t.Errorf("Reply one over the limit: got %v, want outlet.ErrTooLong", err)
	}
	if got := f.Sent(); got != before {
		t.Errorf("the far end went from %d to %d posts after a refused post", before, got)
	}
}

// emojiAtLimit fills a post with an emoji that counts differently each way, so an
// outlet counting the wrong way either refuses a post it should take or takes one
// it should refuse.
func emojiAtLimit(t *testing.T, f Fixture, o outlet.Outlet) {
	l := o.Limits()
	fits := Fill(l, Coder)
	if got := Count(fits, l.Count); got != l.Max {
		t.Fatalf("outlettest bug: Fill made %d, want %d", got, l.Max)
	}
	over := fits + "a"

	root := mustPost(t, o, brief(fits))
	mustReply(t, o, root, reply(fits))
	before := f.Sent()

	if _, err := o.Post(context.Background(), brief(over)); !errors.Is(err, outlet.ErrTooLong) {
		t.Errorf("Post one over the limit in emoji: got %v, want outlet.ErrTooLong", err)
	}
	if got := f.Sent(); got != before {
		t.Errorf("the far end went from %d to %d posts after a refused post", before, got)
	}
}

// Coder is 🧑‍💻: three code points joined into one grapheme. It's the emoji most
// likely to be counted the wrong way.
const Coder = "\U0001F9D1\u200D\U0001F4BB"

// Count measures s the way an outlet with this counting does. It's the suite's
// own count, independent of the engine's reply rules.
func Count(s string, c engine.Counting) int {
	if c == engine.Graphemes {
		return uniseg.GraphemeClusterCount(s)
	}
	return utf8.RuneCountInString(s)
}

// Fill returns text exactly at l.Max: as many copies of emoji as fit, topped up
// with "a". It returns "" for an unlimited outlet.
func Fill(l engine.Limits, emoji string) string {
	if l.Unlimited() {
		return ""
	}
	var b strings.Builder
	for n := Count(emoji, l.Count); n > 0 && Count(b.String(), l.Count)+n <= l.Max; {
		b.WriteString(emoji)
	}
	for Count(b.String(), l.Count) < l.Max {
		b.WriteString("a")
	}
	return b.String()
}
