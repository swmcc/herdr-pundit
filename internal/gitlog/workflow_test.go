package gitlog

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// branch makes a feature branch off main with two commits, each with a body,
// then a commit on main, and leaves main checked out. It returns where main was
// before any of it.
func (r *repo) branch() string {
	r.t.Helper()
	r.write("a.txt", "a\n")
	from := r.commit("start")
	r.git("checkout", "--quiet", "-b", "feature")
	r.write("b.txt", "b\n")
	r.commit("feature one")
	r.write("c.txt", "c\n")
	r.commit("feature two")
	r.git("checkout", "--quiet", "main")
	r.write("d.txt", "d\n")
	r.commit("on main")
	return from
}

// merge merges branch into whatever is checked out with a merge commit.
func (r *repo) merge(branch, subject string) {
	r.t.Helper()
	r.tick++
	r.git("merge", "--quiet", "--no-ff", "-m", subject, "-m", "A body the pundit must never see.", branch)
}

// TestWorkflows runs each way of getting a branch into main against a real
// repository. The same work should be the same commits whichever is used.
func TestWorkflows(t *testing.T) {
	tests := []struct {
		name string
		// build makes the repo and returns the from to ask for.
		build func(r *repo) string
		want  string
		// files is how many files the stat has. Zero doesn't check.
		files int
	}{
		{
			name: "merge: the commits it brought in, not the merge",
			build: func(r *repo) string {
				from := r.branch()
				r.merge("feature", "Merge pull request #12 from swmcc/feature")
				return from
			},
			want:  "on main|feature one|feature two",
			files: 3,
		},
		{
			name: "merge: a branch that merged another is unpacked all the way down",
			build: func(r *repo) string {
				from := r.commit("start")
				r.git("checkout", "--quiet", "-b", "outer")
				r.commit("outer one")
				r.git("checkout", "--quiet", "-b", "inner")
				r.commit("inner one")
				r.git("checkout", "--quiet", "outer")
				r.merge("inner", "Merge branch 'inner' into outer")
				r.git("checkout", "--quiet", "main")
				r.merge("outer", "Merge pull request #13 from swmcc/outer")
				return from
			},
			want: "outer one|inner one",
		},
		{
			name: "merge: commits already called aren't called again",
			build: func(r *repo) string {
				r.branch()
				from := r.git("rev-parse", "feature")
				r.merge("feature", "Merge branch 'feature'")
				return from
			},
			want: "on main",
		},
		{
			name: "merge: nothing but a merge of work already called is nothing new",
			build: func(r *repo) string {
				r.commit("start")
				r.git("checkout", "--quiet", "-b", "feature")
				from := r.commit("feature one")
				r.git("checkout", "--quiet", "main")
				r.merge("feature", "Merge branch 'feature'")
				return from
			},
			want: "",
		},
		{
			name: "rebase: every commit is there already",
			build: func(r *repo) string {
				from := r.branch()
				r.git("checkout", "--quiet", "feature")
				r.git("rebase", "--quiet", "main")
				r.git("checkout", "--quiet", "main")
				r.git("merge", "--quiet", "--ff-only", "feature")
				return from
			},
			want:  "on main|feature one|feature two",
			files: 3,
		},
		{
			name: "squash: git merge --squash with git's own message",
			build: func(r *repo) string {
				from := r.branch()
				r.git("merge", "--quiet", "--squash", "feature")
				r.tick++
				r.git("commit", "--quiet", "--no-edit")
				return from
			},
			want:  "on main|feature one|feature two",
			files: 3,
		},
		{
			name: "squash: GitHub's list of commits",
			build: func(r *repo) string {
				from := r.branch()
				r.git("merge", "--quiet", "--squash", "feature")
				r.commitBody("Add the feature (#12)", "* feature one\n\nA body the pundit must never see.\n\n* feature two\n\nA body the pundit must never see.")
				return from
			},
			want:  "on main|feature one|feature two",
			files: 3,
		},
		{
			name: "squash: a pull request description falls back to the title",
			build: func(r *repo) string {
				from := r.branch()
				r.git("merge", "--quiet", "--squash", "feature")
				r.commitBody("Add the feature (#12)", "A body the pundit must never see.\n\n* a point about the body\n* another point about the body\n\nCloses #11")
				return from
			},
			want:  "on main|Add the feature (#12)",
			files: 3,
		},
		{
			name: "squash: no body falls back to the title",
			build: func(r *repo) string {
				from := r.branch()
				r.git("merge", "--quiet", "--squash", "feature")
				r.commitBody("Add the feature (#12)", "")
				return from
			},
			want: "on main|Add the feature (#12)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRepo(t)
			from := tt.build(r)
			b, err := Since(context.Background(), r.dir, from)
			if err != nil {
				t.Fatal(err)
			}
			if got := subjects(b); got != tt.want {
				t.Errorf("subjects = %s, want %s", got, tt.want)
			}
			if head := r.git("rev-parse", "HEAD"); b.To != head {
				t.Errorf("To = %s, want HEAD %s", b.To, head)
			}
			if tt.files > 0 && len(b.Stat) != tt.files {
				t.Errorf("stat has %d files, want %d: %#v", len(b.Stat), tt.files, b.Stat)
			}
			if strings.Contains(subjects(b), "body") {
				t.Errorf("a commit carries part of a body: %s", subjects(b))
			}
		})
	}
}

// TestSquashedCommitsCanBeCalled checks each commit out of a squash has a hash
// of its own that starts with the squash's, and that the engine takes a call on
// each. There are more than nine, so .1 is also the start of .10.
func TestSquashedCommitsCanBeCalled(t *testing.T) {
	r := newRepo(t)
	from := r.commit("start")
	var body strings.Builder
	for range 11 {
		body.WriteString("* the same subject\n\n")
	}
	squash := r.commitBody("Lots of work (#12)", body.String())

	b, err := Since(context.Background(), r.dir, from)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Commits) != 11 {
		t.Fatalf("got %d commits, want 11", len(b.Commits))
	}
	var raw []engine.RawCall
	for _, c := range b.Commits {
		if !strings.HasPrefix(c.Hash, r.shortHash(squash)+".") {
			t.Errorf("hash %s doesn't start with the squash's, %s", c.Hash, r.shortHash(squash))
		}
		if !c.When.Equal(at(r.tick)) {
			t.Errorf("%s is dated %s, want when the squash was made", c.Hash, c.When)
		}
		raw = append(raw, engine.RawCall{Commit: c.Hash, Call: "for"})
	}
	if _, err := engine.ValidateCalls(b, raw); err != nil {
		t.Errorf("the engine refused the calls: %v", err)
	}
}

func TestSquashed(t *testing.T) {
	const (
		one = "commit 71f85c4e6ad7217b4d9ced4e4fd137226c477fe3\nAuthor: T <t@example.com>\nDate:   Sat Dec 12 20:00:00 2026 +0000\n\n"
		two = "commit cad64101a28e937f6f173f0698ffc70e115fe900\nAuthor: T <t@example.com>\nDate:   Sat Dec 12 20:01:00 2026 +0000\n\n"
	)
	tests := []struct {
		name, subject, body string
		want                []string
	}{
		{name: "an ordinary commit has no list", subject: "add toggle", body: "Some prose."},
		{name: "an ordinary commit with a list isn't a squash", subject: "add toggle", body: "* one thing\n\n* another thing"},
		{
			name: "GitHub's list, without the bodies or the trailers", subject: "Dark mode (#12)",
			body: "* add toggle\n\nWhy I did it.\n\n- a point\n\n* swap colours\n\n---------\n\nCo-authored-by: A <a@example.com>",
			want: []string{"add toggle", "swap colours"},
		},
		{
			name: "Windows line endings", subject: "Dark mode (#12)",
			body: "* add toggle\r\n\r\n* swap colours\r\n",
			want: []string{"add toggle", "swap colours"},
		},
		{
			name: "a list inside a commit's body is prose", subject: "Dark mode (#12)",
			body: "* add toggle\n\n* a point\n* another point\n\n* swap colours",
			want: []string{"add toggle", "swap colours"},
		},
		{
			name: "merges in the list aren't work", subject: "Dark mode (#12)",
			body: "* add toggle\n\n* Merge branch 'main' into dark-mode\n\n* Merge remote-tracking branch 'origin/main'\n\n* Merge pull request #9 from swmcc/x\n\n* Merge branches 'a' and 'b'\n\n* Merge tag 'v1' into x\n\n* Merge commit 'abc1234'",
			want: []string{"add toggle"},
		},
		{
			name: "work with a subject that starts like a merge is work", subject: "Parser (#12)",
			body: "* Merge branch handling into the parser\n\n* Merge pull request templates",
			want: []string{"Merge branch handling into the parser", "Merge pull request templates"},
		},
		{name: "only merges in the list falls back", subject: "Dark mode (#12)", body: "* Merge branch 'main' into a\n\n* Merge branch 'main' into a"},
		{name: "one bullet is a commit's own body, not a list", subject: "Dark mode (#12)", body: "* a point"},
		{name: "a description that starts with prose falls back", subject: "Dark mode (#12)", body: "What changed:\n\n* a point\n\n* another point"},
		{name: "a description with a tight list falls back", subject: "Dark mode (#12)", body: "* a point\n* another point"},
		{name: "hyphens aren't GitHub's list", subject: "Dark mode (#12)", body: "- a point\n\n- another point"},
		{name: "a pull request number in the middle isn't a squash", subject: "Undo (#12) for now", body: "* a point\n\n* another point"},
		{
			name: "git's list, newest first, comes out oldest first", subject: "Squashed commit of the following:",
			body: one + "    swap colours\n\n    commit messages can say anything\n\n" + two + "    add toggle\n",
			want: []string{"add toggle", "swap colours"},
		},
		{
			name: "git's list under a title of your own", subject: "Dark mode",
			body: "Some prose.\n\nSquashed commit of the following:\n\n" + one + "    swap colours\n\n" + two + "    add toggle\n",
			want: []string{"add toggle", "swap colours"},
		},
		{
			name: "git's list with a subject over two lines", subject: "Squashed commit of the following:",
			body: one + "    swap\n    colours\n\n    prose\n",
			want: []string{"swap colours"},
		},
		{
			name: "git's list leaves out merges", subject: "Squashed commit of the following:",
			body: "commit f6ec19e9c70b73b43d4be80b6b0b1ea76830eb40\nMerge: 15bce42 c03cdeb\nAuthor: T <t@example.com>\n\n    Merge branch 'main' into f\n\n" + two + "    add toggle\n",
			want: []string{"add toggle"},
		},
		{
			name: "git's list doesn't lose the commit after an empty message", subject: "Squashed commit of the following:",
			body: one + two + "    add toggle\n",
			want: []string{"add toggle"},
		},
		{name: "git's heading with no commits falls back", subject: "Squashed commit of the following:", body: "commit to the bit\n\n    prose"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := squashed(tt.subject, tt.body); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("squashed = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRoot is the first commit on HEAD's own line, even when another history
// with a root of its own was merged in.
func TestRoot(t *testing.T) {
	r := newRepo(t)
	want := r.commit("ours")
	r.git("checkout", "--quiet", "--orphan", "theirs")
	r.commit("theirs")
	r.git("checkout", "--quiet", "main")
	r.tick++
	r.git("merge", "--quiet", "--no-ff", "--allow-unrelated-histories", "-m", "merge theirs", "theirs")

	got, err := Root(context.Background(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("Root = %s, want %s", got, want)
	}
}
