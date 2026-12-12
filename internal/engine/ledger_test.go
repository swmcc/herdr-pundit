package engine

import (
	"testing"
	"time"
)

func TestLedger(t *testing.T) {
	type step struct {
		brief, description string
		calls              int
		at                 time.Time
	}
	darkFirst := step{"dark mode, one hour", "Added a theme toggle and a vite build pipeline.", 2, atMinute(15)}
	darkSecond := step{"dark mode, one hour", "Fixed a flaky test, added a settings page and a user model.", 3, atMinute(40)}
	auth := step{"auth, properly", "Added a login form.", 1, atMinute(55)}

	withRebrief := func(t *testing.T) Thread {
		th := loadThreadFixture(t, "dark_mode_thread.json")
		mustRebrief(t, &th, "auth, properly", atMinute(45))
		e := replyEntry("g1g1g1g", atMinute(55), commitCall("g1g1g1g", CallFor))
		e.Description = "Added a login form."
		mustReply(t, &th, e)
		return th
	}

	tests := []struct {
		name string
		th   func(*testing.T) Thread
		full bool
		want []step
	}{
		{"a new thread has an empty ledger", func(*testing.T) Thread { return darkModeThread() }, false, nil},
		{"every reply since the brief, oldest first, checkpoints left out", func(t *testing.T) Thread { return loadThreadFixture(t, "dark_mode_thread.json") }, false, []step{darkFirst, darkSecond}},
		{"a rebrief starts a new ledger", withRebrief, false, []step{auth}},
		{"the full ledger runs through every brief", withRebrief, true, []step{darkFirst, darkSecond, auth}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th := tt.th(t)
			got := th.Ledger()
			if tt.full {
				got = th.FullLedger()
			}
			if len(got) != len(tt.want) {
				t.Fatalf("ledger has %d steps, want %d: %+v", len(got), len(tt.want), got)
			}
			for i, w := range tt.want {
				g := got[i]
				if g.Brief != w.brief || g.Description != w.description || len(g.Calls) != w.calls || !g.At.Equal(w.at) {
					t.Errorf("step %d = %+v, want %+v", i, g, w)
				}
				if g.Head == "" {
					t.Errorf("step %d has no head", i)
				}
			}
		})
	}
}

func TestLedgerIsACopy(t *testing.T) {
	th := loadThreadFixture(t, "dark_mode_thread.json")
	th.Ledger()[0].Calls[0].Call = CallDrift
	if got := th.Score(); got.For != 1 {
		t.Errorf("changing the ledger changed the thread: score %+v", got)
	}
}
