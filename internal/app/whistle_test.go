package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

const whistled = `{"reply":"Dark mode was the plan and a build pipeline is what we got. They parted at kick off ⚽"}`

// afterOneReply is a harness with the dark mode thread and its first reply approved.
func afterOneReply(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.start(t)
	h.threeCommits()
	h.clock.advance(25 * time.Minute)
	h.model.say(answer{text: described}, answer{text: judged})
	r, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestWhistleDraftsFromTheLedgerAndPostsNothing(t *testing.T) {
	h := afterOneReply(t)
	posted, asked := len(h.markdown.posts()), len(h.model.calls())
	h.model.say(answer{text: whistled})

	r, err := h.app.Whistle(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	if r.Stale || r.Draft.Entry.Kind != engine.KindWhistle || !strings.HasPrefix(r.Draft.Entry.Text, "🎙️ Dark mode was the plan") {
		t.Errorf("draft = %+v", r)
	}
	if got := len(h.markdown.posts()); got != posted {
		t.Errorf("the whistle posted %d times before it was approved", got-posted)
	}
	calls := h.model.calls()
	if len(calls) != asked+1 {
		t.Fatalf("the model was asked %d times, want once", len(calls)-asked)
	}
	contains(t, "the prompt", calls[asked].User, "BRIEF: "+darkModeBrief, described, "drift: add vite build pipeline")
	if strings.Contains(calls[asked].User, "The crowd is restless") {
		t.Error("the whistle prompt quotes the pundit's own reply")
	}
}

func TestApprovingAWhistlePostsItAndMovesNothing(t *testing.T) {
	h := afterOneReply(t)
	h.git.commit("d0d0d0d", "dark mode tokens")
	before := h.thread(t)
	h.model.say(answer{text: whistled})
	r, err := h.app.Whistle(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(r.Draft.Batch.Commits); n != 1 {
		t.Errorf("the draft says %d commits are left out, want 1", n)
	}
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); err != nil {
		t.Fatal(err)
	}

	after := h.thread(t)
	if after.Score() != before.Score() || after.LastHead() != before.LastHead() || after.Ended {
		t.Errorf("the whistle changed the thread: score %+v, head %s, ended %v", after.Score(), after.LastHead(), after.Ended)
	}
	if len(after.FullLedger()) != len(before.FullLedger()) {
		t.Error("the whistle went into the ledger")
	}
	posts := h.thoughts.posts()
	last := posts[len(posts)-1]
	if last.Post.Kind != engine.KindWhistle || last.Parent != posts[0].Ref || last.Post.Score == "" {
		t.Errorf("the last post = %+v", last)
	}
	if len(h.drafts(t)) != 0 {
		t.Error("the approved whistle is still waiting")
	}

	// The commit it left out still gets its call.
	h.model.say(answer{text: "Added colour tokens."}, answer{text: `{"calls":[{"commit":"d0d0d0d","call":"for"}],"reply":"A colour at last!"}`})
	next, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if c := next.Draft.Entry.Calls; len(c) != 1 || c[0].Commit.Hash != "d0d0d0d" {
		t.Errorf("the next reply calls %+v", c)
	}
}

func TestWhistleAndAWaitingReply(t *testing.T) {
	h := afterOneReply(t)
	h.git.commit("d0d0d0d", "dark mode tokens")
	h.model.say(answer{text: "Added colour tokens."}, answer{text: `{"calls":[{"commit":"d0d0d0d","call":"for"}],"reply":"A colour at last!"}`})
	reply, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		h.model.say(answer{text: whistled})
		if _, err := h.app.Whistle(h.ctx, h.space); err != nil {
			t.Fatal(err)
		}
	}
	ds := h.drafts(t)
	if len(ds) != 2 {
		t.Fatalf("%d drafts waiting, want the reply and one whistle", len(ds))
	}

	// Approving the reply puts the whistle out of date, because it left that work out.
	if err := h.app.Approve(h.ctx, h.space, reply.Draft.ID); err != nil {
		t.Fatal(err)
	}
	ds = h.drafts(t)
	if len(ds) != 1 || ds[0].Draft.Entry.Kind != engine.KindWhistle || !ds[0].Stale {
		t.Fatalf("drafts = %+v, want one stale whistle", ds)
	}
	if err := h.app.Approve(h.ctx, h.space, ds[0].Draft.ID); !errors.Is(err, ErrStaleDraft) {
		t.Errorf("approving it: %v, want ErrStaleDraft", err)
	}

	// Trying again asks for a verdict, not a reply.
	h.model.say(answer{text: whistled})
	again, err := h.app.Retry(h.ctx, h.space, ds[0].Draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Stale || again.Draft.Entry.Kind != engine.KindWhistle {
		t.Errorf("trying again gave %+v", again)
	}
}

func TestWhistleRefuses(t *testing.T) {
	t.Run("no thread", func(t *testing.T) {
		h := newHarness(t)
		if _, err := h.app.Whistle(h.ctx, h.space); !errors.Is(err, ErrNoThread) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("nothing approved yet", func(t *testing.T) {
		h := newHarness(t)
		h.start(t)
		if _, err := h.app.Whistle(h.ctx, h.space); !errors.Is(err, ErrNothingPlayed) {
			t.Errorf("err = %v", err)
		}
		if n := len(h.model.calls()); n != 0 {
			t.Errorf("the model was asked %d times", n)
		}
	})
	t.Run("the history was rewritten", func(t *testing.T) {
		h := afterOneReply(t)
		h.git.rewrite("f1f1f1f")
		var he *HistoryError
		if _, err := h.app.Whistle(h.ctx, h.space); !errors.As(err, &he) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("two bad answers make no draft", func(t *testing.T) {
		h := afterOneReply(t)
		asked := len(h.model.calls())
		h.model.say(answer{text: `{"reply":""}`}, answer{text: `{"reply":"Off the brief #drift"}`})
		var nd *NoDraftError
		if _, err := h.app.Whistle(h.ctx, h.space); !errors.As(err, &nd) {
			t.Fatalf("err = %v", err)
		}
		if n := len(h.drafts(t)); n != 0 {
			t.Errorf("%d drafts kept", n)
		}
		contains(t, "the retry", h.model.calls()[asked+1].User, "was empty")
	})
}

// whistles counts the verdicts that reached an outlet.
func whistles(o *fakeOutlet) int {
	n := 0
	for _, s := range o.posts() {
		if s.Post.Kind == engine.KindWhistle {
			n++
		}
	}
	return n
}

// TestAWhistleIsPostedOnce approves one draft from several popups at once. The head
// doesn't move, so only the draft's ID can tell the second from the first.
func TestAWhistleIsPostedOnce(t *testing.T) {
	h := afterOneReply(t)
	h.model.say(answer{text: whistled})
	r, err := h.app.Whistle(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = h.app.Approve(h.ctx, h.space, r.Draft.ID)
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrStaleDraft) && !errors.Is(err, ErrDraftGone):
			t.Errorf("err = %v", err)
		}
	}
	if n := whistles(h.thoughts); ok != 1 || n != 1 {
		t.Errorf("%d approvals went through and %d verdicts were posted, want 1 and 1", ok, n)
	}
}

// TestALeftoverWhistleDraftCantGoOutAgain puts the draft's file back after it was
// approved, as a crash before it was deleted would leave it.
func TestALeftoverWhistleDraftCantGoOutAgain(t *testing.T) {
	h := afterOneReply(t)
	h.model.say(answer{text: whistled})
	r, err := h.app.Whistle(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(h.root, "drafts", "*", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("draft files = %v, %v", files, err)
	}
	saved, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[0], saved, 0o600); err != nil {
		t.Fatal(err)
	}
	if ds := h.drafts(t); len(ds) != 1 || !ds[0].Stale {
		t.Errorf("drafts = %+v, want the leftover shown as out of date", ds)
	}
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); !errors.Is(err, ErrStaleDraft) {
		t.Errorf("err = %v, want ErrStaleDraft", err)
	}
	if n := whistles(h.thoughts); n != 1 {
		t.Errorf("posted %d times", n)
	}
}

func TestANewReplyKeepsAWaitingWhistle(t *testing.T) {
	h := afterOneReply(t)
	h.git.commit("d0d0d0d", "dark mode tokens")
	h.model.say(answer{text: whistled}, answer{text: "Added colour tokens."}, answer{text: `{"calls":[{"commit":"d0d0d0d","call":"for"}],"reply":"A colour at last!"}`})
	w, err := h.app.Whistle(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	if w.Draft.Batch.To != h.thread(t).LastHead() {
		t.Errorf("the whistle's batch goes to %s, past work nobody has called", w.Draft.Batch.To)
	}
	if _, err := h.app.Say(h.ctx, h.space, SayRequest{}); err != nil {
		t.Fatal(err)
	}
	if ds := h.drafts(t); len(ds) != 2 {
		t.Errorf("%d drafts waiting, want the whistle and the reply", len(ds))
	}
}

func TestPreviewShowsAWhistle(t *testing.T) {
	h := afterOneReply(t)
	h.model.say(answer{text: whistled})
	r, err := h.app.Whistle(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); err != nil {
		t.Fatal(err)
	}
	p, err := h.app.Preview(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, "the preview", strings.Join(p.Lines(), "\n"), "Final whistle  BRIEF 0-2 DRIFT")
}
