package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// briefAt is when every test brief is written.
var briefAt = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// minute is n minutes after kick-off.
func atMinute(n int) time.Time { return briefAt.Add(time.Duration(n) * time.Minute) }

// loadThreadFixture reads a thread fixture from testdata.
func loadThreadFixture(t *testing.T, name string) Thread {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var th Thread
	if err := json.Unmarshal(b, &th); err != nil {
		t.Fatalf("parsing %s: %v", name, err)
	}
	return th
}

func darkModeThread() Thread {
	return NewThread("t1", "/code/app", "app", "sport", []string{"markdown"}, "dark mode, one hour", "a0a0a0a", briefAt)
}

func replyEntry(head string, at time.Time, calls ...CommitCall) Entry {
	return Entry{Kind: KindReply, Text: "⚽ reply", Head: head, At: at, Pundit: "sport", Calls: calls}
}

func commitCall(hash string, c Call) CommitCall {
	return CommitCall{Commit: Commit{Hash: hash}, Call: c}
}

func TestNewThreadPostsTheBriefAsTheRoot(t *testing.T) {
	outlets := []string{"markdown"}
	th := NewThread("t1", "/code/app", "app", "sport", outlets, "dark mode, one hour", "a0a0a0a", briefAt)
	outlets[0] = "changed"

	if len(th.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(th.Entries))
	}
	want := Entry{Kind: KindBrief, Text: "dark mode, one hour", Head: "a0a0a0a", At: briefAt}
	if got := th.Entries[0]; got.Kind != want.Kind || got.Text != want.Text || got.Head != want.Head || !got.At.Equal(want.At) {
		t.Errorf("root = %+v, want %+v", got, want)
	}
	if th.Outlets[0] != "markdown" {
		t.Errorf("outlets share the caller's slice: got %q", th.Outlets[0])
	}
	if th.Ended {
		t.Error("a new thread has already ended")
	}
}

func TestAddingToAThread(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*Thread)
		add     func(*Thread) error
		wantErr error
		wantLen int
	}{
		{
			name: "a checkpoint is added after the brief",
			add: func(th *Thread) error {
				_, err := th.Checkpoint("theme toggle next", "a0a0a0a", atMinute(1))
				return err
			},
			wantLen: 2,
		},
		{
			name:    "a rebrief is added after the brief",
			add:     func(th *Thread) error { _, err := th.Rebrief("auth, properly", "a0a0a0a", atMinute(1)); return err },
			wantLen: 2,
		},
		{
			name: "a reply is added after the brief",
			add: func(th *Thread) error {
				return th.AddReply(replyEntry("b1b1b1b", atMinute(5), commitCall("b1b1b1b", CallFor)))
			},
			wantLen: 2,
		},
		{
			name:    "an empty checkpoint is refused",
			add:     func(th *Thread) error { _, err := th.Checkpoint("", "a0a0a0a", atMinute(1)); return err },
			wantErr: ErrEmptyText,
			wantLen: 1,
		},
		{
			name:    "a checkpoint of only spaces is refused",
			add:     func(th *Thread) error { _, err := th.Checkpoint("  \n\t", "a0a0a0a", atMinute(1)); return err },
			wantErr: ErrEmptyText,
			wantLen: 1,
		},
		{
			name:    "an empty rebrief is refused",
			add:     func(th *Thread) error { _, err := th.Rebrief(" ", "a0a0a0a", atMinute(1)); return err },
			wantErr: ErrEmptyText,
			wantLen: 1,
		},
		{
			name: "an empty reply is refused",
			add: func(th *Thread) error {
				e := replyEntry("b1b1b1b", atMinute(5))
				e.Text = ""
				return th.AddReply(e)
			},
			wantErr: ErrEmptyText,
			wantLen: 1,
		},
		{
			name:    "a checkpoint on an ended thread is refused",
			prepare: (*Thread).End,
			add:     func(th *Thread) error { _, err := th.Checkpoint("more", "a0a0a0a", atMinute(1)); return err },
			wantErr: ErrThreadEnded,
			wantLen: 1,
		},
		{
			name:    "a rebrief on an ended thread is refused",
			prepare: (*Thread).End,
			add:     func(th *Thread) error { _, err := th.Rebrief("more", "a0a0a0a", atMinute(1)); return err },
			wantErr: ErrThreadEnded,
			wantLen: 1,
		},
		{
			name:    "a reply on an ended thread is refused",
			prepare: (*Thread).End,
			add:     func(th *Thread) error { return th.AddReply(replyEntry("b1b1b1b", atMinute(5))) },
			wantErr: ErrThreadEnded,
			wantLen: 1,
		},
		{
			name:    "a thread with no brief takes nothing",
			prepare: func(th *Thread) { th.Entries = nil },
			add:     func(th *Thread) error { _, err := th.Checkpoint("more", "a0a0a0a", atMinute(1)); return err },
			wantErr: ErrNoBrief,
			wantLen: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th := darkModeThread()
			if tt.prepare != nil {
				tt.prepare(&th)
			}
			err := tt.add(&th)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if len(th.Entries) != tt.wantLen {
				t.Errorf("entries = %d, want %d", len(th.Entries), tt.wantLen)
			}
		})
	}
}

func TestAddReplyRefusesEntriesThatAreNotReplies(t *testing.T) {
	for _, k := range []Kind{KindBrief, KindCheckpoint, KindRebrief, ""} {
		t.Run(string(k), func(t *testing.T) {
			th := darkModeThread()
			e := replyEntry("b1b1b1b", atMinute(5))
			e.Kind = k
			if err := th.AddReply(e); err == nil {
				t.Errorf("AddReply accepted a %q entry", k)
			}
			if len(th.Entries) != 1 {
				t.Errorf("entries = %d, want 1", len(th.Entries))
			}
		})
	}
}

func TestAddReplyKeepsItsOwnCalls(t *testing.T) {
	th := darkModeThread()
	calls := []CommitCall{commitCall("b1b1b1b", CallFor)}
	if err := th.AddReply(replyEntry("b1b1b1b", atMinute(5), calls...)); err != nil {
		t.Fatal(err)
	}
	calls[0].Call = CallDrift
	if got := th.Score(); got.For != 1 || got.Drift != 0 {
		t.Errorf("changing the caller's calls changed the thread: score %+v", got)
	}
}

func TestEndingTwiceIsFine(t *testing.T) {
	th := darkModeThread()
	th.End()
	th.End()
	if !th.Ended {
		t.Error("thread hasn't ended")
	}
}

func TestCurrentBrief(t *testing.T) {
	tests := []struct {
		name  string
		build func(*Thread)
		want  string
	}{
		{"a new thread's brief is its root", func(*Thread) {}, "dark mode, one hour"},
		{
			"a chain of checkpoints never changes the brief",
			func(th *Thread) {
				for i, text := range []string{"theme toggle next", "the toggle needs a settings page", "settings need a user model", "users need auth"} {
					mustCheckpoint(t, th, text, atMinute(10*(i+1)))
				}
			},
			"dark mode, one hour",
		},
		{
			"a rebrief becomes the brief",
			func(th *Thread) { mustRebrief(t, th, "auth, properly", atMinute(30)) },
			"auth, properly",
		},
		{
			"checkpoints after a rebrief keep the rebrief",
			func(th *Thread) {
				mustRebrief(t, th, "auth, properly", atMinute(30))
				mustCheckpoint(t, th, "sessions next", atMinute(35))
			},
			"auth, properly",
		},
		{
			"the latest of several rebriefs wins",
			func(th *Thread) {
				mustRebrief(t, th, "auth, properly", atMinute(30))
				mustRebrief(t, th, "back to dark mode", atMinute(50))
			},
			"back to dark mode",
		},
		{"a thread with no entries has no brief", func(th *Thread) { th.Entries = nil }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th := darkModeThread()
			tt.build(&th)
			if got := th.CurrentBrief().Text; got != tt.want {
				t.Errorf("CurrentBrief = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLatestCheckpoint(t *testing.T) {
	tests := []struct {
		name   string
		build  func(*Thread)
		want   string
		wantOK bool
	}{
		{"a new thread has none", func(*Thread) {}, "", false},
		{
			"it's the newest checkpoint",
			func(th *Thread) {
				mustCheckpoint(t, th, "theme toggle next", atMinute(1))
				mustCheckpoint(t, th, "users need auth", atMinute(2))
			},
			"users need auth", true,
		},
		{
			"a reply after it doesn't clear it",
			func(th *Thread) {
				mustCheckpoint(t, th, "theme toggle next", atMinute(1))
				mustReply(t, th, replyEntry("b1b1b1b", atMinute(5), commitCall("b1b1b1b", CallFor)))
			},
			"theme toggle next", true,
		},
		{
			"a rebrief clears it",
			func(th *Thread) {
				mustCheckpoint(t, th, "users need auth", atMinute(1))
				mustRebrief(t, th, "auth, properly", atMinute(2))
			},
			"", false,
		},
		{
			"only checkpoints since the rebrief count",
			func(th *Thread) {
				mustCheckpoint(t, th, "users need auth", atMinute(1))
				mustRebrief(t, th, "auth, properly", atMinute(2))
				mustCheckpoint(t, th, "sessions next", atMinute(3))
			},
			"sessions next", true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th := darkModeThread()
			tt.build(&th)
			got, ok := th.LatestCheckpoint()
			if ok != tt.wantOK || got.Text != tt.want {
				t.Errorf("LatestCheckpoint = %q, %v, want %q, %v", got.Text, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestLastHead(t *testing.T) {
	tests := []struct {
		name  string
		build func(*Thread)
		want  string
	}{
		{"a new thread starts at the brief", func(*Thread) {}, "a0a0a0a"},
		{
			"a reply moves it to the reply's head",
			func(th *Thread) { mustReply(t, th, replyEntry("c1c1c1c", atMinute(5))) },
			"c1c1c1c",
		},
		{
			"a checkpoint doesn't move it, the work before it still needs calling",
			func(th *Thread) {
				mustReply(t, th, replyEntry("c1c1c1c", atMinute(5)))
				if _, err := th.Checkpoint("settings page", "d1d1d1d", atMinute(6)); err != nil {
					t.Fatal(err)
				}
			},
			"c1c1c1c",
		},
		{
			"a rebrief moves it, so old work doesn't count towards the new score",
			func(th *Thread) {
				mustReply(t, th, replyEntry("c1c1c1c", atMinute(5)))
				if _, err := th.Rebrief("auth, properly", "e1e1e1e", atMinute(6)); err != nil {
					t.Fatal(err)
				}
			},
			"e1e1e1e",
		},
		{"a thread with no entries starts from nothing", func(th *Thread) { th.Entries = nil }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th := darkModeThread()
			tt.build(&th)
			if got := th.LastHead(); got != tt.want {
				t.Errorf("LastHead = %q, want %q", got, tt.want)
			}
		})
	}
}

func mustCheckpoint(t *testing.T, th *Thread, text string, at time.Time) {
	t.Helper()
	if _, err := th.Checkpoint(text, th.LastHead(), at); err != nil {
		t.Fatal(err)
	}
}

func mustRebrief(t *testing.T, th *Thread, text string, at time.Time) {
	t.Helper()
	if _, err := th.Rebrief(text, th.LastHead(), at); err != nil {
		t.Fatal(err)
	}
}

func mustReply(t *testing.T, th *Thread, e Entry) {
	t.Helper()
	if err := th.AddReply(e); err != nil {
		t.Fatal(err)
	}
}

func TestReanchor(t *testing.T) {
	tests := []struct {
		name    string
		build   func(*Thread)
		wantErr error
	}{
		{"a new thread moves the brief's head", func(*Thread) {}, nil},
		{"it moves the latest reply's head", func(th *Thread) { mustReply(t, th, replyEntry("c1c1c1c", atMinute(5))) }, nil},
		{
			"a checkpoint after a reply is passed over",
			func(th *Thread) {
				mustReply(t, th, replyEntry("c1c1c1c", atMinute(5)))
				mustCheckpoint(t, th, "next", atMinute(6))
			},
			nil,
		},
		{"an ended thread refuses", func(th *Thread) { th.End() }, ErrThreadEnded},
		{"a thread with no entries refuses", func(th *Thread) { th.Entries = nil }, ErrNoBrief},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th := darkModeThread()
			tt.build(&th)
			n := len(th.Entries)
			err := th.Reanchor("f0f0f0f")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Reanchor error = %v, want %v", err, tt.wantErr)
			}
			if len(th.Entries) != n {
				t.Error("Reanchor added or removed entries")
			}
			if tt.wantErr == nil && th.LastHead() != "f0f0f0f" {
				t.Errorf("LastHead = %q after re-anchoring, want f0f0f0f", th.LastHead())
			}
		})
	}
}

func TestAddReplyTakesAWhistleWithNoCalls(t *testing.T) {
	th := NewThread("t", "/r", "s", "sport", nil, "dark mode", "a0a0a0a", time.Time{})
	call := []CommitCall{{Commit: Commit{Hash: "b1b1b1b"}, Call: CallDrift}}
	if err := th.AddReply(Entry{Kind: KindWhistle, Text: "full time", Head: "b1b1b1b"}); err != nil {
		t.Fatal(err)
	}
	if th.LastHead() != "a0a0a0a" {
		t.Errorf("the whistle moved the head to %s", th.LastHead())
	}
	if err := th.AddReply(Entry{Kind: KindWhistle, Text: "full time", Calls: call}); err == nil {
		t.Error("a whistle that calls commits was accepted")
	}
}
