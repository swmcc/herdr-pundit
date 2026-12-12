package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet/thoughts"
)

var errSignedOut = thoughts.ErrSignedOut

func TestStart(t *testing.T) {
	h := newHarness(t)
	th := h.start(t)

	if th.CurrentBrief().Text != darkModeBrief || th.LastHead() != "a0a0a0a" {
		t.Errorf("brief = %q at %q, want the brief at a0a0a0a", th.CurrentBrief().Text, th.LastHead())
	}
	for _, o := range []*fakeOutlet{h.markdown, h.thoughts} {
		posts := o.posts()
		if len(posts) != 1 || posts[0].Parent != "" || posts[0].Post.Text != darkModeBrief || posts[0].Post.Kind != engine.KindBrief {
			t.Fatalf("%s got %+v, want the brief as one root post", o.name, posts)
		}
		if got := h.thread(t).Entries[0].Refs[o.name]; got != string(posts[0].Ref) {
			t.Errorf("%s ref saved as %q, want %q", o.name, got, posts[0].Ref)
		}
		if info := posts[0].Post.Thread; info.Space != "swm.cc" || info.Brief != darkModeBrief || !info.Started.Equal(kickOff) {
			t.Errorf("%s was told the thread is %+v", o.name, info)
		}
	}
}

func TestStartRefuses(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*testing.T, *harness)
		req     StartRequest
		wantErr string
		is      error
	}{
		{
			name:    "a second thread while one is live, one thread per Space",
			setup:   func(t *testing.T, h *harness) { h.start(t) },
			req:     StartRequest{Brief: "auth", Pundit: "sport", Outlets: []string{"markdown"}},
			is:      ErrLiveThread,
			wantErr: "already has a thread",
		},
		{name: "an empty brief", req: StartRequest{Brief: "  \n ", Pundit: "sport", Outlets: []string{"markdown"}}, wantErr: "write a brief"},
		{name: "a pundit that doesn't exist", req: StartRequest{Brief: "x", Pundit: "nobody", Outlets: []string{"markdown"}}, wantErr: `no pundit called "nobody"`},
		{name: "no outlets", req: StartRequest{Brief: "x", Pundit: "sport"}, wantErr: "pick at least one outlet"},
		{name: "an outlet that isn't set up", req: StartRequest{Brief: "x", Pundit: "sport", Outlets: []string{"bluesky"}}, wantErr: "no outlet called bluesky"},
		{
			name:    "a brief too long for thoughts, since it's posted in your words",
			req:     StartRequest{Brief: strings.Repeat("dark mode ", 15), Pundit: "sport", Outlets: []string{"markdown", "thoughts"}},
			wantErr: "The brief is 149 characters and thoughts takes at most 140",
		},
		{
			name:    "a directory that isn't a git repository",
			setup:   func(_ *testing.T, h *harness) { h.git.notRepo = true },
			req:     StartRequest{Brief: "x", Pundit: "sport", Outlets: []string{"markdown"}},
			wantErr: "isn't a git repository",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			if tt.setup != nil {
				tt.setup(t, h)
			}
			before := len(h.markdown.posts())
			_, err := h.app.Start(h.ctx, h.space, tt.req)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("err = %v, want %v", err, tt.is)
			}
			if got := len(h.markdown.posts()); got != before {
				t.Errorf("markdown got %d posts, want %d: a refused start mustn't post", got, before)
			}
		})
	}
}

func TestStartAfterEnd(t *testing.T) {
	h := newHarness(t)
	first := h.start(t)
	if _, err := h.app.End(h.ctx, h.space); err != nil {
		t.Fatal(err)
	}
	second, err := h.app.Start(h.ctx, h.space, StartRequest{Brief: "auth, properly", Pundit: "serious", Outlets: []string{"markdown"}})
	if err != nil {
		t.Fatalf("starting after the last thread ended: %v", err)
	}
	if second.ID == first.ID || second.Pundit != "serious" || len(second.Entries) != 1 {
		t.Errorf("second thread = %+v, want a fresh one", second)
	}
	if n := len(h.markdown.posts()); n != 2 {
		t.Errorf("markdown has %d posts, want the two briefs", n)
	}
}

func TestStartOnAnEmptyRepo(t *testing.T) {
	h := newHarness(t)
	th, err := h.app.Start(h.ctx, h.space, StartRequest{Brief: "a new project", Pundit: "sport", Outlets: []string{"markdown"}})
	if err != nil {
		t.Fatal(err)
	}
	if th.LastHead() != "" {
		t.Errorf("head = %q, want empty: the first batch is everything", th.LastHead())
	}
}

// TestPartialPostingNeverDoublePosts fails one outlet, then posts again: only
// the missing outlet gets anything, and only once.
func TestPartialPostingNeverDoublePosts(t *testing.T) {
	tests := []struct {
		name      string
		fail      func(*harness)
		fix       func(*testing.T, *harness, *PostError)
		signedOut bool
	}{
		{
			name: "thoughts is down, then back",
			fail: func(h *harness) { h.thoughts.failWith(errors.New("502 bad gateway")) },
			fix:  func(_ *testing.T, h *harness, _ *PostError) { h.thoughts.failWith(nil) },
		},
		{
			name:      "signed out of thoughts, then signed in",
			fail:      func(h *harness) { h.thoughts.signedOut = true },
			signedOut: true,
			fix: func(t *testing.T, h *harness, pe *PostError) {
				for _, n := range pe.SignedOut() {
					if err := h.app.SignIn(h.ctx, n); err != nil {
						t.Fatal(err)
					}
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.git.commit("a0a0a0a", "initial commit")
			tt.fail(h)
			_, err := h.app.Start(h.ctx, h.space, StartRequest{Brief: darkModeBrief, Pundit: "sport", Outlets: []string{"markdown", "thoughts"}})
			var pe *PostError
			if !errors.As(err, &pe) {
				t.Fatalf("err = %v, want a *PostError", err)
			}
			if strings.Join(pe.Posted, ",") != "markdown" || pe.Failed["thoughts"] == nil {
				t.Fatalf("PostError = %+v, want markdown posted and thoughts failed", pe)
			}
			if got := len(pe.SignedOut()) > 0; got != tt.signedOut {
				t.Errorf("SignedOut = %v, want signed out %v", pe.SignedOut(), tt.signedOut)
			}
			unsent := Unsent(h.thread(t))
			if len(unsent) != 1 || strings.Join(unsent[0].Outlets, ",") != "thoughts" {
				t.Errorf("Unsent = %+v, want the brief, missing from thoughts", unsent)
			}

			// A checkpoint made while thoughts is still failing waits its turn.
			h.clock.advance(5 * time.Minute)
			if err := h.app.PostCheckpoint(h.ctx, h.space, "theme toggle next", Verdict{}); !errors.As(err, &pe) {
				t.Fatalf("checkpoint while thoughts fails: err = %v, want a *PostError", err)
			}

			tt.fix(t, h, pe)
			if err := h.app.PostUnsent(h.ctx, h.space); err != nil {
				t.Fatalf("posting again: %v", err)
			}
			if err := h.app.PostUnsent(h.ctx, h.space); err != nil {
				t.Fatalf("posting a third time: %v", err)
			}
			md, th := h.markdown.posts(), h.thoughts.posts()
			if len(md) != 2 || len(th) != 2 {
				t.Fatalf("markdown has %d posts and thoughts %d, want 2 each and never a double", len(md), len(th))
			}
			if th[0].Post.Kind != engine.KindBrief || th[1].Post.Kind != engine.KindCheckpoint || th[1].Parent != th[0].Ref {
				t.Errorf("thoughts got %+v, want the brief then the checkpoint under it, in order", th)
			}
			if n := len(Unsent(h.thread(t))); n != 0 {
				t.Errorf("%d entries still unsent", n)
			}
		})
	}
}

// TestCancelWhilePosting presses Esc just after markdown takes the brief. The
// ref must still be recorded, or posting again would send it twice.
func TestCancelWhilePosting(t *testing.T) {
	h := newHarness(t)
	h.git.commit("a0a0a0a", "initial commit")
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	h.markdown.afterSend = cancel

	_, err := h.app.Start(ctx, h.space, StartRequest{Brief: darkModeBrief, Pundit: "sport", Outlets: []string{"markdown", "thoughts"}})
	var pe *PostError
	if !errors.As(err, &pe) || !errors.Is(pe.Failed["thoughts"], context.Canceled) {
		t.Fatalf("err = %v, want thoughts cancelled before it went out", err)
	}
	if got := h.thread(t).Entries[0].Refs["markdown"]; got == "" {
		t.Fatal("markdown took the brief but its ref wasn't recorded")
	}
	h.markdown.afterSend = nil
	if err := h.app.PostUnsent(h.ctx, h.space); err != nil {
		t.Fatal(err)
	}
	if md, th := len(h.markdown.posts()), len(h.thoughts.posts()); md != 1 || th != 1 {
		t.Errorf("markdown has %d posts and thoughts %d, want 1 each", md, th)
	}
}

func TestEnd(t *testing.T) {
	h := newHarness(t)
	if _, err := h.app.End(h.ctx, h.space); !errors.Is(err, ErrNoThread) {
		t.Errorf("ending with no thread: err = %v, want ErrNoThread", err)
	}
	h.start(t)
	h.threeCommits()
	h.model.say(answer{text: described}, answer{text: judged})
	if _, err := h.app.Say(h.ctx, h.space, SayRequest{}); err != nil {
		t.Fatal(err)
	}
	th, err := h.app.End(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	if !th.Ended {
		t.Error("the thread didn't end")
	}
	if _, err := h.app.Thread(h.ctx, h.space); !errors.Is(err, ErrNoThread) {
		t.Errorf("after ending: err = %v, want ErrNoThread", err)
	}
	if ds, _ := h.app.Store.Drafts(h.ctx, th.ID); len(ds) != 0 {
		t.Errorf("%d drafts left after ending", len(ds))
	}
	if _, err := h.app.End(h.ctx, h.space); !errors.Is(err, ErrNoThread) {
		t.Errorf("ending twice: err = %v, want ErrNoThread", err)
	}
	if n := len(h.markdown.posts()); n != 1 {
		t.Errorf("ending posted something: markdown has %d posts", n)
	}
}
