package gitlog

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// repo is a throwaway git repository with a fixed author and clock, so hashes and
// times are the same on every run.
type repo struct {
	t   *testing.T
	dir string
	// tick moves the clock on a minute per commit.
	tick int
}

var epoch = time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)

func newRepo(t *testing.T) *repo {
	t.Helper()
	// Keep the developer's own git config out of it.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Pundit Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Pundit Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{t: t, dir: dir}
	r.git("init", "--quiet", "--initial-branch=main")
	// Belt and braces: never commit anywhere but the throwaway repo. Run from a git
	// hook, GIT_DIR would otherwise point these commands at the real one.
	if top := r.git("rev-parse", "--show-toplevel"); top != dir {
		t.Fatalf("git is using %s, not the throwaway repo %s", top, dir)
	}
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	when := epoch.Add(time.Duration(r.tick) * time.Minute).Format(time.RFC3339)
	cmd.Env = append(Env(os.Environ()), "GIT_AUTHOR_DATE="+when, "GIT_COMMITTER_DATE="+when)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// commit stages everything and commits it, returning the full hash.
func (r *repo) commit(subject string) string {
	r.t.Helper()
	return r.commitBody(subject, "A body the pundit must never see.")
}

// commitBody is commit with a body of your own.
func (r *repo) commitBody(subject, body string) string {
	r.t.Helper()
	r.tick++
	r.git("add", "-A")
	r.git("commit", "--quiet", "--allow-empty", "-m", subject, "-m", body)
	return r.git("rev-parse", "HEAD")
}

func (r *repo) shortHash(rev string) string {
	r.t.Helper()
	return r.git("rev-parse", "--short", rev)
}

func at(minute int) time.Time { return epoch.Add(time.Duration(minute) * time.Minute) }

func TestSince(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	r.write("README.md", "hello\n")
	base := r.commit("Initial commit")

	r.write("theme.css", "body { color: black; }\nnav {}\n")
	toggle := r.commit("add theme toggle")
	r.write("theme.css", "body { color: white; }\nnav {}\n")
	r.write("logo.png", "\x89PNG\x00\x01\x02binary")
	r.write("ünïcode name.txt", "one\n")
	colours := r.commit("swap colours, and a\ttab")

	got, err := Since(ctx, r.dir, base)
	if err != nil {
		t.Fatal(err)
	}
	want := engine.Batch{
		From: base,
		To:   colours,
		Commits: []engine.Commit{
			{Hash: r.shortHash(toggle), Subject: "add theme toggle", When: at(2)},
			{Hash: r.shortHash(colours), Subject: "swap colours, and a\ttab", When: at(3)},
		},
		Stat: []engine.FileStat{
			{Path: "logo.png", Binary: true},
			{Path: "theme.css", Added: 2},
			{Path: "ünïcode name.txt", Added: 1},
		},
		Files: map[string][]engine.FileStat{
			r.shortHash(toggle): {{Path: "theme.css", Added: 2}},
			r.shortHash(colours): {
				{Path: "logo.png", Binary: true},
				{Path: "theme.css", Added: 1, Deleted: 1},
				{Path: "ünïcode name.txt", Added: 1},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Since:\n got %#v\nwant %#v", got, want)
	}
	for _, c := range got.Commits {
		if strings.Contains(c.Subject, "body") {
			t.Errorf("commit %s carries its body: %q", c.Hash, c.Subject)
		}
	}
}

func TestSinceCases(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string
		// build makes the repo and returns the from to ask for.
		build func(r *repo) string
		check func(t *testing.T, r *repo, b engine.Batch)
	}{
		{
			name: "nothing new since from gives an empty batch",
			build: func(r *repo) string {
				r.write("a.txt", "a\n")
				return r.commit("one")
			},
			check: func(t *testing.T, r *repo, b engine.Batch) {
				if !b.Empty() || len(b.Stat) != 0 {
					t.Errorf("want an empty batch, got %#v", b)
				}
				if b.To != b.From {
					t.Errorf("To = %s, want From %s", b.To, b.From)
				}
			},
		},
		{
			name: "empty from covers everything since the first commit",
			build: func(r *repo) string {
				r.write("a.txt", "a\nb\n")
				r.commit("one")
				r.write("a.txt", "a\n")
				r.commit("two")
				return ""
			},
			check: func(t *testing.T, r *repo, b engine.Batch) {
				if subjects(b) != "one|two" {
					t.Errorf("subjects = %s", subjects(b))
				}
				want := []engine.FileStat{{Path: "a.txt", Added: 1}}
				if !reflect.DeepEqual(b.Stat, want) {
					t.Errorf("stat = %#v, want %#v", b.Stat, want)
				}
			},
		},
		{
			name: "a rename is reported under its new path",
			build: func(r *repo) string {
				r.write("old.txt", "same\ncontent\nhere\n")
				from := r.commit("start")
				r.git("mv", "old.txt", "new.txt")
				r.commit("rename")
				return from
			},
			check: func(t *testing.T, r *repo, b engine.Batch) {
				want := []engine.FileStat{{Path: "new.txt"}}
				if !reflect.DeepEqual(b.Stat, want) {
					t.Errorf("stat = %#v, want %#v", b.Stat, want)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRepo(t)
			from := tt.build(r)
			b, err := Since(ctx, r.dir, from)
			if err != nil {
				t.Fatal(err)
			}
			if b.From != from {
				t.Errorf("From = %q, want %q", b.From, from)
			}
			if head := r.git("rev-parse", "HEAD"); b.To != head {
				t.Errorf("To = %q, want HEAD %q", b.To, head)
			}
			tt.check(t, r, b)
		})
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name  string
		build func(r *repo) (dir, from string)
		check func(t *testing.T, err error)
	}{
		{
			name: "not a git repository",
			build: func(r *repo) (string, string) {
				return t.TempDir(), ""
			},
			check: wantIs(ErrNotRepo),
		},
		{
			name: "a repository with no commits",
			build: func(r *repo) (string, string) {
				return r.dir, ""
			},
			check: wantIs(ErrNoCommits),
		},
		{
			name: "from was amended away",
			build: func(r *repo) (string, string) {
				r.write("a.txt", "a\n")
				r.commit("one")
				r.write("b.txt", "b\n")
				from := r.commit("two")
				r.tick++
				r.git("commit", "--quiet", "--amend", "-m", "two, amended")
				return r.dir, from
			},
			check: wantUnreachable,
		},
		{
			name: "from does not exist at all",
			build: func(r *repo) (string, string) {
				r.write("a.txt", "a\n")
				r.commit("one")
				return r.dir, strings.Repeat("0", 39) + "1"
			},
			check: wantUnreachable,
		},
		{
			name: "from that looks like an option is refused",
			build: func(r *repo) (string, string) {
				r.write("a.txt", "a\n")
				r.commit("one")
				return r.dir, "--output=/tmp/nope"
			},
			check: func(t *testing.T, err error) {
				if err == nil {
					t.Fatal("want an error")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, from := tt.build(newRepo(t))
			_, err := Since(ctx, dir, from)
			tt.check(t, err)
		})
	}
}

func TestHead(t *testing.T) {
	r := newRepo(t)
	if _, err := Head(context.Background(), r.dir); !errors.Is(err, ErrNoCommits) {
		t.Fatalf("Head on an empty repo: %v, want ErrNoCommits", err)
	}
	want := r.commit("one")
	got, err := Head(context.Background(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("Head = %s, want %s", got, want)
	}
}

// TestIgnoresHookEnvironment runs with the variables git sets for a hook pointing
// at another repository. They must not win over the directory we were given.
func TestIgnoresHookEnvironment(t *testing.T) {
	ours := newRepo(t)
	ours.commit("ours")
	other := newRepo(t)
	other.commit("theirs")
	t.Setenv("GIT_DIR", filepath.Join(other.dir, ".git"))
	t.Setenv("GIT_WORK_TREE", other.dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other.dir, ".git", "index"))

	b, err := Since(context.Background(), ours.dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if subjects(b) != "ours" {
		t.Errorf("read %q, want our own repo's commits", subjects(b))
	}
}

func TestCancelledContext(t *testing.T) {
	r := newRepo(t)
	r.commit("one")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Since(ctx, r.dir, ""); err == nil {
		t.Fatal("want an error from a cancelled context")
	}
}

func wantIs(target error) func(*testing.T, error) {
	return func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Fatalf("err = %v, want %v", err, target)
		}
	}
}

func wantUnreachable(t *testing.T, err error) {
	t.Helper()
	var u *UnreachableError
	if !errors.As(err, &u) {
		t.Fatalf("err = %v, want *UnreachableError", err)
	}
	if u.From == "" || u.Head == "" {
		t.Errorf("UnreachableError is missing a hash: %#v", u)
	}
	if !strings.Contains(err.Error(), "rewritten") {
		t.Errorf("message doesn't explain itself: %s", err)
	}
}

func subjects(b engine.Batch) string {
	s := make([]string, len(b.Commits))
	for i, c := range b.Commits {
		s[i] = c.Subject
	}
	return strings.Join(s, "|")
}

func TestBranch(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	if got, err := Branch(ctx, r.dir); err != nil || got != "main" {
		t.Errorf("before the first commit: %q, %v, want main", got, err)
	}
	hash := r.commit("first")
	r.git("switch", "--quiet", "-c", "swm/43-brief")
	if got, err := Branch(ctx, r.dir); err != nil || got != "swm/43-brief" {
		t.Errorf("on a branch: %q, %v", got, err)
	}
	r.git("switch", "--quiet", "--detach", hash)
	if got, err := Branch(ctx, r.dir); err != nil || got != "" {
		t.Errorf("with HEAD detached: %q, %v, want nothing", got, err)
	}
	if _, err := Branch(ctx, t.TempDir()); !errors.Is(err, ErrNotRepo) {
		t.Errorf("outside a repository: %v, want ErrNotRepo", err)
	}
}

func TestTop(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	r.write("a/b/c.txt", "x")
	if got, err := Top(ctx, filepath.Join(r.dir, "a", "b")); err != nil || got != r.dir {
		t.Errorf("Top = %q, %v, want %q", got, err, r.dir)
	}
	if _, err := Top(ctx, filepath.Join(r.dir, ".git")); !errors.Is(err, ErrNoWorkTree) {
		t.Errorf("in .git: %v, want ErrNoWorkTree", err)
	}
	if _, err := Top(ctx, t.TempDir()); !errors.Is(err, ErrNotRepo) {
		t.Errorf("outside a repository: %v, want ErrNotRepo", err)
	}
}

// TestALingeringChildDoesntHoldUsUp puts a git on PATH that leaves a child behind with
// its output open, as a fetch in a partial clone can.
func TestALingeringChildDoesntHoldUsUp(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nsleep 15 &\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Head(ctx, t.TempDir()); err == nil {
		t.Error("no error from a git that was stopped")
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("it took %s to give up", took)
	}
}

// TestSinceSaysWhatEachCommitChanged covers plain, empty, renamed, binary and merged
// commits, and one from a squash.
func TestSinceSaysWhatEachCommitChanged(t *testing.T) {
	r := newRepo(t)
	r.write("old.txt", "one\ntwo\nthree\nfour\n")
	from := r.commit("before")
	r.write("a b.txt", "a\n")
	r.write("ünïcode.txt", "a\nb\n")
	plain := r.commit("two files")
	r.git("commit", "--quiet", "--allow-empty", "-m", "nothing at all")
	empty := r.shortHash("HEAD")
	r.git("mv", "old.txt", "new.txt")
	renamed := r.commit("rename it")
	r.git("switch", "--quiet", "-c", "side")
	r.write("logo.png", "\x00\x01binary")
	binary := r.commit("add the logo")
	r.git("switch", "--quiet", "-")
	r.write("main.txt", "m\n")
	main := r.commit("meanwhile")
	r.git("merge", "--quiet", "--no-ff", "-m", "merge side", "side")

	got, err := Since(context.Background(), r.dir, from)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]engine.FileStat{
		r.shortHash(plain):   {{Path: "a b.txt", Added: 1}, {Path: "ünïcode.txt", Added: 2}},
		empty:                nil,
		r.shortHash(renamed): {{Path: "new.txt"}},
		r.shortHash(binary):  {{Path: "logo.png", Binary: true}},
		r.shortHash(main):    {{Path: "main.txt", Added: 1}},
	}
	if !reflect.DeepEqual(got.Files, want) {
		t.Errorf("Files:\n got %#v\nwant %#v", got.Files, want)
	}
	if !got.PerCommit() {
		t.Error("what every commit changed is known, and PerCommit says not")
	}

	r.write("c.txt", "c\n")
	r.commitBody("Add things (#4)", "* add one thing\n\n* add another thing")
	if got, err = Since(context.Background(), r.dir, from); err != nil {
		t.Fatal(err)
	}
	if got.PerCommit() {
		t.Errorf("a squash's commits can't be told apart, and PerCommit says they can: %s", subjects(got))
	}
}

// TestSinceWhateverTheConfig sets what has git log say more or less than it's asked,
// on a signed root commit with an awkward file name.
func TestSinceWhateverTheConfig(t *testing.T) {
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("no ssh-keygen to sign a commit with")
	}
	key := filepath.Join(t.TempDir(), "key")
	if out, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	r := newRepo(t)
	r.git("config", "gpg.format", "ssh")
	r.git("config", "user.signingkey", key)
	r.git("config", "log.showSignature", "true")
	r.git("config", "log.showRoot", "false")
	name := "\x01odd\tname\n.txt"
	r.write(name, "a\n")
	r.git("add", "-A")
	r.git("commit", "--quiet", "-S", "-m", "signed")
	hash := r.shortHash("HEAD")

	b, err := Since(context.Background(), r.dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Commits) != 1 || b.Commits[0].Hash != hash || b.Commits[0].Subject != "signed" {
		t.Errorf("commits %+v", b.Commits)
	}
	if want := (map[string][]engine.FileStat{hash: {{Path: name, Added: 1}}}); !reflect.DeepEqual(b.Files, want) {
		t.Errorf("files %#v, want %#v", b.Files, want)
	}
	only, err := Commits(context.Background(), r.dir, "")
	if err != nil || !reflect.DeepEqual(only, b.Commits) {
		t.Errorf("Commits = %+v, %v, want what Since has", only, err)
	}
}
