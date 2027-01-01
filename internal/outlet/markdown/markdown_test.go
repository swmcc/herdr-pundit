package markdown

import (
	"context"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/outlet/outlettest"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func TestMarkdown(t *testing.T) {
	outlettest.Run(t, func(t *testing.T) outlettest.Fixture {
		root := filepath.Join(t.TempDir(), "pundit")
		return outlettest.Fixture{
			Open:   func() outlet.Outlet { return New(root) },
			Parent: func(r outlet.Ref) (outlet.Ref, bool) { return parentOf(root, r) },
			Sent:   func() int { return sent(t, root) },
			// A file where the root should be: nothing can be written under it.
			Fail: func() {
				if err := os.RemoveAll(root); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(root, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			},
		}
	})
}

// parentOf reads the far end, the file, to find what an entry follows. Threads
// are linear, so an entry's parent is the one before it.
func parentOf(root string, r outlet.Ref) (outlet.Ref, bool) {
	path, n, err := New(root).parse(r)
	if err != nil {
		return "", false
	}
	count, err := entries(path)
	if err != nil || n > count {
		return "", false
	}
	if n == 1 {
		return "", true
	}
	return ref(path, n-1), true
}

// sent counts every entry in every thread file under root.
func sent(t *testing.T, root string) int {
	t.Helper()
	total := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		n, err := entries(path)
		total += n
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("counting posts under %s: %v", root, err)
	}
	return total
}

func TestGoldenThread(t *testing.T) {
	root := t.TempDir()
	m := New(root)
	ctx := context.Background()
	start := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	th := outlet.ThreadInfo{ID: "t1", Space: "swm.cc", Brief: "Add a dark mode toggle to the settings page", Started: start}
	at := func(d time.Duration) time.Time { return start.Add(d) }

	r, err := m.Post(ctx, outlet.Post{Text: th.Brief, Kind: engine.KindBrief, At: start, Thread: th})
	if err != nil {
		t.Fatal(err)
	}
	posts := []outlet.Post{
		{Kind: engine.KindReply, At: at(42 * time.Minute), Score: "For 3 · Support 1 · Drift 0",
			Text: "🎙️ Three on the brief and a lint fix. Textbook stuff from the back four ⚽"},
		{Kind: engine.KindCheckpoint, At: at(75 * time.Minute),
			Text: "Next I'm saving the choice to localStorage"},
		{Kind: engine.KindReply, At: at(2 * time.Hour), Score: "For 4 · Support 1 · Drift 2",
			Text: "🎙️ Two commits on the *footer* and a <b>new</b> [font](https://example.com). That's drift 🟨"},
		// The pundit posts a rebrief with its marker on. It mustn't be doubled.
		{Kind: engine.KindRebrief, At: at(26 * time.Hour),
			Text: "🔄 Dark mode toggle, and the footer while I'm there"},
		{Kind: engine.KindWhistle, At: at(27 * time.Hour), Score: "For 4 · Support 1 · Drift 2",
			Text: "🎙️ A toggle was the plan and the footer came along for the ride ⚽"},
	}
	for _, p := range posts {
		p.Thread = th
		if r, err = m.Reply(ctx, r, p); err != nil {
			t.Fatal(err)
		}
	}

	path := filepath.Join(root, "swm-cc", "2026-12-12-add-a-dark-mode-toggle-to-the-settings-page.md")
	if want := ref(path, 6); r != want {
		t.Errorf("last ref is %s, want %s", r, want)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "thread.golden")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("thread file differs from %s (run with -update and read the diff)\ngot:\n%s", golden, got)
	}
}

func TestFilesStayUnderTheRoot(t *testing.T) {
	tests := []struct {
		name, space, brief, want string
	}{
		{"a plain label", "swm.cc", "Dark mode", "swm-cc/2026-12-12-dark-mode.md"},
		{"a traversal in the space", "../../etc", "passwd", "etc/2026-12-12-passwd.md"},
		{"a traversal in the brief", "swm.cc", "../../../.ssh/id_ed25519", "swm-cc/2026-12-12-ssh-id-ed25519.md"},
		{"an absolute path", "/etc", "/etc/passwd", "etc/2026-12-12-etc-passwd.md"},
		{"Windows separators and reserved names", `C:\Windows\CON`, `AUX:*?"<>|`, "c-windows-con/2026-12-12-aux.md"},
		{"nothing usable", outlettest.Coder, "...", "space/2026-12-12-thread.md"},
		{"a long brief is cut short", "x", strings.Repeat("ab ", 50), "x/2026-12-12-" + strings.TrimSuffix(strings.Repeat("ab-", 20), "-") + ".md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			start := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
			r, err := New(root).Post(context.Background(), outlet.Post{
				Text: tt.brief, Kind: engine.KindBrief, At: start,
				Thread: outlet.ThreadInfo{Space: tt.space, Brief: tt.brief, Started: start},
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := ref(filepath.Join(root, filepath.FromSlash(tt.want)), 1); r != want {
				t.Errorf("got %s, want %s", r, want)
			}
		})
	}
}

func TestSameBriefSameDayGetsItsOwnFile(t *testing.T) {
	root := t.TempDir()
	m := New(root)
	start := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	p := outlet.Post{Text: "Dark mode", Kind: engine.KindBrief, At: start,
		Thread: outlet.ThreadInfo{Space: "swm.cc", Brief: "Dark mode", Started: start}}

	var refs []outlet.Ref
	for range 3 {
		r, err := m.Post(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, r)
	}
	dir := filepath.Join(root, "swm-cc")
	for i, name := range []string{"2026-12-12-dark-mode.md", "2026-12-12-dark-mode-2.md", "2026-12-12-dark-mode-3.md"} {
		if want := ref(filepath.Join(dir, name), 1); refs[i] != want {
			t.Errorf("thread %d: got %s, want %s", i+1, refs[i], want)
		}
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".pundit-*"))
	if len(leftovers) > 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestRepliesRefuseRefsOutsideTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.WriteFile(outside, []byte("# not ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		ref  outlet.Ref
	}{
		{"another outlet's ref", "thoughts:Qgra5yV0CQHw"},
		{"no entry number", outlet.Ref("markdown:" + filepath.Join(root, "a.md"))},
		{"entry zero", outlet.Ref("markdown:" + filepath.Join(root, "a.md") + "#0")},
		{"a file outside the root", outlet.Ref("markdown:" + outside + "#1")},
		{"a traversal out of the root", outlet.Ref("markdown:" + root + "/../" + filepath.Base(outside) + "#1")},
		{"not a Markdown file", outlet.Ref("markdown:" + filepath.Join(root, "notes.txt") + "#1")},
		{"an entry past the end", outlet.Ref("markdown:" + filepath.Join(root, "a.md") + "#2")},
	}
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# 2026-12-12 a\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before, _ := os.ReadFile(outside)
			if _, err := New(root).Reply(context.Background(), tt.ref, outlet.Post{Text: "hi", Kind: engine.KindReply}); err == nil {
				t.Error("Reply accepted the ref")
			}
			if after, _ := os.ReadFile(outside); string(after) != string(before) {
				t.Error("Reply wrote outside the root")
			}
		})
	}
}

func TestRemove(t *testing.T) {
	tests := []struct {
		name string
		// ref makes the ref to remove, and the file that must survive if any.
		ref     func(t *testing.T, root, outside string) (outlet.Ref, string)
		wantErr string
	}{
		{
			name: "a thread file under the root goes",
			ref: func(t *testing.T, root, _ string) (outlet.Ref, string) {
				r, err := New(root).Post(context.Background(), outlet.Post{Text: "Dark mode", Kind: engine.KindBrief, At: time.Now(),
					Thread: outlet.ThreadInfo{Space: "swm.cc", Brief: "Dark mode"}})
				if err != nil {
					t.Fatal(err)
				}
				return r, ""
			},
		},
		{
			name: "a file that's already gone is fine",
			ref: func(_ *testing.T, root, _ string) (outlet.Ref, string) {
				return outlet.Ref("markdown:" + filepath.Join(root, "gone.md") + "#1"), ""
			},
		},
		{
			name: "a file outside the root is refused",
			ref: func(_ *testing.T, _, outside string) (outlet.Ref, string) {
				return outlet.Ref("markdown:" + outside + "#1"), outside
			},
			wantErr: "outside",
		},
		{
			name: "a traversal out of the root is refused",
			ref: func(_ *testing.T, root, outside string) (outlet.Ref, string) {
				return outlet.Ref("markdown:" + root + "/../" + filepath.Base(filepath.Dir(outside)) + "/" + filepath.Base(outside) + "#1"), outside
			},
			wantErr: "outside",
		},
		{
			name: "a directory under the root that links outside is refused",
			ref: func(t *testing.T, root, outside string) (outlet.Ref, string) {
				link := filepath.Join(root, "swm-cc")
				if err := os.Symlink(filepath.Dir(outside), link); err != nil {
					t.Fatal(err)
				}
				return outlet.Ref("markdown:" + filepath.Join(link, filepath.Base(outside)) + "#1"), outside
			},
			wantErr: "outside",
		},
		{
			name: "a thread file that is a link is left alone",
			ref: func(t *testing.T, root, outside string) (outlet.Ref, string) {
				link := filepath.Join(root, "link.md")
				if err := os.Symlink(outside, link); err != nil {
					t.Fatal(err)
				}
				return outlet.Ref("markdown:" + link + "#1"), link
			},
			wantErr: "isn't a plain file",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			outside := filepath.Join(t.TempDir(), "elsewhere.md")
			if err := os.WriteFile(outside, []byte("# not ours\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			r, keep := tt.ref(t, root, outside)
			err := New(root).Remove(context.Background(), r)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				path, _, _ := New(root).parse(r)
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Errorf("%s is still there", path)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to mention %q", err, tt.wantErr)
			}
			for _, p := range []string{outside, keep} {
				if _, err := os.Lstat(p); err != nil {
					t.Errorf("%s went: %v", p, err)
				}
			}
		})
	}
}

// TestRemoveWhenALinkIsSwappedIn swaps the thread's folder for a link to somewhere
// else once Remove has checked it. The file at the other end has the same name and
// must not go.
func TestRemoveWhenALinkIsSwappedIn(t *testing.T) {
	root, elsewhere := t.TempDir(), t.TempDir()
	dir, outside := filepath.Join(root, "swm-cc"), filepath.Join(elsewhere, "a.md")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, filepath.Join(dir, "a.md")} {
		if err := os.WriteFile(path, []byte("# a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := New(root)
	swapped := false
	m.checked = func() {
		swapped = true
		if err := os.Rename(dir, filepath.Join(root, "aside")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Remove(context.Background(), ref(filepath.Join(dir, "a.md"), 1)); err == nil {
		t.Error("Remove followed a link out of the root")
	}
	if !swapped {
		t.Fatal("the link was never swapped in")
	}
	if _, err := os.Lstat(outside); err != nil {
		t.Errorf("the file outside the root went: %v", err)
	}
}

func TestTextStaysPlain(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain text is untouched", "On the brief, 3 for 1", "On the brief, 3 for 1"},
		{"raw HTML is shown, not run", "<script>alert(1)</script>", `\<script\>alert(1)\</script\>`},
		{"links stay as text", "[click](https://evil.example)", `\[click\](https://evil.example)`},
		{"a bare URL stays readable", "see https://swm.cc/x", "see https://swm.cc/x"},
		{"images don't load", "![x](https://evil.example/x.png)", `\!\[x\](https://evil.example/x.png)`},
		{"emphasis and code are literal", "*a* _b_ `c` ~~d~~", "\\*a\\* \\_b\\_ \\`c\\` \\~\\~d\\~\\~"},
		{"entities are literal", "&lt;b&gt;", `\&lt;b\&gt;`},
		{"new lines can't start a block", "one\n# two\n- three", `one \# two - three`},
		{"control characters go", "a\x00b\x1bc", "a b c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := escape(tt.in); got != tt.want {
				t.Errorf("escape(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
