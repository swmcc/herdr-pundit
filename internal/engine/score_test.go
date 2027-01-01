package engine

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func batchOfHashes(hashes ...string) Batch {
	b := Batch{From: "a0a0a0a", To: hashes[len(hashes)-1]}
	for _, h := range hashes {
		b.Commits = append(b.Commits, Commit{Hash: h, Subject: "subject " + h})
	}
	return b
}

func TestValidateCallsAccepts(t *testing.T) {
	tests := []struct {
		name  string
		batch Batch
		raw   []RawCall
		want  []Call
	}{
		{
			name:  "one call per commit, in batch order",
			batch: batchOfHashes("b1b1b1b", "c1c1c1c", "d1d1d1d"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}, {Commit: "c1c1c1c", Call: "drift"}, {Commit: "d1d1d1d", Call: "support"}},
			want:  []Call{CallFor, CallDrift, CallSupport},
		},
		{
			name:  "calls out of order come back in batch order",
			batch: batchOfHashes("b1b1b1b", "c1c1c1c", "d1d1d1d"),
			raw:   []RawCall{{Commit: "d1d1d1d", Call: "support"}, {Commit: "b1b1b1b", Call: "for"}, {Commit: "c1c1c1c", Call: "drift"}},
			want:  []Call{CallFor, CallDrift, CallSupport},
		},
		{
			name:  "a longer hash than ours matches",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: "b1b1b1b2c3d4e5f6", Call: "for"}},
			want:  []Call{CallFor},
		},
		{
			name:  "a shorter hash than ours matches",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: "b1b1", Call: "drift"}},
			want:  []Call{CallDrift},
		},
		{
			name:  "case and spaces in the hash and call don't matter",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: " B1B1B1B ", Call: " Drift "}},
			want:  []Call{CallDrift},
		},
		{
			name:  "an exact match wins over a longer hash that shares its prefix",
			batch: batchOfHashes("b1b1b1b", "b1b1b1b9"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}, {Commit: "b1b1b1b9", Call: "drift"}},
			want:  []Call{CallFor, CallDrift},
		},
		{
			name:  "the only call on the only commit doesn't need a hash",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Call: "drift"}},
			want:  []Call{CallDrift},
		},
		{
			name:  "the only commit is the only one it can mean, whatever subject it gives",
			batch: Batch{Commits: []Commit{{Hash: "b1b1b1b", Subject: "add toggle"}}},
			raw:   []RawCall{{Subject: "added a toggle", Call: "for"}},
			want:  []Call{CallFor},
		},
		{
			name:  "a call with no hash goes to the one commit with its subject",
			batch: Batch{Commits: []Commit{{Hash: "b1b1b1b", Subject: "add  toggle"}, {Hash: "c1c1c1c", Subject: "fix nav"}}},
			raw:   []RawCall{{Subject: "fix nav", Call: "drift"}, {Commit: " ", Subject: "add toggle", Call: "for"}},
			want:  []Call{CallFor, CallDrift},
		},
		{
			name:  "an empty batch with no calls is fine",
			batch: Batch{},
			raw:   nil,
			want:  []Call{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateCalls(tt.batch, tt.raw)
			if err != nil {
				t.Fatalf("ValidateCalls: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d calls, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i].Commit != tt.batch.Commits[i] {
					t.Errorf("call %d is on %+v, want %+v", i, got[i].Commit, tt.batch.Commits[i])
				}
				if got[i].Call != tt.want[i] {
					t.Errorf("call %d = %q, want %q", i, got[i].Call, tt.want[i])
				}
			}
		})
	}
}

func TestValidateCallsRejects(t *testing.T) {
	tests := []struct {
		name  string
		batch Batch
		raw   []RawCall
		// want are the problems, in words the model can act on.
		want []string
	}{
		{
			name:  "a commit with no call",
			batch: batchOfHashes("b1b1b1b", "c1c1c1c"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}},
			want:  []string{"commit c1c1c1c has no call"},
		},
		{
			name:  "no calls at all",
			batch: batchOfHashes("b1b1b1b", "c1c1c1c"),
			raw:   nil,
			want:  []string{"commit b1b1b1b has no call", "commit c1c1c1c has no call"},
		},
		{
			name:  "a commit with two calls",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}, {Commit: "b1b1", Call: "drift"}},
			want:  []string{"commit b1b1b1b has more than one call"},
		},
		{
			name:  "a commit that isn't in the batch",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}, {Commit: "deadbeef", Call: "drift"}},
			want:  []string{`commit "deadbeef" isn't one of the new commits`},
		},
		{
			name:  "a call that isn't for, support or drift",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "neutral"}},
			want:  []string{`commit b1b1b1b has the call "neutral", which isn't for, support or drift`},
		},
		{
			name:  "an empty call",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: ""}},
			want:  []string{`commit b1b1b1b has the call "", which isn't for, support or drift`},
		},
		{
			name:  "a call with no hash, when there are two commits",
			batch: batchOfHashes("b1b1b1b", "c1c1c1c"),
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}, {Call: "for"}},
			want:  []string{"a call has no commit hash", "commit c1c1c1c has no call"},
		},
		{
			name:  "the only call, with no hash, when there are two commits",
			batch: batchOfHashes("b1b1b1b", "c1c1c1c"),
			raw:   []RawCall{{Call: "for"}},
			want:  []string{"a call has no commit hash", "commit b1b1b1b has no call", "commit c1c1c1c has no call"},
		},
		{
			name:  "two calls with no hash on one commit",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Call: "for"}, {Call: "drift"}},
			want:  []string{"a call has no commit hash", "a call has no commit hash", "commit b1b1b1b has no call"},
		},
		{
			name:  "no hash and a subject two commits share",
			batch: Batch{Commits: []Commit{{Hash: "b1b1b1b", Subject: "wip"}, {Hash: "c1c1c1c", Subject: "wip"}}},
			raw:   []RawCall{{Subject: "wip", Call: "for"}, {Subject: "wip", Call: "drift"}},
			want:  []string{"a call has no commit hash", "a call has no commit hash", "commit b1b1b1b has no call", "commit c1c1c1c has no call"},
		},
		{
			name:  "no hash and a subject no commit has",
			batch: Batch{Commits: []Commit{{Hash: "b1b1b1b", Subject: "add toggle"}, {Hash: "c1c1c1c", Subject: "fix nav"}}},
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}, {Subject: "fix the nav", Call: "drift"}},
			want:  []string{"a call has no commit hash", "commit c1c1c1c has no call"},
		},
		{
			name:  "a wrong hash isn't put right from the subject",
			batch: Batch{Commits: []Commit{{Hash: "b1b1b1b", Subject: "add toggle"}}},
			raw:   []RawCall{{Commit: "deadbeef", Subject: "add toggle", Call: "for"}},
			want:  []string{`commit "deadbeef" isn't one of the new commits`, "commit b1b1b1b has no call"},
		},
		{
			name:  "a hash and a subject that give one commit two calls",
			batch: Batch{Commits: []Commit{{Hash: "b1b1b1b", Subject: "add toggle"}, {Hash: "c1c1c1c", Subject: "fix nav"}}},
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}, {Subject: "add toggle", Call: "drift"}},
			want:  []string{"commit b1b1b1b has more than one call", "commit c1c1c1c has no call"},
		},
		{
			name:  "a hash too short to trust",
			batch: batchOfHashes("b1b1b1b"),
			raw:   []RawCall{{Commit: "b1b", Call: "for"}},
			want:  []string{`commit "b1b" is too short`, "commit b1b1b1b has no call"},
		},
		{
			name:  "a prefix that matches two commits",
			batch: batchOfHashes("b1b1aaa", "b1b1bbb"),
			raw:   []RawCall{{Commit: "b1b1", Call: "for"}, {Commit: "b1b1bbb", Call: "drift"}},
			want:  []string{`commit "b1b1" could be any of b1b1aaa, b1b1bbb`, "commit b1b1aaa has no call"},
		},
		{
			name:  "a call on an empty batch",
			batch: Batch{},
			raw:   []RawCall{{Commit: "b1b1b1b", Call: "for"}},
			want:  []string{`commit "b1b1b1b" isn't one of the new commits`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateCalls(tt.batch, tt.raw)
			if err == nil {
				t.Fatalf("ValidateCalls accepted %v as %+v", tt.raw, got)
			}
			if got != nil {
				t.Errorf("ValidateCalls returned calls with an error: %+v", got)
			}
			var ce *CallError
			if !errors.As(err, &ce) {
				t.Fatalf("err is %T, want *CallError", err)
			}
			if len(ce.Problems) != len(tt.want) {
				t.Fatalf("problems = %q, want %d like %q", ce.Problems, len(tt.want), tt.want)
			}
			for i, w := range tt.want {
				if !strings.Contains(ce.Problems[i], w) {
					t.Errorf("problem %d = %q, want it to say %q", i, ce.Problems[i], w)
				}
				if !strings.Contains(err.Error(), ce.Problems[i]) {
					t.Errorf("error %q doesn't include problem %q", err, ce.Problems[i])
				}
			}
		})
	}
}

func TestOverrideCall(t *testing.T) {
	draft := []CommitCall{
		{Commit: Commit{Hash: "b1b1b1b"}, Call: CallFor},
		{Commit: Commit{Hash: "c1c1c1c"}, Call: CallDrift},
	}
	tests := []struct {
		name    string
		hash    string
		call    Call
		want    []Call
		wantErr string
	}{
		{name: "changes one call", hash: "c1c1c1c", call: CallSupport, want: []Call{CallFor, CallSupport}},
		{name: "matches a short hash", hash: "c1c1", call: CallFor, want: []Call{CallFor, CallFor}},
		{name: "matches a long hash", hash: "b1b1b1b1234", call: CallDrift, want: []Call{CallDrift, CallDrift}},
		{name: "refuses a call that isn't one of the three", hash: "c1c1c1c", call: "maybe", wantErr: "isn't for, support or drift"},
		{name: "refuses a commit that isn't in the draft", hash: "deadbeef", call: CallFor, wantErr: "isn't one of the new commits"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]CommitCall(nil), draft...)
			got, err := OverrideCall(draft, tt.hash, tt.call)
			if !reflect.DeepEqual(draft, before) {
				t.Errorf("OverrideCall changed the draft it was given: %+v", draft)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to say %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				if got[i].Call != tt.want[i] {
					t.Errorf("call %d = %q, want %q", i, got[i].Call, tt.want[i])
				}
			}
		})
	}
}

func TestOverrideCallRefusesAnAmbiguousHash(t *testing.T) {
	draft := []CommitCall{
		{Commit: Commit{Hash: "b1b1aaa"}, Call: CallFor},
		{Commit: Commit{Hash: "b1b1bbb"}, Call: CallFor},
	}
	if _, err := OverrideCall(draft, "b1b1", CallDrift); err == nil || !strings.Contains(err.Error(), "could be any of") {
		t.Errorf("err = %v, want an ambiguous hash", err)
	}
}

func TestThreadScore(t *testing.T) {
	tests := []struct {
		name  string
		build func(*testing.T) Thread
		want  Score
	}{
		{
			name:  "a new thread is nil-nil",
			build: func(*testing.T) Thread { return darkModeThread() },
			want:  Score{Since: briefAt},
		},
		{
			name:  "the dark mode thread is 1-3, support counted apart",
			build: func(t *testing.T) Thread { return loadThreadFixture(t, "dark_mode_thread.json") },
			want:  Score{For: 1, Support: 1, Drift: 3, Since: briefAt},
		},
		{
			name: "a chain of checkpoints doesn't change the score or its start",
			build: func(t *testing.T) Thread {
				th := darkModeThread()
				mustReply(t, &th, replyEntry("c1c1c1c", atMinute(10), commitCall("b1b1b1b", CallFor), commitCall("c1c1c1c", CallDrift)))
				mustCheckpoint(t, &th, "settings need a user model", atMinute(20))
				mustCheckpoint(t, &th, "users need auth", atMinute(25))
				mustReply(t, &th, replyEntry("d1d1d1d", atMinute(30), commitCall("d1d1d1d", CallDrift)))
				return th
			},
			want: Score{For: 1, Drift: 2, Since: briefAt},
		},
		{
			name: "a rebrief restarts the score from its own time",
			build: func(t *testing.T) Thread {
				th := loadThreadFixture(t, "dark_mode_thread.json")
				mustRebrief(t, &th, "auth, properly", atMinute(45))
				return th
			},
			want: Score{Since: atMinute(45)},
		},
		{
			name: "only replies after the rebrief count",
			build: func(t *testing.T) Thread {
				th := loadThreadFixture(t, "dark_mode_thread.json")
				mustRebrief(t, &th, "auth, properly", atMinute(45))
				mustReply(t, &th, replyEntry("g1g1g1g", atMinute(50), commitCall("g1g1g1g", CallFor)))
				return th
			},
			want: Score{For: 1, Since: atMinute(45)},
		},
		{
			name: "a reply drafted without a score counts nothing",
			build: func(t *testing.T) Thread {
				th := darkModeThread()
				mustReply(t, &th, replyEntry("c1c1c1c", atMinute(10)))
				return th
			},
			want: Score{Since: briefAt},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.build(t).Score()
			if got.For != tt.want.For || got.Support != tt.want.Support || got.Drift != tt.want.Drift || !got.Since.Equal(tt.want.Since) {
				t.Errorf("Score = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestScoreLine(t *testing.T) {
	tests := []struct {
		name  string
		score Score
		now   time.Time
		want  string
	}{
		{"the dark mode scoreline from the README", Score{For: 1, Support: 4, Drift: 3, Since: briefAt}, atMinute(40), "BRIEF 1-3 DRIFT (4 support) · 40'"},
		{"no support leaves it out", Score{For: 1, Drift: 3, Since: briefAt}, atMinute(40), "BRIEF 1-3 DRIFT · 40'"},
		{"support shows even when nothing else has scored", Score{Support: 2, Since: briefAt}, atMinute(10), "BRIEF 0-0 DRIFT (2 support) · 10'"},
		{"support shows without a brief time", Score{Support: 1}, atMinute(10), "BRIEF 0-0 DRIFT (1 support)"},
		{"kick-off is nil-nil at nought minutes", Score{Since: briefAt}, briefAt, "BRIEF 0-0 DRIFT · 0'"},
		{"part minutes round down", Score{For: 2, Since: briefAt}, briefAt.Add(25*time.Minute + 59*time.Second), "BRIEF 2-0 DRIFT · 25'"},
		{"hours are still minutes", Score{Drift: 1, Since: briefAt}, atMinute(135), "BRIEF 0-1 DRIFT · 135'"},
		{"a clock behind the brief shows nought", Score{Since: briefAt}, atMinute(-5), "BRIEF 0-0 DRIFT · 0'"},
		{"no brief time leaves the minutes off", Score{For: 1}, atMinute(10), "BRIEF 1-0 DRIFT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.score.Line(tt.now); got != tt.want {
				t.Errorf("Line = %q, want %q", got, tt.want)
			}
		})
	}
}
