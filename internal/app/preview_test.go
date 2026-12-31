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
	"github.com/swmcc/herdr-pundit/internal/outlet/markdown"
)

// fullThread plays out a whole evening: a reply, an off brief checkpoint, a new
// brief that thoughts didn't take, and a draft waiting.
func fullThread(t *testing.T, h *harness) {
	t.Helper()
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
	h.clock.advance(5 * time.Minute)
	if err := h.app.PostCheckpoint(h.ctx, h.space, "rewriting the router next", Verdict{CheckpointVerdict: engine.CheckpointVerdict{OffBrief: true, Verdict: "The router isn't dark mode."}, Known: true}); err != nil {
		t.Fatal(err)
	}
	h.clock.advance(10 * time.Minute)
	h.thoughts.failWith(errors.New("503"))
	var pe *PostError
	if err := h.app.Rebrief(h.ctx, h.space, "Dark mode and the router, properly"); !errors.As(err, &pe) {
		t.Fatalf("rebrief: err = %v, want thoughts to fail", err)
	}
	h.git.commit("d0d0d0d", "dark mode tokens")
	h.clock.advance(5 * time.Minute)
	h.model.say(answer{text: "Added dark mode colour tokens."}, answer{text: `{"calls":[{"commit":"d0d0d0d","call":"for"}],"reply":"Finally, a colour!"}`})
	if _, err := h.app.Say(h.ctx, h.space, SayRequest{}); err != nil {
		t.Fatal(err)
	}
}

func TestPreview(t *testing.T) {
	h := newHarness(t)
	fullThread(t, h)

	p, err := h.app.Preview(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	if p.Drafts != 1 || p.MarkdownFile != "" {
		t.Errorf("drafts = %d, file = %q, want 1 draft and no file from the fake outlet", p.Drafts, p.MarkdownFile)
	}
	got := strings.Join(p.Lines(), "\n")
	t.Logf("the preview:\n%s", got)
	contains(t, "the preview", got,
		"Score now: BRIEF 0-0 DRIFT · 5'",
		"Pundit: sport. Outlets: markdown and thoughts.",
		"1 draft waiting.",
		"20:00  Brief\n  "+darkModeBrief+"\n  On markdown and thoughts.",
		"20:25  Reply  BRIEF 0-2 DRIFT (1 support) · 25'",
		"    drift    a41c9e2  add vite build pipeline",
		"    support  e9f20aa  bump deps",
		"20:30  Checkpoint\n  🙋 rewriting the router next\n  Off the brief: The router isn't dark mode.\n  On markdown and thoughts.",
		"20:40  New brief\n  🔄 Dark mode and the router, properly\n  On markdown. Not on thoughts yet.",
		"The ledger, written blind:\n20:25  "+described,
	)
	if strings.Contains(got, "Finally, a colour!") {
		t.Error("the preview shows a draft as if it were on the record")
	}

	h2 := newHarness(t)
	if _, err := h2.app.Preview(h2.ctx, h2.space); !errors.Is(err, ErrNoThread) {
		t.Errorf("with no thread: err = %v, want ErrNoThread", err)
	}
}

func TestPreviewStampsTheDayOnceItRunsPast(t *testing.T) {
	h := newHarness(t)
	h.start(t)
	h.clock.advance(26 * time.Hour)
	if err := h.app.PostCheckpoint(h.ctx, h.space, "still going", Verdict{}); err != nil {
		t.Fatal(err)
	}
	p, err := h.app.Preview(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, "the preview", strings.Join(p.Lines(), "\n"), "20:00  Brief", "13 Dec 22:00  Checkpoint", "Nothing yet. No reply has been approved.")
}

func TestEndThenStartAgain(t *testing.T) {
	h := newHarness(t)
	fullThread(t, h)
	before := h.thread(t)

	if _, err := h.app.End(h.ctx, h.space); err != nil {
		t.Fatal(err)
	}
	ended := h.thread(t)
	if !ended.Ended || len(ended.Entries) != len(before.Entries) {
		t.Errorf("after End: ended %v with %d entries, want the record kept and ended", ended.Ended, len(ended.Entries))
	}
	if ds, _ := h.app.Store.Drafts(h.ctx, before.ID); len(ds) != 0 {
		t.Errorf("%d drafts left after End, want none", len(ds))
	}
	if _, err := h.app.Preview(h.ctx, h.space); !errors.Is(err, ErrNoThread) {
		t.Errorf("preview after End: err = %v, want ErrNoThread so start shows the form", err)
	}
	h.thoughts.failWith(nil)
	next, err := h.app.Start(h.ctx, h.space, StartRequest{Brief: "auth, properly", Pundit: "serious", Outlets: []string{"markdown"}})
	if err != nil {
		t.Fatalf("starting after End: %v", err)
	}
	if next.ID == before.ID || len(next.Entries) != 1 {
		t.Errorf("the new thread is %+v, want a fresh one", next)
	}
}

// markdownHarness is a harness whose markdown outlet is the real one, writing
// under root.
func markdownHarness(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t)
	root := filepath.Join(t.TempDir(), "pundit")
	h.app.Outlets["markdown"] = markdown.New(root)
	return h, root
}

func TestDiscard(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(outside, []byte("# mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		// setup runs after the thread has started, and may change it.
		setup      func(t *testing.T, h *harness, id string) string
		deleteFile bool
		wantErr    string
		is         error
		// fileGone is whether the thread's Markdown file should be gone.
		fileGone bool
	}{
		{name: "discard keeps the Markdown file unless asked", fileGone: false},
		{name: "discard and delete the Markdown file", deleteFile: true, fileGone: true},
		{
			name: "a Markdown file outside the root is refused, and nothing is discarded",
			setup: func(t *testing.T, h *harness, _ string) string {
				if _, err := h.app.Store.Update(h.ctx, h.space.Dir, func(th *engine.Thread) error {
					th.Entries[0].Refs["markdown"] = "markdown:" + outside + "#1"
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				return ""
			},
			deleteFile: true,
			wantErr:    "nothing was discarded: markdown ref",
		},
		{
			name: "a thread started in another popup since is left alone",
			setup: func(_ *testing.T, _ *harness, _ string) string {
				return "t-someoneelse"
			},
			wantErr: "nothing was discarded: the thread changed in another popup",
		},
		{
			name: "asking to delete a file the thread doesn't have is refused",
			setup: func(t *testing.T, h *harness, _ string) string {
				if _, err := h.app.Store.Update(h.ctx, h.space.Dir, func(th *engine.Thread) error {
					delete(th.Entries[0].Refs, "markdown")
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				return ""
			},
			deleteFile: true,
			is:         ErrNoMarkdownFile,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := markdownHarness(t)
			th := h.start(t)
			file := strings.TrimSuffix(strings.TrimPrefix(h.thread(t).Entries[0].Refs["markdown"], "markdown:"), "#1")
			h.threeCommits()
			h.model.say(answer{text: described}, answer{text: judged})
			if _, err := h.app.Say(h.ctx, h.space, SayRequest{}); err != nil {
				t.Fatal(err)
			}
			id := th.ID
			if tt.setup != nil {
				if other := tt.setup(t, h, id); other != "" {
					id = other
				}
			}
			sentBefore := len(h.thoughts.posts())

			d, err := h.app.Discard(h.ctx, h.space, id, tt.deleteFile)
			refused := tt.wantErr != "" || tt.is != nil
			if !refused && err != nil {
				t.Fatal(err)
			}
			if refused {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || (tt.is != nil && !errors.Is(err, tt.is)) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				if got := h.thread(t); got.ID != th.ID || got.Ended {
					t.Errorf("a refused discard changed the thread: %+v", got)
				}
				if ds, _ := h.app.Store.Drafts(h.ctx, th.ID); len(ds) != 1 {
					t.Errorf("a refused discard left %d drafts, want 1", len(ds))
				}
			}
			if refused {
				if _, err := os.Stat(outside); err != nil {
					t.Errorf("the file outside the root went: %v", err)
				}
				return
			}

			if _, found, err := h.app.Store.Load(h.ctx, h.space.Dir); err != nil || found {
				t.Errorf("after discard: found %v, err %v, want no thread", found, err)
			}
			if ds, _ := h.app.Store.Drafts(h.ctx, th.ID); len(ds) != 0 {
				t.Errorf("%d drafts left after discard", len(ds))
			}
			if got := len(h.thoughts.posts()); got != sentBefore {
				t.Errorf("thoughts got %d posts, want %d: discarding posts nothing", got, sentBefore)
			}
			_, statErr := os.Stat(file)
			if gone := errors.Is(statErr, os.ErrNotExist); gone != tt.fileGone {
				t.Errorf("Markdown file gone = %v, want %v (%v)", gone, tt.fileGone, statErr)
			}
			if tt.fileGone && d.MarkdownFile != file {
				t.Errorf("Discard says it deleted %q, want %q", d.MarkdownFile, file)
			}

			next, err := h.app.Start(h.ctx, h.space, StartRequest{Brief: "auth, properly", Pundit: "sport", Outlets: []string{"markdown"}})
			if err != nil {
				t.Fatalf("starting after a discard: %v", err)
			}
			if next.ID == th.ID || len(next.Entries) != 1 {
				t.Errorf("the new thread is %+v, want a fresh one", next)
			}
		})
	}
}

func TestPreviewSaysWhenTheMarkdownFileIsOutsideTheRoot(t *testing.T) {
	h, root := markdownHarness(t)
	h.start(t)
	p, err := h.app.Preview(h.ctx, h.space)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.MarkdownFile, root) || p.MarkdownErr != nil {
		t.Errorf("file = %q, err %v, want a file under %s", p.MarkdownFile, p.MarkdownErr, root)
	}

	if _, err := h.app.Store.Update(h.ctx, h.space.Dir, func(t *engine.Thread) error {
		t.Entries[0].Refs["markdown"] = "markdown:" + root + "/../../etc/passwd.md#1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if p, err = h.app.Preview(h.ctx, h.space); err != nil {
		t.Fatal(err)
	}
	if p.MarkdownErr == nil || !strings.Contains(strings.Join(p.Lines(), "\n"), "is outside") {
		t.Errorf("err = %v, want the preview to say the file is outside the root", p.MarkdownErr)
	}
}

// TestDiscardRacesApprove discards in one popup while another approves a draft.
// Whichever wins, the store is left whole: no thread, no drafts and a new
// thread can start.
func TestDiscardRacesApprove(t *testing.T) {
	for i := 0; i < 20; i++ {
		h := newHarness(t)
		th := h.start(t)
		h.threeCommits()
		h.model.say(answer{text: described}, answer{text: judged})
		r, err := h.app.Say(h.ctx, h.space, SayRequest{})
		if err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		var approveErr, discardErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			approveErr = h.app.Approve(h.ctx, h.space, r.Draft.ID)
		}()
		go func() {
			defer wg.Done()
			_, discardErr = h.app.Discard(h.ctx, h.space, th.ID, false)
		}()
		wg.Wait()

		if discardErr != nil {
			t.Fatalf("run %d: discard: %v", i, discardErr)
		}
		if approveErr != nil && !errors.Is(approveErr, ErrNoThread) && !errors.Is(approveErr, ErrDraftGone) && !errors.Is(approveErr, ErrThreadGone) {
			t.Fatalf("run %d: approve: %v, want it to succeed or find the thread gone", i, approveErr)
		}
		if _, found, err := h.app.Store.Load(h.ctx, h.space.Dir); err != nil || found {
			t.Fatalf("run %d: after the race: found %v, err %v", i, found, err)
		}
		if ds, err := h.app.Store.Drafts(h.ctx, th.ID); err != nil || len(ds) != 0 {
			t.Fatalf("run %d: after the race: %d drafts, err %v", i, len(ds), err)
		}
		if _, err := h.app.Start(h.ctx, h.space, StartRequest{Brief: "again", Pundit: "sport", Outlets: []string{"markdown"}}); err != nil {
			t.Fatalf("run %d: starting after the race: %v", i, err)
		}
	}
}
