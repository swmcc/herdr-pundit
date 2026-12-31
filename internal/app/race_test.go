package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/engine"
)

// slowBackend runs meanwhile before each answer, as another popup might while the
// model is thinking.
type slowBackend struct {
	backend.Backend
	meanwhile func()
}

func (b slowBackend) Complete(ctx context.Context, p engine.Prompt) (string, error) {
	b.meanwhile()
	return b.Backend.Complete(ctx, p)
}

// TestThreadGoesWhileDrafting ends or discards the thread while the model writes a
// draft. The draft isn't kept, no file is left and the message says why.
func TestThreadGoesWhileDrafting(t *testing.T) {
	tests := []struct {
		name string
		goes func(h *harness, id string) error
	}{
		{name: "discard", goes: func(h *harness, id string) error {
			_, err := h.app.Discard(h.ctx, h.space, id, false)
			return err
		}},
		{name: "end", goes: func(h *harness, _ string) error {
			_, err := h.app.End(h.ctx, h.space)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			th := h.start(t)
			h.threeCommits()
			h.model.say(answer{text: described}, answer{text: judged})
			gone := false
			h.app.Backend = func(config.Model) (backend.Backend, error) {
				return slowBackend{Backend: h.model, meanwhile: func() {
					if gone {
						return
					}
					gone = true
					if err := tt.goes(h, th.ID); err != nil {
						t.Error(err)
					}
				}}, nil
			}

			_, err := h.app.Say(h.ctx, h.space, SayRequest{})
			if !errors.Is(err, ErrThreadGone) {
				t.Fatalf("err = %v, want ErrThreadGone", err)
			}
			contains(t, "the error", err.Error(), "the draft wasn't kept: the thread was ended or discarded in another popup")
			h.noDraftFiles(t)
		})
	}
}

// TestDiscardBetweenApproveAndPost discards once an approve has saved its reply but
// before it's posted, by holding the post lock.
func TestDiscardBetweenApproveAndPost(t *testing.T) {
	tests := []struct {
		name string
		// restart starts another thread straight after the discard.
		restart bool
	}{
		{name: "the thread has gone"},
		{name: "another thread has taken its place", restart: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			r := h.draft(t)
			release, err := h.app.Store.PostLock(h.ctx, h.space.Dir)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			before := len(h.markdown.posts())
			done := make(chan error, 1)
			go func() { done <- h.app.Approve(h.ctx, h.space, r.Draft.ID) }()
			deadline := time.Now().Add(5 * time.Second)
			for len(h.thread(t).Entries) < 2 {
				if time.Now().After(deadline) {
					t.Fatal("the approve never saved its reply")
				}
				time.Sleep(time.Millisecond)
			}
			if err := h.app.Store.DeleteThread(h.ctx, h.space.Dir, r.Draft.ThreadID); err != nil {
				t.Fatal(err)
			}
			if tt.restart {
				next := engine.NewThread("t-next", h.space.Dir, "swm.cc", "sport", []string{"markdown"}, "auth", "a0a0a0a", kickOff)
				if err := h.app.Store.Save(h.ctx, next); err != nil {
					t.Fatal(err)
				}
			}
			release()

			err = <-done
			if !errors.Is(err, ErrThreadGone) {
				t.Fatalf("err = %v, want ErrThreadGone", err)
			}
			contains(t, "the error", err.Error(), "nothing was posted from here: the thread was ended or discarded in another popup")
			if strings.Contains(err.Error(), "no thread yet") {
				t.Errorf("the message is the odd one: %v", err)
			}
			if got := len(h.markdown.posts()); got != before {
				t.Errorf("markdown has %d posts, want %d", got, before)
			}
		})
	}
}

// TestDiscardWithADraftOpen discards while a draft is on screen in another popup.
// Every key on it says the thread went, not that there never was one.
func TestDiscardWithADraftOpen(t *testing.T) {
	tests := []struct {
		name string
		key  func(h *harness, id string) error
	}{
		{name: "approve", key: func(h *harness, id string) error { return h.app.Approve(h.ctx, h.space, id) }},
		{name: "edit", key: func(h *harness, id string) error {
			_, err := h.app.Edit(h.ctx, h.space, id, "Still no colour")
			return err
		}},
		{name: "change a call", key: func(h *harness, id string) error {
			_, err := h.app.Override(h.ctx, h.space, id, "a41c9e2", engine.CallFor)
			return err
		}},
		{name: "try again", key: func(h *harness, id string) error {
			_, err := h.app.Retry(h.ctx, h.space, id)
			return err
		}},
		{name: "skip", key: func(h *harness, id string) error { return h.app.Skip(h.ctx, h.space, id) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			r := h.draft(t)
			if _, err := h.app.Discard(h.ctx, h.space, r.Draft.ThreadID, false); err != nil {
				t.Fatal(err)
			}
			if err := tt.key(h, r.Draft.ID); !errors.Is(err, ErrThreadGone) {
				t.Errorf("err = %v, want ErrThreadGone", err)
			}
		})
	}
}

// TestEndLeavesNoDraftFiles checks the folder and its lock go too.
func TestEndLeavesNoDraftFiles(t *testing.T) {
	h := newHarness(t)
	h.draft(t)
	if _, err := h.app.End(h.ctx, h.space); err != nil {
		t.Fatal(err)
	}
	h.noDraftFiles(t)
}

func (h *harness) noDraftFiles(t *testing.T) {
	t.Helper()
	left, err := os.ReadDir(filepath.Join(h.root, "drafts"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("left behind in drafts: %v", left)
	}
}
