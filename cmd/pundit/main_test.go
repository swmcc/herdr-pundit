package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/swmcc/herdr-pundit/internal/app"
	"github.com/swmcc/herdr-pundit/internal/gitlog"
	"github.com/swmcc/herdr-pundit/internal/ui"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestRun(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{name: "version prints the version", args: []string{"version"}, wantOut: "pundit dev"},
		{name: "no arguments prints usage", wantCode: 2, wantErr: "usage:"},
		{name: "an unknown command says so", args: []string{"nope"}, wantCode: 2, wantErr: "there's no nope command"},
		{name: "a popup that doesn't exist", args: []string{"popup", "nope"}, wantCode: 2, wantErr: "which one? start, say"},
		{name: "a popup run from a shell says it needs herdr", args: []string{"popup", "say"}, wantCode: 1, wantErr: "HERDR_PLUGIN_CONTEXT_JSON isn't set"},
		{name: "end with nowhere to keep threads", args: []string{"end"}, wantCode: 1, wantErr: "HOME isn't set"},
		{name: "a popup in a terminal with nowhere to keep threads", args: []string{"say"}, wantCode: 1, wantErr: "pundit say: HOME isn't set"},
		{name: "a popup in a terminal takes no arguments", args: []string{"start", "dark mode"}, wantCode: 2, wantErr: "doesn't take any arguments"},
		{name: "status takes no arguments", args: []string{"status", "x"}, wantCode: 2, wantErr: "usage: pundit status"},
		{name: "dev with no subcommand", args: []string{"dev"}, wantCode: 2, wantErr: "usage: pundit dev draft"},
		{name: "dev draft with no brief", args: []string{"dev", "draft"}, wantCode: 2, wantErr: "--brief is needed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(tt.args, env(nil), &out, &errOut); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(out.String(), tt.wantOut) {
				t.Errorf("stdout = %q, want it to contain %q", out.String(), tt.wantOut)
			}
			if !strings.Contains(errOut.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tt.wantErr)
			}
		})
	}
}

// herdrEnv is what herdr passes an action in the Space at dir.
func herdrEnv(t *testing.T, dir string) map[string]string {
	t.Helper()
	ctx, err := json.Marshal(map[string]string{"workspace_id": "w1", "workspace_label": "swm.cc", "workspace_cwd": dir})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"HERDR_PLUGIN_CONTEXT_JSON": string(ctx),
		"HERDR_PLUGIN_STATE_DIR":    t.TempDir(),
		"HERDR_PLUGIN_CONFIG_DIR":   t.TempDir(),
		"HOME":                      t.TempDir(),
	}
}

func TestEnd(t *testing.T) {
	repo := gitRepo(t)
	vars := herdrEnv(t, repo.dir)

	var out, errOut bytes.Buffer
	if code := run([]string{"end"}, env(vars), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "no thread yet") {
		t.Fatalf("ending with no thread: code %d, stderr %q", code, errOut.String())
	}

	a, sp, err := fromHerdr(env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(context.Background(), sp, app.StartRequest{Brief: "dark mode tonight", Pundit: "sport", Outlets: []string{"markdown"}}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"end"}, env(vars), &out, &errOut); code != 0 {
		t.Fatalf("end: code %d, stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Ended the thread for swm.cc · dark mode tonight. Final score: BRIEF 0-0 DRIFT") {
		t.Errorf("stdout = %q", out.String())
	}
	if _, err := a.Thread(context.Background(), sp); err == nil {
		t.Error("the thread is still live after end")
	}
}

// repo is a throwaway git repository. Its commands never see the environment
// of a git hook, so they can't touch the repository the tests run from.
type repo struct {
	t   *testing.T
	dir string
}

func gitRepo(t *testing.T) *repo {
	t.Helper()
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.email", "pundit@example.com")
	r.git("config", "user.name", "Pundit Test")
	r.git("config", "commit.gpgsign", "false")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = gitlog.Env(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) commit(subject, file string) string {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, file), []byte(subject+"\n"), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", file)
	r.git("commit", "-q", "-m", subject)
	return r.git("rev-parse", "--short", "HEAD")
}

// fakeOpenAI answers chat completions from a script and keeps the prompts.
func fakeOpenAI(t *testing.T, answers ...string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var prompts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		n := len(prompts)
		prompts = append(prompts, req.Messages[len(req.Messages)-1].Content)
		mu.Unlock()
		if n >= len(answers) {
			http.Error(w, "no more answers", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": answers[n]}}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), prompts...)
	}
}

func TestDevDraft(t *testing.T) {
	r := gitRepo(t)
	root := r.commit("initial commit", "README.md")
	vite := r.commit("add vite build pipeline", "vite.config.js")
	deps := r.commit("bump deps", "package.json")
	partials := r.commit("refactor layout partials", "layout.html")

	judge := `{"calls":[{"commit":"` + vite + `","call":"drift"},{"commit":"` + deps + `","call":"support"},{"commit":"` + partials + `","call":"drift"}],"reply":"Three commits in and not a single colour touched! The crowd is restless ⚽"}`
	srv, prompts := fakeOpenAI(t, "Added a Vite build, bumped deps and split the layout.", judge)
	config := t.TempDir()
	if err := os.WriteFile(filepath.Join(config, "pundit.toml"), []byte("[models.local]\nbackend = \"openai\"\nbase_url = \""+srv.URL+"/v1\"\nmodel = \"fake\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run([]string{"dev", "draft", "--repo", r.dir, "--brief", "Adding dark mode tonight", "--config", config, "--minutes", "25", "--model", "local"},
		env(map[string]string{"HOME": t.TempDir()}), &out, &errOut)
	if code != 0 {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	for _, want := range []string{
		"Commits: 3 since " + root,
		"What happened (written blind):\n  Added a Vite build, bumped deps and split the layout.",
		"BRIEF 0-2 DRIFT (1 support) · 25'",
		"drift    " + vite + "  add vite build pipeline",
		"support  " + deps + "  bump deps",
		"🎙️ Three commits in and not a single colour touched! The crowd is restless ⚽",
		"thoughts: 76 of 140 characters",
		"Judged in 1 attempt. Nothing was posted.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout doesn't contain %q:\n%s", want, out.String())
		}
	}
	ps := prompts()
	if len(ps) != 2 || strings.Contains(ps[0], "dark mode") || !strings.Contains(ps[1], "Adding dark mode tonight") {
		t.Errorf("prompts = %q, want describe blind then judge with the brief", ps)
	}
	if strings.Contains(ps[0], "initial commit") {
		t.Error("the commit the brief was written at was described too")
	}
}

// manifest is the part of herdr-plugin.toml that names commands.
type manifest struct {
	ID      string `toml:"id"`
	Actions []struct {
		ID      string   `toml:"id"`
		Command []string `toml:"command"`
	} `toml:"actions"`
	Panes []struct {
		ID        string   `toml:"id"`
		Placement string   `toml:"placement"`
		Width     int      `toml:"width"`
		Height    int      `toml:"height"`
		Command   []string `toml:"command"`
	} `toml:"panes"`
}

// herdr runs whatever the manifest says, so a typo in a command only shows up
// when someone presses the key. This catches it here instead.
func TestManifestMatchesTheBinary(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "herdr-plugin.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := toml.Unmarshal(b, &m); err != nil {
		t.Fatalf("herdr-plugin.toml doesn't parse: %v", err)
	}
	panes := map[string]bool{}
	for _, p := range m.Panes {
		t.Run("pane "+p.ID, func(t *testing.T) {
			panes[p.ID] = true
			want := []string{"bin/pundit", "popup", p.ID}
			if strings.Join(p.Command, " ") != strings.Join(want, " ") {
				t.Errorf("command = %q, want %q", p.Command, want)
			}
			found := false
			for _, name := range ui.Popups {
				found = found || name == p.ID
			}
			if !found {
				t.Errorf("%s isn't a popup the binary has (%v)", p.ID, ui.Popups)
			}
			if p.Placement != "popup" || p.Width < 76 || p.Height < 16 {
				t.Errorf("placement %s at %dx%d is too small for the popup", p.Placement, p.Width, p.Height)
			}
		})
	}
	for _, name := range ui.Popups {
		if !panes[name] {
			t.Errorf("popup %s has no pane in the manifest", name)
		}
	}
	for _, a := range m.Actions {
		t.Run("action "+a.ID, func(t *testing.T) {
			cmd := strings.Join(a.Command, " ")
			switch {
			case a.ID == "end":
				if cmd != "bin/pundit end" {
					t.Errorf("command = %q, want bin/pundit end", cmd)
				}
			case !strings.Contains(cmd, "--plugin "+m.ID+" --entrypoint "+a.ID+" "):
				t.Errorf("command %q doesn't open the %s popup", cmd, a.ID)
			case !panes[a.ID]:
				t.Errorf("action %s opens a popup the manifest doesn't have", a.ID)
			}
		})
	}
}

func TestDevEval(t *testing.T) {
	cases := t.TempDir()
	c := `brief = "add dark mode"
source = "made up"
checked = false

[[steps]]
kind = "checkpoint"
text = "the toggle next"

[[commits]]
hash = "a1b2c3d"
subject = "add theme toggle"
call = "for"
reason = "it's the brief"
kind = "plain"

[[commits]]
hash = "b2c3d4e"
subject = "add vite build pipeline"
call = "drift"
reason = "nobody asked for a build tool"
kind = "build"
`
	if err := os.WriteFile(filepath.Join(cases, "dark.toml"), []byte(c), 0o644); err != nil {
		t.Fatal(err)
	}
	judge := `{"calls":[{"commit":"a1b2c3d","call":"for"},{"commit":"b2c3d4e","call":"support"}],"reply":"The toggle's in, the build tool's a stretch."}`
	srv, prompts := fakeOpenAI(t, `{"off_brief":true,"verdict":"That's the settings page again."}`, "Added a toggle and a Vite build.", judge)
	config := t.TempDir()
	if err := os.WriteFile(filepath.Join(config, "pundit.toml"), []byte("[models.local]\nbackend = \"openai\"\nbase_url = \""+srv.URL+"/v1\"\nmodel = \"fake\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run([]string{"dev", "eval", "--cases", cases, "--config", config, "--model", "local", "--jobs", "1", "--title", "fake"},
		env(map[string]string{"HOME": t.TempDir()}), &out, &errOut)
	if code != 0 {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	for _, want := range []string{
		"### fake",
		"Not for publishing",
		"| Agreement | 50% (1 of 2) | 50% (1 of 2) |",
		"| drift | 0 | 1 | 0 | 0 |",
		"| dark | add vite build pipeline | drift | support |",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout doesn't contain %q:\n%s", want, out.String())
		}
	}
	if !strings.Contains(errOut.String(), "dark 1 of 2 agree") {
		t.Errorf("no progress line:\n%s", errOut.String())
	}
	if ps := prompts(); len(ps) != 3 || !strings.Contains(ps[2], "🙋 the toggle next") || !strings.Contains(ps[2], "flagged off brief: That's the settings page again.") {
		t.Errorf("the judge didn't see the checkpoint and its verdict as a real draft does: %q", ps)
	}
}

// fakeJudge answers describe and judge prompts by what they ask, not by order, so
// cases can run at once.
func fakeJudge(t *testing.T, judge string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		answer := "Added a toggle and a Vite build."
		if strings.Contains(req.Messages[len(req.Messages)-1].Content, `"calls"`) {
			answer = judge
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": answer}}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDevEvalRuns(t *testing.T) {
	cases := t.TempDir()
	for _, name := range []string{"one", "two", "three"} {
		c := "brief = \"add dark mode\"\nsource = \"made up\"\nchecked = true\n\n[[commits]]\nhash = \"a1b2c3d\"\nsubject = \"add theme toggle\"\ncall = \"for\"\nreason = \"it's the brief\"\nkind = \"plain\"\n\n[[commits]]\nhash = \"b2c3d4e\"\nsubject = \"add vite build pipeline\"\ncall = \"drift\"\nreason = \"nobody asked\"\nkind = \"build\"\n"
		if err := os.WriteFile(filepath.Join(cases, name+".toml"), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bar := "kappa = 0.6\ndrift_recall = 0.8\ndrift_precision = 0.7\nno_calls = 0.05\n"
	if err := os.WriteFile(filepath.Join(cases, "bar.toml"), []byte(bar), 0o644); err != nil {
		t.Fatal(err)
	}
	modelAt := func(url string) string {
		config := t.TempDir()
		if err := os.WriteFile(filepath.Join(config, "pundit.toml"), []byte("[models.local]\nbackend = \"openai\"\nbase_url = \""+url+"/v1\"\nmodel = \"fake\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return config
	}
	right := `{"calls":[{"commit":"a1b2c3d","call":"for"},{"commit":"b2c3d4e","call":"drift"}],"reply":"Toggle in, build tool out of nowhere."}`
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	tests := []struct {
		name string
		url  string
		args []string
		code int
		out  []string
		err  []string
	}{
		{
			name: "every case at once, three times, clears the bar",
			url:  fakeJudge(t, right).URL,
			out:  []string{"3 cases, 9 runs.", "| Cohen's kappa | at least 0.600 | 1.000 | ✅ |", "| Runs with no calls | at most 5% | 0% (0 of 9) | ✅ |", "First try: 9.", "Judged as the serious pundit, with replies held to markdown."},
			err:  []string{"9/9 "},
		},
		{
			name: "calls still count when the reply is refused",
			url:  fakeJudge(t, strings.Replace(right, "Toggle in", "#darkmode Toggle in", 1)).URL,
			out:  []string{"| Cohen's kappa | at least 0.600 | 1.000 | ✅ |", "Calls but no draft, reply refused: 9."},
		},
		{
			name: "calls still count when there's nothing to say",
			url:  fakeJudge(t, strings.Replace(right, "Toggle in, build tool out of nowhere.", "", 1)).URL,
			out:  []string{"| Cohen's kappa | at least 0.600 | 1.000 | ✅ |", "Calls but no draft, nothing to say: 9."},
		},
		{
			name: "some of the cases aren't held to the bar",
			url:  fakeJudge(t, right).URL,
			args: []string{"--only", "one"},
			out:  []string{"1 case, 3 runs.", "**Not held to the bar:** only cases with \"one\" in the name."},
		},
		{
			name: "a model that isn't there says why and fails",
			url:  gone.URL,
			code: 1,
			out:  []string{"| Runs with no calls | at most 5% | 100% (9 of 9) | ❌ |"},
			err:  []string{"model error: asking the model to describe", "no run came back with any calls"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(append([]string{"dev", "eval", "--cases", cases, "--config", modelAt(tt.url), "--model", "local", "--jobs", "4", "--runs", "3", "--title", "fake"}, tt.args...),
				env(map[string]string{"HOME": t.TempDir()}), &out, &errOut)
			if code != tt.code {
				t.Fatalf("code %d, want %d\nstdout:\n%s\nstderr:\n%s", code, tt.code, out.String(), errOut.String())
			}
			for _, want := range tt.out {
				if !strings.Contains(out.String(), want) {
					t.Errorf("stdout doesn't contain %q:\n%s", want, out.String())
				}
			}
			for _, want := range tt.err {
				if !strings.Contains(errOut.String(), want) {
					t.Errorf("stderr doesn't contain %q:\n%s", want, errOut.String())
				}
			}
		})
	}
}

// TestDevEvalStopped stops a run after its first case, as Ctrl-C would.
func TestDevEvalStopped(t *testing.T) {
	cases, config := t.TempDir(), t.TempDir()
	for _, name := range []string{"one", "two", "three"} {
		c := "brief = \"add dark mode\"\nsource = \"made up\"\n\n[[commits]]\nhash = \"a1b2c3d\"\nsubject = \"add theme toggle\"\ncall = \"for\"\nreason = \"it's the brief\"\nkind = \"plain\"\n"
		if err := os.WriteFile(filepath.Join(cases, name+".toml"), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	judge := fakeJudge(t, `{"calls":[{"commit":"a1b2c3d","call":"for"}],"reply":"Toggle in."}`)
	n := 0 // One job, so one request at a time.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n++; n > 2 {
			cancel()
			// The server only notices the client has gone once the body's been read.
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
			return
		}
		judge.Config.Handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	if err := os.WriteFile(filepath.Join(config, "pundit.toml"), []byte("[models.local]\nbackend = \"openai\"\nbase_url = \""+srv.URL+"/v1\"\nmodel = \"fake\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	err := runEval(ctx, evalOptions{cases: cases, pundit: "serious", model: "local", outlets: "markdown", config: config, runs: 1, jobs: 1}, env(map[string]string{"HOME": t.TempDir()}), &out, &errOut)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if !strings.Contains(out.String(), "**Not held to the bar:** stopped after 1 of 3 runs.") || strings.Contains(out.String(), "model error") {
		t.Errorf("the report:\n%s", out.String())
	}
}

// TestReasoningReachesTheModel checks the setting gets all the way to the server,
// from pundit.toml and from the flag. Without it gemma4 answers with nothing.
func TestReasoningReachesTheModel(t *testing.T) {
	cases := t.TempDir()
	c := "brief = \"add dark mode\"\nsource = \"made up\"\n\n[[steps]]\nkind = \"rebrief\"\ntext = \"add a theme toggle\"\n\n[[commits]]\nhash = \"a1b2c3d\"\nsubject = \"add theme toggle\"\ncall = \"for\"\nreason = \"it's the brief\"\nkind = \"plain\"\n"
	if err := os.WriteFile(filepath.Join(cases, "one.toml"), []byte(c), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, file string
		args       []string
		want       any
		err        string
	}{
		{name: "from pundit.toml", file: `reasoning = "low"`, want: "low"},
		{name: "the flag wins", file: `reasoning = "low"`, args: []string{"--reasoning", "none"}, want: "none"},
		{name: "unset sends nothing"},
		{name: "a flag that isn't one is refused", args: []string{"--reasoning", "off"}, err: `reasoning "off" isn't one of`},
		{name: "a model that can't use it is refused", args: []string{"--reasoning", "none", "--model", "claude"}, err: "doesn't take reasoning"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			judge := fakeJudge(t, `{"calls":[{"commit":"a1b2c3d","call":"for"}],"reply":"Toggle in."}`)
			var mu sync.Mutex
			var got []any
			var bodies string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				mu.Lock()
				got = append(got, body["reasoning_effort"])
				bodies += string(raw)
				mu.Unlock()
				r.Body = io.NopCloser(bytes.NewReader(raw))
				judge.Config.Handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			config := t.TempDir()
			toml := "[models.local]\nbackend = \"openai\"\nbase_url = \"" + srv.URL + "/v1\"\nmodel = \"fake\"\n" + tt.file + "\n"
			if err := os.WriteFile(filepath.Join(config, "pundit.toml"), []byte(toml), 0o644); err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			code := run(append([]string{"dev", "eval", "--cases", cases, "--config", config, "--model", "local"}, tt.args...),
				env(map[string]string{"HOME": t.TempDir()}), &out, &errOut)
			mu.Lock()
			defer mu.Unlock()
			if tt.err != "" {
				if code == 0 || !strings.Contains(errOut.String(), tt.err) || len(got) != 0 {
					t.Errorf("code %d, %d requests, %s", code, len(got), errOut.String())
				}
				return
			}
			if code != 0 || len(got) != 2 || got[0] != tt.want || got[1] != tt.want {
				t.Errorf("code %d, sent %v, want %v twice\n%s", code, got, tt.want, errOut.String())
			}
			if said := strings.Contains(out.String(), "Reasoning set to"); said != (tt.want != nil) {
				t.Errorf("the report mentions reasoning: %v\n%s", said, out.String())
			}
			if !strings.Contains(bodies, "🔄 add a theme toggle") {
				t.Errorf("the judge didn't see the new brief as it's posted:\n%s", bodies)
			}
		})
	}
}
