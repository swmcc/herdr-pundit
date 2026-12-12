package app

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/store"
)

const brutal = "Be brutal about the lack of tests."

// TestRetryKeepsTheOneOff tries a draft again twice, from wherever you'd press r,
// and checks every judge prompt still asks for the one-off instruction while the
// standing one stays on the thread and isn't doubled up.
func TestRetryKeepsTheOneOff(t *testing.T) {
	tests := []struct {
		name string
		// pick returns the app that tries again and the draft it tries.
		pick func(t *testing.T, h *harness, said Review) (*App, string)
	}{
		{
			name: "from the say popup, straight after the draft",
			pick: func(t *testing.T, h *harness, said Review) (*App, string) {
				return h.app, said.Draft.ID
			},
		},
		{
			name: "from the drafts popup, a fresh process reading the store",
			pick: func(t *testing.T, h *harness, said Review) (*App, string) {
				st, err := store.Open(h.root)
				if err != nil {
					t.Fatal(err)
				}
				fresh := *h.app
				fresh.Store = st
				ds, err := fresh.Drafts(h.ctx, h.space)
				if err != nil {
					t.Fatal(err)
				}
				if len(ds) != 1 {
					t.Fatalf("the drafts popup lists %d drafts, want 1", len(ds))
				}
				return &fresh, ds[0].Draft.ID
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.start(t)
			if _, err := h.app.Store.Update(h.ctx, h.space.Dir, func(th *engine.Thread) error {
				th.Instruction = "Mention the footer."
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			h.threeCommits()
			h.model.say(answer{text: described}, answer{text: judged})
			said, err := h.app.Say(h.ctx, h.space, SayRequest{Instruction: brutal})
			if err != nil {
				t.Fatal(err)
			}
			if said.Draft.OneOff != brutal {
				t.Errorf("the draft's one-off = %q, want %q", said.Draft.OneOff, brutal)
			}

			a, id := tt.pick(t, h, said)
			for range 2 {
				h.model.say(answer{text: described}, answer{text: judged})
				r, err := a.Retry(h.ctx, h.space, id)
				if err != nil {
					t.Fatal(err)
				}
				if r.Draft.OneOff != brutal {
					t.Errorf("the retried draft's one-off = %q, want %q", r.Draft.OneOff, brutal)
				}
				id = r.Draft.ID
			}

			calls := h.model.calls()
			if len(calls) != 6 {
				t.Fatalf("the model was asked %d times, want a describe and judge for the draft and each retry", len(calls))
			}
			for _, i := range []int{1, 3, 5} {
				judge := calls[i].User
				contains(t, "the judge prompt", judge, "- This reply only: "+brutal, "- Every reply: Mention the footer.")
				if n := strings.Count(judge, "Mention the footer."); n != 1 {
					t.Errorf("judge prompt %d has the standing instruction %d times, want once", i, n)
				}
			}
			if got := h.thread(t).Instruction; got != "Mention the footer." {
				t.Errorf("standing instruction = %q, the one-off shouldn't touch it", got)
			}
		})
	}
}

// TestOldDraftWithoutOneOff loads a draft file written before drafts kept their
// one-off instruction. It reads, shows no one-off and tries again without one.
func TestOldDraftWithoutOneOff(t *testing.T) {
	h := newHarness(t)
	h.start(t)
	h.threeCommits()
	h.model.say(answer{text: described}, answer{text: judged})
	if _, err := h.app.Say(h.ctx, h.space, SayRequest{Instruction: brutal}); err != nil {
		t.Fatal(err)
	}

	var path string
	err := filepath.WalkDir(filepath.Join(h.root, "drafts"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".json") {
			path = p
		}
		return err
	})
	if err != nil || path == "" {
		t.Fatalf("finding the draft file: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]any
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f["one_off"] != brutal {
		t.Fatalf("the draft file has one_off %v, want %q", f["one_off"], brutal)
	}
	delete(f, "one_off")
	old, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}

	ds := h.drafts(t)
	if len(ds) != 1 || ds[0].Draft.OneOff != "" {
		t.Fatalf("the old draft loads as %+v, want one draft with no one-off", ds)
	}
	h.model.say(answer{text: described}, answer{text: judged})
	if _, err := h.app.Retry(h.ctx, h.space, ds[0].Draft.ID); err != nil {
		t.Fatal(err)
	}
	calls := h.model.calls()
	if judge := calls[len(calls)-1].User; strings.Contains(judge, "This reply only") {
		t.Errorf("trying an old draft again invented a one-off:\n%s", judge)
	}
}
