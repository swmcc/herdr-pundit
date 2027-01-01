package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

var t0 = time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)

// fixtureThread is what testdata/thread_v1.json holds. Every field is set, so a
// field the format forgets shows up as a difference.
func fixtureThread() engine.Thread {
	toggle := engine.Commit{Hash: "a1b2c3d", Subject: "add theme toggle", When: t0.Add(10 * time.Minute)}
	vite := engine.Commit{Hash: "e4f5a6b", Subject: "add vite build pipeline", When: t0.Add(20 * time.Minute)}
	return engine.Thread{
		ID:          "t-0001",
		Repo:        "/Users/swm/Code/swm.cc",
		Space:       "swm.cc",
		Pundit:      "sport",
		Outlets:     []string{"markdown", "thoughts"},
		Instruction: "Keep it short.",
		Entries: []engine.Entry{
			{Kind: engine.KindBrief, Text: "🌙 Adding dark mode to swm.cc tonight.", At: t0, Head: "0000aaa"},
			{
				Kind:        engine.KindReply,
				Text:        "🎙️ A toggle, then a build pipeline nobody asked for 🟥",
				At:          t0.Add(25 * time.Minute),
				Head:        "e4f5a6b",
				Pundit:      "sport",
				Calls:       []engine.CommitCall{{Commit: toggle, Call: engine.CallFor}, {Commit: vite, Call: engine.CallDrift}},
				Description: "Added a theme toggle, then a Vite build pipeline.",
				Refs:        map[string]string{"markdown": "swm.cc.md#3", "thoughts": "thoughts:Qgra5yV0CQHw"},
			},
			{
				Kind:     engine.KindCheckpoint,
				Text:     "🙋 Checkpoint: rewriting the router next.",
				At:       t0.Add(30 * time.Minute),
				Head:     "e4f5a6b",
				OffBrief: true,
				Verdict:  "The router isn't dark mode.",
			},
		},
		Ended: true,
	}
}

// liveThread saves a live thread called id for a directory of its own, and
// returns the directory.
func liveThread(t *testing.T, s *Store, id string) string {
	t.Helper()
	repo := "/Users/swm/Code/" + id
	if err := s.Save(context.Background(), engine.Thread{ID: id, Repo: repo}); err != nil {
		t.Fatal(err)
	}
	return repo
}

func fixtureDraft() Draft {
	return Draft{
		ID:       "d1e2f3",
		ThreadID: "t-0001",
		Entry: engine.Entry{
			Kind:   engine.KindReply,
			Text:   "🎙️ A CSS variable! Scenes! 🏆",
			At:     t0.Add(40 * time.Minute),
			Head:   "c0ffee1",
			Pundit: "sport",
			Calls: []engine.CommitCall{{
				Commit: engine.Commit{Hash: "c0ffee1", Subject: "use a CSS variable for the background", When: t0.Add(35 * time.Minute)},
				Call:   engine.CallFor,
			}},
			Description: "Moved the background colour into a CSS variable.",
		},
		Batch: engine.Batch{
			Commits: []engine.Commit{{Hash: "c0ffee1", Subject: "use a CSS variable for the background", When: t0.Add(35 * time.Minute)}},
			Stat: []engine.FileStat{
				{Path: "assets/site.css", Added: 3, Deleted: 1},
				{Path: "assets/moon.png", Binary: true},
			},
			From: "e4f5a6b",
			To:   "c0ffee1",
		},
		Score:    "for 2 · drift 1",
		Created:  t0.Add(41 * time.Minute),
		Attempts: 2,
		OneOff:   "Be brutal about the lack of tests.",
	}
}

// fixtureDraftNoOneOff is a draft saved before drafts kept their one-off
// instruction. It still reads, with no one-off.
func fixtureDraftNoOneOff() Draft {
	d := fixtureDraft()
	d.OneOff = ""
	return d
}

// fixtureThreadWhistle is a thread with a final whistle, which keeps the draft it was
// approved from. Threads saved before that still read, as thread_v1.json shows.
func fixtureThreadWhistle() engine.Thread {
	return engine.Thread{
		ID:   "t-0002",
		Repo: "/Users/swm/Code/swm.cc",
		Entries: []engine.Entry{
			{Kind: engine.KindBrief, Text: "🌙 Adding dark mode to swm.cc tonight.", At: t0, Head: "0000aaa"},
			{Kind: engine.KindWhistle, Text: "🎙️ Dark mode was the plan ⚽", At: t0.Add(time.Hour), Head: "0000aaa", Pundit: "sport", DraftID: "d1e2f3"},
		},
	}
}

// TestFormatIsLocked checks the on-disk format against the fixtures both ways. If
// it fails because you changed the format on purpose, bump formatVersion, keep
// reading the old version and add a new fixture beside the old one.
func TestFormatIsLocked(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		encode  func() ([]byte, error)
		decode  func([]byte) (any, error)
		want    any
	}{
		{
			name:    "thread",
			fixture: "thread_v1.json",
			encode:  func() ([]byte, error) { return encodeThread(fixtureThread()) },
			decode:  func(b []byte) (any, error) { return decodeThread(b) },
			want:    fixtureThread(),
		},
		{
			name:    "thread with a final whistle",
			fixture: "thread_v1_whistle.json",
			encode:  func() ([]byte, error) { return encodeThread(fixtureThreadWhistle()) },
			decode:  func(b []byte) (any, error) { return decodeThread(b) },
			want:    fixtureThreadWhistle(),
		},
		{
			name:    "draft",
			fixture: "draft_v1.json",
			encode:  func() ([]byte, error) { return encodeDraft(fixtureDraft()) },
			decode:  func(b []byte) (any, error) { return decodeDraft(b) },
			want:    fixtureDraft(),
		},
		{
			name:    "draft saved before the one-off was kept",
			fixture: "draft_v1_no_one_off.json",
			encode:  func() ([]byte, error) { return encodeDraft(fixtureDraftNoOneOff()) },
			decode:  func(b []byte) (any, error) { return decodeDraft(b) },
			want:    fixtureDraftNoOneOff(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", tt.fixture))
			if err != nil {
				t.Fatal(err)
			}
			got, err := tt.encode()
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("encoding no longer matches testdata/%s:\n%s", tt.fixture, got)
			}
			decoded, err := tt.decode(want)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded, tt.want) {
				t.Errorf("decoding testdata/%s:\n got %#v\nwant %#v", tt.fixture, decoded, tt.want)
			}
		})
	}
}

// TestFormatCoversEngineTypes fails when an engine type gains or loses a field, so
// the format in format.go is updated to match instead of silently dropping it.
func TestFormatCoversEngineTypes(t *testing.T) {
	tests := []struct {
		typ  any
		want string
	}{
		{engine.Thread{}, "ID Repo Space Pundit Outlets Instruction Entries Ended"},
		{engine.Entry{}, "Kind Text At Head Pundit Calls Description OffBrief Verdict DraftID Refs"},
		{engine.CommitCall{}, "Commit Call"},
		{engine.Commit{}, "Hash Subject When"},
		{engine.FileStat{}, "Path Added Deleted Binary"},
		// Files is left out on purpose: only the prompts need it, and they read git.
		{engine.Batch{}, "Commits Stat Files From To"},
	}
	for _, tt := range tests {
		typ := reflect.TypeOf(tt.typ)
		t.Run(typ.Name(), func(t *testing.T) {
			var names []string
			for i := 0; i < typ.NumField(); i++ {
				names = append(names, typ.Field(i).Name)
			}
			if got := strings.Join(names, " "); got != tt.want {
				t.Errorf("engine.%s fields are now %q, the store maps %q. Update format.go and the fixtures",
					typ.Name(), got, tt.want)
			}
		})
	}
}

func TestDecodeRefuses(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{"a newer format", `{"version": 2, "id": "x"}`, "newer pundit"},
		{"no version", `{"id": "x"}`, "no format version"},
		{"not JSON", `🎙️`, "not a pundit file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := decodeThread([]byte(tt.data)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("decodeThread: err = %v, want it to mention %q", err, tt.want)
			}
			if _, err := decodeDraft([]byte(tt.data)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("decodeDraft: err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func openStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func TestThreads(t *testing.T) {
	ctx := context.Background()
	s, root := openStore(t)
	want := fixtureThread()

	if _, found, err := s.Load(ctx, want.Repo); err != nil || found {
		t.Fatalf("Load before Save: found %v, err %v", found, err)
	}
	if err := s.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.Load(ctx, want.Repo+"/")
	if err != nil || !found {
		t.Fatalf("Load after Save with a trailing slash: found %v, err %v", found, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load:\n got %#v\nwant %#v", got, want)
	}

	other, found, err := s.Load(ctx, "/Users/swm/Code/somewhere-else")
	if err != nil || found {
		t.Errorf("another Space sees a thread: %#v, err %v", other, err)
	}

	checkPerms(t, root)
}

func TestUpdate(t *testing.T) {
	ctx := context.Background()
	s, _ := openStore(t)
	repo := "/Users/swm/Code/herdr-pundit"

	got, err := s.Update(ctx, repo, func(th *engine.Thread) error {
		if th.ID != "" || th.Repo != repo {
			t.Errorf("a new thread should come in empty with Repo set, got %#v", th)
		}
		th.ID = "t-1"
		th.Entries = append(th.Entries, engine.Entry{Kind: engine.KindBrief, Text: "Ship it", At: t0})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "t-1" || len(got.Entries) != 1 {
		t.Errorf("Update returned %#v", got)
	}

	boom := errors.New("changed my mind")
	if _, err := s.Update(ctx, repo, func(th *engine.Thread) error {
		th.Ended = true
		return boom
	}); !errors.Is(err, boom) {
		t.Errorf("err = %v, want fn's error", err)
	}
	if th, _, _ := s.Load(ctx, repo); th.Ended {
		t.Error("a failed Update was saved")
	}

	if _, err := s.Update(ctx, repo, func(th *engine.Thread) error {
		th.Repo = "/elsewhere"
		return nil
	}); err == nil {
		t.Error("Update let fn move the thread to another directory")
	}
}

// TestUpdateIsSerialised runs many Updates at once. Without the lock, appends are
// lost when two load the same version and both save.
func TestUpdateIsSerialised(t *testing.T) {
	ctx := context.Background()
	s, _ := openStore(t)
	repo := "/Users/swm/Code/busy"
	const n = 20

	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A second Store on the same root, like a second popup.
			other, err := Open(s.root)
			if err != nil {
				errs <- err
				return
			}
			_, err = other.Update(ctx, repo, func(th *engine.Thread) error {
				th.Entries = append(th.Entries, engine.Entry{Kind: engine.KindCheckpoint, Text: fmt.Sprint(i), At: t0})
				return nil
			})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	th, _, err := s.Load(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(th.Entries) != n {
		t.Errorf("got %d entries, want %d: updates were lost", len(th.Entries), n)
	}
}

func TestLockHonoursContext(t *testing.T) {
	s, _ := openStore(t)
	repo := "/Users/swm/Code/locked"
	held, err := lock(context.Background(), s.threadLock(repo), exclusive)
	if err != nil {
		t.Fatal(err)
	}
	defer held.unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := s.Load(ctx, repo); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Load while locked: err = %v, want the context's deadline", err)
	}
}

func TestPostLock(t *testing.T) {
	s, _ := openStore(t)
	repo := "/Users/swm/Code/posting"
	release, err := s.PostLock(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.PostLock(ctx, repo); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second PostLock while held: err = %v, want the context's deadline", err)
	}
	if _, _, err := s.Load(ctx, repo); err != nil {
		t.Errorf("loading the thread mustn't wait for posting: %v", err)
	}

	release()
	again, err := s.PostLock(context.Background(), repo)
	if err != nil {
		t.Fatalf("PostLock after letting go: %v", err)
	}
	again()
	if _, err := s.PostLock(context.Background(), ""); err == nil {
		t.Error("PostLock with no Space directory should fail")
	}
}

func TestDrafts(t *testing.T) {
	ctx := context.Background()
	s, root := openStore(t)

	if ds, err := s.Drafts(ctx, "t-0001"); err != nil || len(ds) != 0 {
		t.Fatalf("Drafts before any: %v, %v", ds, err)
	}

	repo := liveThread(t, s, "t-0001")
	later := fixtureDraft()
	saved, err := s.SaveDraft(ctx, repo, later)
	if err != nil {
		t.Fatal(err)
	}
	earlier := fixtureDraft()
	earlier.ID = ""
	earlier.Created = t0
	earlier.Attempts = 1
	earlier, err = s.SaveDraft(ctx, repo, earlier)
	if err != nil {
		t.Fatal(err)
	}
	if earlier.ID == "" {
		t.Fatal("SaveDraft didn't fill in the ID")
	}
	if _, err := s.SaveDraft(ctx, liveThread(t, s, "t-0002"), Draft{ThreadID: "t-0002", ID: "elsewhere", Created: t0}); err != nil {
		t.Fatal(err)
	}

	got, err := s.Drafts(ctx, "t-0001")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []Draft{earlier, saved}) {
		t.Errorf("Drafts, oldest first:\n got %#v\nwant %#v", got, []Draft{earlier, saved})
	}

	if err := s.DeleteDraft(ctx, "t-0001", earlier.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraft(ctx, "t-0001", earlier.ID); err != nil {
		t.Errorf("deleting twice: %v", err)
	}
	got, err = s.Drafts(ctx, "t-0001")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != saved.ID {
		t.Errorf("after delete: %#v", got)
	}

	checkPerms(t, root)
}

func TestDraftIDsArePlainNames(t *testing.T) {
	ctx := context.Background()
	s, _ := openStore(t)
	repo := liveThread(t, s, "t")
	for _, id := range []string{"../escape", "a/b", ".hidden", strings.Repeat("x", 65)} {
		if _, err := s.SaveDraft(ctx, repo, Draft{ID: id, ThreadID: "t"}); err == nil {
			t.Errorf("SaveDraft accepted ID %q", id)
		}
		if err := s.DeleteDraft(ctx, "t", id); err == nil {
			t.Errorf("DeleteDraft accepted ID %q", id)
		}
	}
	if _, err := s.SaveDraft(ctx, repo, Draft{ID: "ok"}); err == nil {
		t.Error("SaveDraft accepted a draft with no thread")
	}
}

func TestRefusesEmptyKeys(t *testing.T) {
	ctx := context.Background()
	s, _ := openStore(t)
	if _, err := Open(""); err == nil {
		t.Error("Open accepted no root")
	}
	if err := s.Save(ctx, engine.Thread{ID: "x"}); err == nil {
		t.Error("Save accepted a thread with no Repo")
	}
	if _, _, err := s.Load(ctx, ""); err == nil {
		t.Error("Load accepted no Repo")
	}
	if _, err := s.Update(ctx, "", func(*engine.Thread) error { return nil }); err == nil {
		t.Error("Update accepted no Repo")
	}
}

func TestDeleteThread(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		// id is the thread ID the delete asks for.
		id      string
		save    bool
		wantErr error
		// gone is whether the thread and its drafts should be gone afterwards.
		gone bool
	}{
		{name: "the saved thread goes with its drafts", id: "t-0001", save: true, gone: true},
		{name: "a thread started since is left alone", id: "t-0000", save: true, wantErr: ErrThreadChanged},
		{name: "no thread at all is refused", id: "t-0001", wantErr: ErrThreadChanged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := openStore(t)
			th := fixtureThread()
			th.Ended = false
			if tt.save {
				if err := s.Save(ctx, th); err != nil {
					t.Fatal(err)
				}
				if _, err := s.SaveDraft(ctx, th.Repo, fixtureDraft()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.SaveDraft(ctx, liveThread(t, s, "t-0002"), Draft{ThreadID: "t-0002", ID: "elsewhere", Created: t0}); err != nil {
				t.Fatal(err)
			}

			err := s.DeleteThread(ctx, th.Repo, tt.id)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			_, found, err := s.Load(ctx, th.Repo)
			if err != nil {
				t.Fatal(err)
			}
			ds, err := s.Drafts(ctx, th.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tt.gone && (found || len(ds) != 0) {
				t.Errorf("after delete: thread found %v, %d drafts, want neither", found, len(ds))
			}
			if !tt.gone && tt.save && (!found || len(ds) != 1) {
				t.Errorf("a refused delete changed things: thread found %v, %d drafts", found, len(ds))
			}
			if got, _ := s.Drafts(ctx, "t-0002"); len(got) != 1 {
				t.Errorf("another thread's drafts went too: %v", got)
			}
		})
	}
}

// TestDeleteThreadWaitsForUpdate deletes while Updates run. Each Update sees
// the whole thread or none of it, and nothing it saves brings the thread back.
func TestDeleteThreadWaitsForUpdate(t *testing.T) {
	ctx := context.Background()
	s, _ := openStore(t)
	th := fixtureThread()
	th.Ended = false
	if err := s.Save(ctx, th); err != nil {
		t.Fatal(err)
	}
	gone := errors.New("gone")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Update(ctx, th.Repo, func(got *engine.Thread) error {
				if got.ID == "" {
					return gone
				}
				if got.ID != th.ID || len(got.Entries) < len(th.Entries) {
					t.Errorf("Update saw half a thread: %#v", got)
				}
				got.Entries = append(got.Entries, engine.Entry{Kind: engine.KindCheckpoint, Text: "more", At: t0})
				return nil
			})
			if err != nil && !errors.Is(err, gone) {
				t.Error(err)
			}
		}()
	}
	if err := s.DeleteThread(ctx, th.Repo, th.ID); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if _, found, err := s.Load(ctx, th.Repo); err != nil || found {
		t.Errorf("after delete: found %v, err %v", found, err)
	}
}

// TestSaveDraftNeedsItsThread saves a draft after its thread went. Nothing may be
// left behind, not even a folder.
func TestSaveDraftNeedsItsThread(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		// gone is what happened to the thread while the draft was being written.
		gone func(s *Store, repo string) error
	}{
		{name: "the thread was discarded", gone: func(s *Store, repo string) error {
			return s.DeleteThread(ctx, repo, "t-0001")
		}},
		{name: "the thread ended", gone: func(s *Store, repo string) error {
			return s.Save(ctx, engine.Thread{ID: "t-0001", Repo: repo, Ended: true})
		}},
		{name: "another thread started since", gone: func(s *Store, repo string) error {
			return s.Save(ctx, engine.Thread{ID: "t-0009", Repo: repo})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, root := openStore(t)
			repo := liveThread(t, s, "t-0001")
			if err := tt.gone(s, repo); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveDraft(ctx, repo, fixtureDraft()); !errors.Is(err, ErrThreadChanged) {
				t.Errorf("err = %v, want ErrThreadChanged", err)
			}
			wantNoDraftFolders(t, root)
		})
	}
}

// TestDeletingDraftsLeavesNothing races saves, reads and deletes against a
// thread's drafts going for good. Whichever lands last, no folder or lock is left.
func TestDeletingDraftsLeavesNothing(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		remove func(s *Store, repo string) error
	}{
		{name: "discard", remove: func(s *Store, repo string) error { return s.DeleteThread(ctx, repo, "t-0001") }},
		{name: "end", remove: func(s *Store, repo string) error {
			if err := s.Save(ctx, engine.Thread{ID: "t-0001", Repo: repo, Ended: true}); err != nil {
				return err
			}
			return s.DeleteDrafts(ctx, repo, "t-0001")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 10 {
				s, root := openStore(t)
				repo := liveThread(t, s, "t-0001")
				if _, err := s.SaveDraft(ctx, repo, fixtureDraft()); err != nil {
					t.Fatal(err)
				}
				var wg sync.WaitGroup
				for i := range 4 {
					wg.Go(func() {
						d := fixtureDraft()
						d.ID = fmt.Sprintf("racer-%d", i)
						if _, err := s.SaveDraft(ctx, repo, d); err != nil && !errors.Is(err, ErrThreadChanged) {
							t.Errorf("saving: %v", err)
						}
						if _, err := s.Drafts(ctx, "t-0001"); err != nil {
							t.Errorf("listing: %v", err)
						}
						if err := s.DeleteDraft(ctx, "t-0001", d.ID); err != nil {
							t.Errorf("deleting: %v", err)
						}
					})
				}
				if err := tt.remove(s, repo); err != nil {
					t.Error(err)
				}
				wg.Wait()
				wantNoDraftFolders(t, root)
			}
		})
	}
}

// TestDeleteDraftsWithoutTheLockFile deletes from a folder whose lock file has
// gone, after a crash or by hand.
func TestDeleteDraftsWithoutTheLockFile(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		draft bool
	}{
		{name: "only the empty folder is left"},
		{name: "a draft is still in it", draft: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, root := openStore(t)
			repo := liveThread(t, s, "t-0001")
			d, err := s.SaveDraft(ctx, repo, fixtureDraft())
			if err != nil {
				t.Fatal(err)
			}
			if !tt.draft {
				if err := s.DeleteDraft(ctx, "t-0001", d.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Remove(filepath.Join(s.draftDir("t-0001"), ".lock")); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteDrafts(ctx, repo, "t-0001"); err != nil {
				t.Fatal(err)
			}
			wantNoDraftFolders(t, root)
		})
	}
}

// TestLockOnADeletedFile deletes a lock file while something waits for it. The
// waiter must not end up holding a lock nobody else can see.
func TestLockOnADeletedFile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), ".lock")
	held, err := lock(ctx, path, exclusive)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		l, err := lockExisting(ctx, path, shared)
		if err == nil {
			l.unlock()
		}
		got <- err
	}()
	// Long enough for the waiter to open the file. If it's late it finds no file,
	// which is the same answer, so this can't fail by being slow.
	time.Sleep(20 * lockPoll)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	held.unlock()
	if err := <-got; !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want ErrNotExist", err)
	}
}

func wantNoDraftFolders(t *testing.T, root string) {
	t.Helper()
	left, err := os.ReadDir(filepath.Join(root, "drafts"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("left behind in drafts: %v", left)
	}
}

// checkPerms makes sure nothing under root is readable by anyone else, and no
// temp files were left behind.
func checkPerms(t *testing.T, root string) {
	t.Helper()
	var seen []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		want := os.FileMode(filePerm)
		if d.IsDir() {
			want = dirPerm
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s is %o, want %o", path, got, want)
		}
		if strings.HasPrefix(d.Name(), ".tmp-") {
			t.Errorf("temp file left behind: %s", path)
		}
		seen = append(seen, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(seen)
	if len(seen) < 3 {
		t.Errorf("expected files under %s, saw %v", root, seen)
	}
}

func TestSameRepo(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	real, link, other := filepath.Join(dir, "real"), filepath.Join(dir, "link"), filepath.Join(dir, "other")
	for _, d := range []string{real, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "threads", "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	check := func(when, repo, want string) {
		t.Helper()
		if got, err := s.SameRepo(ctx, repo); err != nil || got != want {
			t.Errorf("%s: SameRepo(%s) = %q, %v, want %q", when, repo, got, err, want)
		}
	}
	check("with no threads", real, "")
	th := engine.Thread{ID: "t", Repo: link}
	if err := s.Save(ctx, th); err != nil {
		t.Fatal(err)
	}
	check("the same place by another path", real, link)
	check("the path it was saved for", link, "")
	check("somewhere else", other, "")
	th.Ended = true
	if err := s.Save(ctx, th); err != nil {
		t.Fatal(err)
	}
	check("once it has ended", real, "")
}
