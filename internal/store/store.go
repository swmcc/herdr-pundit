// Package store keeps thread state and drafts on disk, under the plugin's state
// directory (herdr passes it as HERDR_PLUGIN_STATE_DIR).
//
// Threads are keyed by the Space's directory, because herdr's Space IDs don't
// survive a restart. Each thread is one JSON file named after a hash of that
// directory. Drafts live in a directory per thread.
//
// Two popups can run at once, so every write is atomic (a temp file in the same
// directory, fsync, rename) and every read and write holds a file lock. Use Update
// to change a thread: it holds the lock across the load, the change and the save.
//
// The files have their own versioned format, mapped to and from the engine's
// types in format.go, so renaming an engine field can't silently break a saved
// thread.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

// Draft is a reply waiting for a keypress. Nothing posts until you approve it.
type Draft struct {
	// ID is unique within the thread. SaveDraft fills it in if it's empty.
	ID       string
	ThreadID string
	// Entry is the reply as it will go into the thread.
	Entry engine.Entry
	// Batch is the work the reply is about. Its To becomes the thread's head when
	// the draft is approved. For a final whistle it's the work the verdict leaves
	// out, because nothing has called it yet, and the head stays put.
	Batch engine.Batch
	// Score is the drift score line shown beside the draft.
	Score   string
	Created time.Time
	// Attempts is how many times the model was asked for this draft.
	Attempts int
	// OneOff is the instruction this reply alone was asked for, so trying again
	// asks for it too. A standing instruction lives on the thread instead.
	OneOff string
}

// Store is thread state and drafts under one root directory.
type Store struct {
	root string
}

// Open returns a store rooted at root, creating its directories if need be.
func Open(root string) (*Store, error) {
	if root == "" {
		return nil, errors.New("opening the store: no state directory")
	}
	for _, dir := range []string{root, filepath.Join(root, "threads"), filepath.Join(root, "drafts")} {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			return nil, fmt.Errorf("opening the store: %w", err)
		}
	}
	// MkdirAll leaves an existing directory alone, so tighten our own two.
	for _, dir := range []string{filepath.Join(root, "threads"), filepath.Join(root, "drafts")} {
		if err := os.Chmod(dir, dirPerm); err != nil {
			return nil, fmt.Errorf("opening the store: %w", err)
		}
	}
	return &Store{root: root}, nil
}

// Key is the file name stem for a Space's directory. The directory is cleaned
// first, so "/a/b/" and "/a/b" are the same thread.
func Key(repo string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(repo)))
	return hex.EncodeToString(sum[:16])
}

func (s *Store) threadPath(repo string) string {
	return filepath.Join(s.root, "threads", Key(repo)+".json")
}

func (s *Store) threadLock(repo string) string {
	return filepath.Join(s.root, "threads", Key(repo)+".lock")
}

// Load returns the thread for a Space's directory, and false if there isn't one.
func (s *Store) Load(ctx context.Context, repo string) (engine.Thread, bool, error) {
	if repo == "" {
		return engine.Thread{}, false, errors.New("loading a thread: no Space directory")
	}
	l, err := lock(ctx, s.threadLock(repo), shared)
	if err != nil {
		return engine.Thread{}, false, fmt.Errorf("loading the thread for %s: %w", repo, err)
	}
	defer l.unlock()
	return s.load(repo)
}

func (s *Store) load(repo string) (engine.Thread, bool, error) {
	data, err := os.ReadFile(s.threadPath(repo))
	if errors.Is(err, fs.ErrNotExist) {
		return engine.Thread{}, false, nil
	}
	if err != nil {
		return engine.Thread{}, false, fmt.Errorf("loading the thread for %s: %w", repo, err)
	}
	t, err := decodeThread(data)
	if err != nil {
		return engine.Thread{}, false, fmt.Errorf("loading the thread for %s: %w", repo, err)
	}
	return t, true, nil
}

// SameRepo is the directory a live thread was saved for that is the same place as
// repo by another path, such as through a symlink, or "" if there isn't one.
// Threads are keyed by the path as it was given, and a terminal and herdr can give
// different ones.
func (s *Store) SameRepo(ctx context.Context, repo string) (string, error) {
	want, err := os.Stat(repo)
	if err != nil {
		return "", fmt.Errorf("looking for a thread on %s: %w", repo, err)
	}
	files, err := filepath.Glob(filepath.Join(s.root, "threads", "*.json"))
	if err != nil {
		return "", fmt.Errorf("looking for a thread on %s: %w", repo, err)
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		// Files are replaced whole, so this can't see half of one. One that can't be
		// read is some other Space's problem.
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		t, err := decodeThread(data)
		if err != nil || t.Ended || t.ID == "" || Key(t.Repo) == Key(repo) {
			continue
		}
		if got, err := os.Stat(t.Repo); err == nil && os.SameFile(want, got) {
			return t.Repo, nil
		}
	}
	return "", nil
}

// Save writes a thread, replacing whatever was saved for its directory. Prefer
// Update when the change depends on what's already there.
func (s *Store) Save(ctx context.Context, t engine.Thread) error {
	if t.Repo == "" {
		return errors.New("saving a thread: no Space directory")
	}
	l, err := lock(ctx, s.threadLock(t.Repo), exclusive)
	if err != nil {
		return fmt.Errorf("saving the thread for %s: %w", t.Repo, err)
	}
	defer l.unlock()
	return s.save(t)
}

func (s *Store) save(t engine.Thread) error {
	data, err := encodeThread(t)
	if err != nil {
		return fmt.Errorf("saving the thread for %s: %w", t.Repo, err)
	}
	if err := writeAtomic(s.threadPath(t.Repo), data); err != nil {
		return fmt.Errorf("saving the thread for %s: %w", t.Repo, err)
	}
	return nil
}

// Update loads the thread for repo, lets fn change it and saves it, holding the
// lock throughout so two popups can't clobber each other. If there's no thread yet
// fn gets an empty one with Repo set and ID empty. If fn returns an error nothing
// is saved. It returns the thread as saved.
func (s *Store) Update(ctx context.Context, repo string, fn func(*engine.Thread) error) (engine.Thread, error) {
	if repo == "" {
		return engine.Thread{}, errors.New("updating a thread: no Space directory")
	}
	l, err := lock(ctx, s.threadLock(repo), exclusive)
	if err != nil {
		return engine.Thread{}, fmt.Errorf("updating the thread for %s: %w", repo, err)
	}
	defer l.unlock()

	t, found, err := s.load(repo)
	if err != nil {
		return engine.Thread{}, err
	}
	if !found {
		t = engine.Thread{Repo: repo}
	}
	if err := fn(&t); err != nil {
		return engine.Thread{}, err
	}
	if filepath.Clean(t.Repo) != filepath.Clean(repo) {
		return engine.Thread{}, fmt.Errorf("updating the thread for %s: the change moved it to %s", repo, t.Repo)
	}
	if err := s.save(t); err != nil {
		return engine.Thread{}, err
	}
	return t, nil
}

// ErrThreadChanged means the thread saved for a Space isn't the live one a delete
// or a draft was for: it ended, was discarded or another one started, in another
// popup.
var ErrThreadChanged = errors.New("the thread changed in another popup")

// DeleteThread deletes the thread saved for repo and all its drafts, as if it
// never started. id must be the saved thread's ID, so a thread started in
// another popup since is never deleted by mistake. It holds the thread's lock
// throughout, so an Update waiting on it sees no thread at all.
//
// The drafts go first and the thread file last. A crash in between leaves the
// thread with fewer drafts, and deleting it again finishes the job.
func (s *Store) DeleteThread(ctx context.Context, repo, id string) error {
	if repo == "" || id == "" {
		return errors.New("deleting a thread: no Space directory or thread ID")
	}
	l, err := lock(ctx, s.threadLock(repo), exclusive)
	if err != nil {
		return fmt.Errorf("deleting the thread for %s: %w", repo, err)
	}
	defer l.unlock()

	t, found, err := s.load(repo)
	if err != nil {
		return err
	}
	if !found || t.ID != id {
		return fmt.Errorf("deleting thread %s: %w", id, ErrThreadChanged)
	}
	if err := s.deleteDrafts(ctx, id); err != nil {
		return fmt.Errorf("deleting thread %s: %w", id, err)
	}
	if err := os.Remove(s.threadPath(repo)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting thread %s: %w", id, err)
	}
	return syncDir(filepath.Dir(s.threadPath(repo)))
}

// DeleteDrafts removes every draft a thread has, and the folder they were in. It
// holds the thread's lock, so a draft being saved lands before it and goes too, or
// comes after and has to pass SaveDraft's check on the thread.
func (s *Store) DeleteDrafts(ctx context.Context, repo, threadID string) error {
	if repo == "" || threadID == "" {
		return errors.New("deleting drafts: no Space directory or thread ID")
	}
	l, err := lock(ctx, s.threadLock(repo), exclusive)
	if err != nil {
		return fmt.Errorf("deleting the drafts for %s: %w", repo, err)
	}
	defer l.unlock()
	return s.deleteDrafts(ctx, threadID)
}

// deleteDrafts is DeleteDrafts for a caller that holds the thread's lock. The
// drafts' own lock file goes last but for the folder. Anyone waiting on it finds
// it gone, and only a caller holding the thread's lock makes a new one.
func (s *Store) deleteDrafts(ctx context.Context, threadID string) error {
	dir := s.draftDir(threadID)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	l, err := lock(ctx, filepath.Join(dir, ".lock"), exclusive)
	if err != nil {
		return fmt.Errorf("deleting the drafts: %w", err)
	}
	defer l.unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("deleting the drafts: %w", err)
	}
	for _, e := range entries {
		if e.Name() == ".lock" {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("deleting the drafts: %w", err)
		}
	}
	for _, path := range []string{filepath.Join(dir, ".lock"), dir} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("deleting the drafts: %w", err)
		}
	}
	return syncDir(filepath.Dir(dir))
}

// PostLock is held while a thread's entries are posted to its outlets, so two
// popups never post the same entry twice. It's separate from the thread's own
// lock, because posting is slow and loading the thread mustn't wait for it. Call
// the returned func to let go.
func (s *Store) PostLock(ctx context.Context, repo string) (func(), error) {
	if repo == "" {
		return nil, errors.New("waiting to post: no Space directory")
	}
	l, err := lock(ctx, filepath.Join(s.root, "threads", Key(repo)+".post.lock"), exclusive)
	if err != nil {
		return nil, fmt.Errorf("waiting to post for %s: %w", repo, err)
	}
	return l.unlock, nil
}

// safeID is what a draft ID may look like, so it's always a plain file name.
var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (s *Store) draftDir(threadID string) string {
	sum := sha256.Sum256([]byte(threadID))
	return filepath.Join(s.root, "drafts", hex.EncodeToString(sum[:16]))
}

// SaveDraft writes a draft for the live thread saved for repo, filling in its ID
// if it's empty, and returns it. If that thread has ended or gone, or another one
// has started, nothing is saved and the error is ErrThreadChanged. It holds the
// thread's lock throughout, so the thread can't go between the check and the write.
func (s *Store) SaveDraft(ctx context.Context, repo string, d Draft) (Draft, error) {
	if repo == "" || d.ThreadID == "" {
		return Draft{}, errors.New("saving a draft: no Space directory or thread ID")
	}
	if d.ID == "" {
		id, err := newID()
		if err != nil {
			return Draft{}, fmt.Errorf("saving a draft: %w", err)
		}
		d.ID = id
	}
	if !safeID.MatchString(d.ID) {
		return Draft{}, fmt.Errorf("saving a draft: %q is not a valid draft ID", d.ID)
	}
	tl, err := lock(ctx, s.threadLock(repo), shared)
	if err != nil {
		return Draft{}, fmt.Errorf("saving draft %s: %w", d.ID, err)
	}
	defer tl.unlock()
	t, found, err := s.load(repo)
	if err != nil {
		return Draft{}, fmt.Errorf("saving draft %s: %w", d.ID, err)
	}
	if !found || t.ID != d.ThreadID || t.Ended {
		return Draft{}, fmt.Errorf("saving draft %s: %w", d.ID, ErrThreadChanged)
	}

	dir := s.draftDir(d.ThreadID)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return Draft{}, fmt.Errorf("saving draft %s: %w", d.ID, err)
	}
	l, err := lock(ctx, filepath.Join(dir, ".lock"), exclusive)
	if err != nil {
		return Draft{}, fmt.Errorf("saving draft %s: %w", d.ID, err)
	}
	defer l.unlock()

	data, err := encodeDraft(d)
	if err != nil {
		return Draft{}, fmt.Errorf("saving draft %s: %w", d.ID, err)
	}
	if err := writeAtomic(filepath.Join(dir, d.ID+".json"), data); err != nil {
		return Draft{}, fmt.Errorf("saving draft %s: %w", d.ID, err)
	}
	return d, nil
}

// Drafts returns a thread's drafts, oldest first.
func (s *Store) Drafts(ctx context.Context, threadID string) ([]Draft, error) {
	dir := s.draftDir(threadID)
	l, err := lockExisting(ctx, filepath.Join(dir, ".lock"), shared)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing drafts for thread %s: %w", threadID, err)
	}
	defer l.unlock()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("listing drafts for thread %s: %w", threadID, err)
	}
	var drafts []Draft
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("reading draft %s: %w", name, err)
		}
		d, err := decodeDraft(data)
		if err != nil {
			return nil, fmt.Errorf("reading draft %s: %w", name, err)
		}
		drafts = append(drafts, d)
	}
	sort.SliceStable(drafts, func(i, j int) bool {
		if !drafts[i].Created.Equal(drafts[j].Created) {
			return drafts[i].Created.Before(drafts[j].Created)
		}
		return drafts[i].ID < drafts[j].ID
	})
	return drafts, nil
}

// DeleteDraft removes a draft. Deleting one that's already gone is not an error,
// since two popups may both bin it.
func (s *Store) DeleteDraft(ctx context.Context, threadID, id string) error {
	if !safeID.MatchString(id) {
		return fmt.Errorf("deleting a draft: %q is not a valid draft ID", id)
	}
	dir := s.draftDir(threadID)
	l, err := lockExisting(ctx, filepath.Join(dir, ".lock"), exclusive)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deleting draft %s: %w", id, err)
	}
	defer l.unlock()
	if err := os.Remove(filepath.Join(dir, id+".json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting draft %s: %w", id, err)
	}
	return syncDir(dir)
}

// writeAtomic replaces path with data so a reader sees the old file or the new
// one, never half of either, even after a crash.
func writeAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(filePerm); err != nil {
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

// syncDir makes a rename or a removal in dir durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func marshal(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
