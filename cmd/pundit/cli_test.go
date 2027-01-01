package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/swmcc/herdr-pundit/internal/app"
)

func TestShellDirs(t *testing.T) {
	home := t.TempDir()
	plugin := filepath.Join(home, ".local/state/herdr/plugins/swmcc.pundit")
	tests := []struct {
		name          string
		env           map[string]string
		herdr         bool
		state, config string
		wantErr       bool
	}{
		{name: "no herdr plugin", env: map[string]string{"HOME": home}, state: home + "/.local/state/pundit", config: home + "/.config/pundit"},
		{name: "XDG directories", env: map[string]string{"HOME": home, "XDG_STATE_HOME": "/x/state", "XDG_CONFIG_HOME": "/x/config"}, state: "/x/state/pundit", config: "/x/config/pundit"},
		{name: "a relative XDG directory is ignored", env: map[string]string{"HOME": home, "XDG_STATE_HOME": "state"}, state: home + "/.local/state/pundit", config: home + "/.config/pundit"},
		{name: "no HOME", env: nil, wantErr: true},
		{name: "the herdr plugin has run here", env: map[string]string{"HOME": home, "XDG_STATE_HOME": "/x/state"}, herdr: true, state: plugin, config: home + "/.config/herdr/plugins/config/swmcc.pundit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.herdr {
				if err := os.MkdirAll(plugin, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			state, config, err := shellDirs(env(tt.env))
			if (err != nil) != tt.wantErr || state != tt.state || config != tt.config {
				t.Errorf("got %q, %q, %v\nwant %q, %q", state, config, err, tt.state, tt.config)
			}
		})
	}
}

// runStatus runs pundit status and returns what it printed.
func runStatus(vars map[string]string, args ...string) (code int, out, errOut string) {
	var o, e bytes.Buffer
	code = run(append([]string{"status"}, args...), env(vars), &o, &e)
	return code, o.String(), e.String()
}

func TestStatusInATerminal(t *testing.T) {
	r := gitRepo(t)
	r.commit("first", "a.txt")
	sub := filepath.Join(r.dir, "deep", "down")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	home := t.TempDir()
	vars := map[string]string{"HOME": home}

	if code, out, _ := runStatus(vars); code != 0 || !strings.Contains(out, "Start one with pundit start") {
		t.Errorf("with no thread: code %d, %q", code, out)
	}
	if code, out, errOut := runStatus(vars, "--hook"); code != 0 || out+errOut != "" {
		t.Errorf("the hook with no thread: code %d, %q, %q", code, out, errOut)
	}
	if left, _ := os.ReadDir(home); len(left) != 0 {
		t.Errorf("looking at the status made %v", left)
	}

	a, sp, err := fromShell(context.Background(), env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.EvalSymlinks(r.dir); sp.Dir != want {
		t.Errorf("the thread is for %s, want the top of the repository %s", sp.Dir, want)
	}
	if _, err := a.Start(context.Background(), sp, app.StartRequest{Brief: "dark mode tonight", Pundit: "sport", Outlets: []string{"markdown"}}); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := runStatus(vars); !strings.Contains(out, "dark mode tonight") || !strings.Contains(out, "Nothing new to call.") {
		t.Errorf("a new thread: %q", out)
	}
	r.commit("add vite", "b.txt")
	r.commit("bump deps", "c.txt")
	// git sets GIT_DIR for a hook. It mustn't send the pundit anywhere else.
	t.Setenv("GIT_DIR", "/somewhere/else")
	if code, out, errOut := runStatus(vars, "--hook"); code != 0 || !strings.Contains(out, "BRIEF 0-0 DRIFT") || !strings.Contains(out, "2 new commits the pundit hasn't called.") {
		t.Errorf("the hook after two commits: code %d, %q, %q", code, out, errOut)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"end"}, env(vars), &out, &errOut); code != 0 || !strings.Contains(out.String(), "Ended the thread") {
		t.Errorf("end in a terminal: code %d, %q, %q", code, out.String(), errOut.String())
	}
}

func TestStatusOutsideARepository(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".local/state/pundit"), 0o700); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"HOME": home}
	if code, _, errOut := runStatus(vars); code != 1 || !strings.Contains(errOut, "isn't in a git repository") {
		t.Errorf("code %d, %q", code, errOut)
	}
	if code, out, errOut := runStatus(vars, "--hook"); code != 0 || out+errOut != "" {
		t.Errorf("a hook mustn't fail or complain: code %d, %q, %q", code, out, errOut)
	}
}

func TestWaiting(t *testing.T) {
	unsent := []app.Unposted{{}}
	tests := []struct {
		name      string
		st        app.Status
		commits   int
		rewritten bool
		want      string
	}{
		{name: "nothing", want: "Nothing new to call."},
		{name: "everything", st: app.Status{Drafts: 2, Unsent: unsent}, commits: 1, want: "1 new commit the pundit hasn't called. 2 drafts waiting. 1 post not sent everywhere yet."},
		{name: "rewritten history", st: app.Status{Drafts: 1}, rewritten: true, want: "The history was rewritten since the pundit last spoke. Have your say to carry on from here. 1 draft waiting."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := waiting(tt.st, tt.commits, tt.rewritten); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// startIn starts a thread from a terminal in dir.
func startIn(t *testing.T, dir string, vars map[string]string) (*app.App, app.Space) {
	t.Helper()
	t.Chdir(dir)
	a, sp, err := fromShell(context.Background(), env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(context.Background(), sp, app.StartRequest{Brief: "dark mode tonight", Pundit: "sport", Outlets: []string{"markdown"}}); err != nil {
		t.Fatal(err)
	}
	return a, sp
}

func TestStatusKeepsTheScoreWhenItCantCount(t *testing.T) {
	t.Run("after an amend", func(t *testing.T) {
		r := gitRepo(t)
		r.commit("first", "a.txt")
		vars := map[string]string{"HOME": t.TempDir()}
		startIn(t, r.dir, vars)
		r.git("commit", "--quiet", "--amend", "-m", "first, again")
		if code, out, _ := runStatus(vars, "--hook"); code != 0 || !strings.Contains(out, "BRIEF 0-0 DRIFT") || !strings.Contains(out, "history was rewritten") {
			t.Errorf("code %d, %q", code, out)
		}
	})
	t.Run("before the first commit", func(t *testing.T) {
		r := gitRepo(t)
		vars := map[string]string{"HOME": t.TempDir()}
		startIn(t, r.dir, vars)
		if code, out, errOut := runStatus(vars); code != 0 || !strings.Contains(out, "Nothing new to call.") {
			t.Errorf("code %d, %q, %q", code, out, errOut)
		}
	})
}

// TestHookArguments passes what git gives a pre-push hook.
func TestHookArguments(t *testing.T) {
	if code, _, errOut := runStatus(map[string]string{"HOME": t.TempDir()}, "--hook", "origin", "git@example.com:x.git"); code != 0 || errOut != "" {
		t.Errorf("code %d, %q", code, errOut)
	}
}

// TestATerminalFindsHerdrsThread has herdr know the repository by a symlink.
func TestATerminalFindsHerdrsThread(t *testing.T) {
	r := gitRepo(t)
	r.commit("first", "a.txt")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(r.dir, link); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	vars := herdrEnv(t, link)
	vars["HOME"] = home
	vars["HERDR_PLUGIN_STATE_DIR"] = filepath.Join(home, ".local/state/herdr/plugins/swmcc.pundit")
	a, sp, err := fromHerdr(env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(context.Background(), sp, app.StartRequest{Brief: "dark mode tonight", Pundit: "sport", Outlets: []string{"markdown"}}); err != nil {
		t.Fatal(err)
	}
	t.Chdir(r.dir)
	if code, out, errOut := runStatus(map[string]string{"HOME": home}); code != 0 || !strings.Contains(out, "dark mode tonight") {
		t.Errorf("code %d, %q, %q", code, out, errOut)
	}
}
