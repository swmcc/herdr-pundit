package eval

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

const good = `
brief = "add dark mode"
source = "made up"
checked = true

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
disputed = true

[[stat]]
path = "toggle.go"
added = 10
deleted = 2
`

func TestParse(t *testing.T) {
	c, err := Parse([]byte(good), "dark")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "dark" || len(c.Commits) != 2 || len(c.Steps) != 1 || len(c.Stat) != 1 || !c.Commits[1].Disputed {
		t.Errorf("parsed %+v", c)
	}
}

func TestParseRefuses(t *testing.T) {
	tests := []struct {
		name, from, to, want string
	}{
		{"no brief", `brief = "add dark mode"`, `brief = " "`, "no brief"},
		{"an unknown key", `source = "made up"`, `sauce = "made up"`, "sauce"},
		{"a call that isn't one", `call = "drift"`, `call = "off"`, "not for, support or drift"},
		{"a kind that isn't one", `kind = "build"`, `kind = "ci"`, "not one of"},
		{"a hash that isn't one", `hash = "b2c3d4e"`, `hash = "nope"`, "isn't a hash"},
		{"the same commit twice", `hash = "b2c3d4e"`, `hash = "a1b2c3d"`, "can't be told apart"},
		{"one hash the start of another", `hash = "b2c3d4e"`, `hash = "a1b2c3d4"`, "can't be told apart"},
		{"a stat with no path", `path = "toggle.go"`, `path = ""`, "no path"},
		{"a negative stat", `added = 10`, `added = -1`, "negative"},
		{"no source", `source = "made up"`, `source = ""`, "no source"},
		{"a whole squash and one of its commits", `hash = "b2c3d4e"`, `hash = "a1b2c3d.1"`, "can't be told apart"},
		{"no reason", `reason = "it's the brief"`, `reason = ""`, "no reason"},
		{"a step that isn't one", `kind = "checkpoint"`, `kind = "reply"`, "isn't checkpoint or rebrief"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(strings.Replace(good, tt.from, tt.to, 1)), "x")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error saying %q", err, tt.want)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	fsys := fstest.MapFS{
		"cases/b.toml":   {Data: []byte(good)},
		"cases/a.toml":   {Data: []byte(good)},
		"cases/notes.md": {Data: []byte("ignored")},
	}
	cases, err := Load(fsys, "cases")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 || cases[0].Name != "a" || cases[1].Name != "b" {
		t.Errorf("loaded %d cases: %v", len(cases), cases)
	}

	fsys["cases/c.toml"] = &fstest.MapFile{Data: []byte(`brief = 1`)}
	if _, err := Load(fsys, "cases"); err == nil || !strings.Contains(err.Error(), "c.toml") {
		t.Errorf("a bad case should name its file, got %v", err)
	}
	if _, err := Load(fstest.MapFS{"empty/x.md": {}}, "empty"); err == nil {
		t.Error("no cases at all should be an error")
	}
}

func TestThreadAndBatch(t *testing.T) {
	c, _ := Parse([]byte(strings.Replace(good, `kind = "checkpoint"`, `kind = "rebrief"`, 1)), "x")
	start := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	th, err := c.Thread(start, func(t *engine.Thread, s Step, head string, at time.Time) error {
		_, err := t.Rebrief(s.Text, head, at)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := th.CurrentBrief().Text; got != "the toggle next" {
		t.Errorf("a rebrief should be the current brief, got %q", got)
	}
	b := c.Batch(start)
	if len(b.Commits) != 2 || b.To != "b2c3d4e" || b.Stat[0].Path != "toggle.go" || !b.Commits[0].When.After(start) {
		t.Errorf("batch %+v", b)
	}
}

func TestScore(t *testing.T) {
	dark, _ := Parse([]byte(good), "dark")
	plain, _ := Parse([]byte(strings.Replace(good, "checked = true", "checked = false", 1)), "plain")
	r := Score([]Outcome{
		// Right on the toggle, drift let off as support.
		{Case: &dark, Attempts: 1, Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor, "b2c3d4e": engine.CallSupport}},
		// Both right, after a retry.
		{Case: &plain, Attempts: 2, Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor, "b2c3d4e": engine.CallDrift}},
		// No answer at all.
		{Case: &plain, Attempts: 2, Failed: "no draft"},
		// Calls, but the reply was refused: the calls still count.
		{Case: &plain, Attempts: 2, NoReply: "reply refused", Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor, "b2c3d4e": engine.CallDrift}},
	})
	if r.Cases != 2 || r.Checked != 1 || r.Runs != 4 {
		t.Errorf("cases %d checked %d runs %d", r.Cases, r.Checked, r.Runs)
	}
	if r.All != (Tally{Agree: 5, Answered: 6, Total: 8}) {
		t.Errorf("all %+v", r.All)
	}
	if r.Undisputed != (Tally{Agree: 3, Answered: 3, Total: 4}) {
		t.Errorf("undisputed %+v", r.Undisputed)
	}
	if got := r.Confusion[engine.CallDrift]; got[engine.CallSupport] != 1 || got[engine.CallDrift] != 2 || got[None] != 1 {
		t.Errorf("drift row %v", got)
	}
	if r.FirstTry != 1 || r.Retried != 1 || r.Failures["no draft"] != 1 || r.NoReply["reply refused"] != 1 {
		t.Errorf("first %d retried %d no reply %v failures %v", r.FirstTry, r.Retried, r.NoReply, r.Failures)
	}
	if *r.Kinds["build"] != (Tally{Agree: 2, Answered: 3, Total: 4}) {
		t.Errorf("build %+v", *r.Kinds["build"])
	}
	if len(r.Misses) != 1 || r.Misses[0].Got != engine.CallSupport || r.Misses[0].Case != "dark" {
		t.Errorf("misses %+v", r.Misses)
	}
}

func TestScoreMissingCallIsNoCall(t *testing.T) {
	c, _ := Parse([]byte(good), "x")
	r := Score([]Outcome{{Case: &c, Attempts: 1, Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor}}})
	if r.All != (Tally{Agree: 1, Answered: 1, Total: 2}) {
		t.Errorf("all %+v", r.All)
	}
}

func TestMarkdown(t *testing.T) {
	c, _ := Parse([]byte(strings.Replace(good, "checked = true", "checked = false", 1)), "x")
	c.Commits[1].Subject = "a | b"
	md := Score([]Outcome{{Case: &c, Attempts: 1, Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor, "b2c3d4e": engine.CallSupport}}}).Markdown("claude", nil)
	for _, want := range []string{
		"### claude",
		"Not for publishing",
		"| Agreement | 50% (1 of 2) | 100% (1 of 1) |",
		"| drift | 0 | 1 | 0 | 0 |",
		"| x | a \\| b | drift (disputed) | support |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the report is missing %q:\n%s", want, md)
		}
	}
	if Score([]Outcome{{Case: &good2, Attempts: 1}}).Markdown("m", nil) == "" {
		t.Error("empty report")
	}
}

var good2 = Case{Name: "y", Checked: true, Commits: []Labelled{{Hash: "a1b2c3d", Call: engine.CallFor, Kind: "plain"}}}

func TestKappa(t *testing.T) {
	f, s, d := engine.CallFor, engine.CallSupport, engine.CallDrift
	tests := []struct {
		name string
		// pairs are label then got.
		pairs [][2]engine.Call
		want  float64
	}{
		{"perfect agreement is 1", [][2]engine.Call{{f, f}, {s, s}, {d, d}}, 1},
		// Both raters use for and drift half the time each: chance is 0.5, seen 0.5.
		{"agreement no better than chance is 0", [][2]engine.Call{{f, f}, {f, d}, {d, f}, {d, d}}, 0},
		// po 0.8. pe is 3/5 by 4/5 plus 2/5 by 1/5, 0.56: (0.8-0.56)/0.44.
		{"partial agreement", [][2]engine.Call{{f, f}, {f, f}, {f, f}, {d, d}, {d, f}}, (0.8 - 0.56) / 0.44},
		{"no calls are ignored", [][2]engine.Call{{f, f}, {d, d}, {d, None}}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Matrix{}
			for _, p := range tt.pairs {
				m.add(p[0], p[1])
			}
			if got := m.Kappa(); math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("kappa = %v, want %v", got, tt.want)
			}
		})
	}
	if k := (Matrix{}).Kappa(); !math.IsNaN(k) {
		t.Errorf("an empty matrix has kappa %v, want NaN", k)
	}
	if k := (Matrix{f: {f: 3}}).Kappa(); !math.IsNaN(k) {
		t.Errorf("one call all round has kappa %v, want NaN", k)
	}
}

func TestDriftRecallAndPrecision(t *testing.T) {
	f, s, d := engine.CallFor, engine.CallSupport, engine.CallDrift
	// Four drift: three caught, one let off as support. One for called drift.
	m := Matrix{d: {d: 3, s: 1}, f: {f: 4, d: 1}, s: {s: 2}}
	if got := m.Recall(d); got != (Share{3, 4}) {
		t.Errorf("recall = %v, want 3 of 4", got)
	}
	if got := m.Precision(d); got != (Share{3, 4}) {
		t.Errorf("precision = %v, want 3 of 4", got)
	}
	m[d][None] = 2
	if got := m.Recall(d); got != (Share{3, 6}) {
		t.Errorf("recall = %v, want drift that got no call to count as missed", got)
	}
	if got := m.Precision(d); got != (Share{3, 4}) {
		t.Errorf("precision = %v, want no calls to make no difference", got)
	}
	if got := (Matrix{f: {f: 1}}).Recall(d); got.Of != 0 || got.String() != "n/a" {
		t.Errorf("recall with no drift = %v, want n/a", got)
	}
}

func TestBar(t *testing.T) {
	bar := `kappa = 0.6
drift_recall = 0.8
drift_precision = 0.7
no_calls = 0.05
`
	b, err := LoadBar(fstest.MapFS{"c/bar.toml": {Data: []byte(bar)}}, "c")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := LoadBar(fstest.MapFS{}, "c"); b != nil || err != nil {
		t.Errorf("no file should be no bar, got %v %v", b, err)
	}
	for _, bad := range []string{strings.Replace(bar, "0.6", "1.5", 1), bar + "kapa = 0.6", "", strings.Replace(bar, "drift_recall = 0.8\n", "", 1), strings.Replace(bar, "no_calls = 0.05\n", "", 1)} {
		if _, err := LoadBar(fstest.MapFS{"c/bar.toml": {Data: []byte(bad)}}, "c"); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}

	c, _ := Parse([]byte(good), "x")
	right := Outcome{Case: &c, Attempts: 1, Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor, "b2c3d4e": engine.CallDrift}}
	tests := []struct {
		name     string
		outcomes []Outcome
		cleared  bool
	}{
		// The drift commit in good is disputed, so these runs need an undisputed one.
		{"every call right clears it", []Outcome{undisputed(right), undisputed(right)}, true},
		{"one run in four with no calls fails it", []Outcome{undisputed(right), undisputed(right), undisputed(right), {Case: right.Case, Failed: "no draft"}}, false},
		{"drift let off as support fails it", []Outcome{undisputed(Outcome{Case: &c, Attempts: 1, Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor, "b2c3d4e": engine.CallSupport}})}, false},
		{"nothing measured fails it", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Score(tt.outcomes)
			if got := b.Cleared(r); got != tt.cleared {
				t.Errorf("cleared = %v, want %v: %+v", got, tt.cleared, b.Check(r))
			}
			md := r.Markdown("m", b)
			if !strings.Contains(md, "**The bar**") || strings.Contains(md, "✅") == false && tt.cleared {
				t.Errorf("the report doesn't show the bar:\n%s", md)
			}
		})
	}
}

// undisputed is an outcome whose case has no disputed commits.
func undisputed(o Outcome) Outcome {
	c := *o.Case
	c.Commits = append([]Labelled(nil), c.Commits...)
	for i := range c.Commits {
		c.Commits[i].Disputed = false
	}
	o.Case = &c
	return o
}

func TestParseTakesCommitsFromASquash(t *testing.T) {
	s := strings.Replace(good, `"a1b2c3d"`, `"a1b2c3d.1"`, 1)
	s = strings.Replace(s, `"b2c3d4e"`, `"a1b2c3d.10"`, 1)
	if _, err := Parse([]byte(s), "x"); err != nil {
		t.Error(err)
	}
}

// TestTheRealCases loads what make eval does, so a bad label fails here and not the
// next time someone runs it.
func TestTheRealCases(t *testing.T) {
	fsys := os.DirFS("../../testdata/evals")
	cases, err := Load(fsys, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Errorf("%d cases, want at least 20", len(cases))
	}
	if b, err := LoadBar(fsys, "."); err != nil || b == nil {
		t.Errorf("the bar: %v, %v", b, err)
	}
}

// TestTheBarsLines checks each line measures what it's named for, on undisputed
// calls only.
func TestTheBarsLines(t *testing.T) {
	f, s, d := engine.CallFor, engine.CallSupport, engine.CallDrift
	c := Case{Name: "x"}
	got := map[string]engine.Call{}
	add := func(label, call engine.Call, disputed bool) {
		h := fmt.Sprintf("%07x", len(c.Commits)+1)
		c.Commits = append(c.Commits, Labelled{Hash: h, Call: label, Kind: "plain", Disputed: disputed})
		got[h] = call
	}
	// Two of four drift caught, and two of three drift calls right.
	for _, p := range [][2]engine.Call{{d, d}, {d, d}, {d, s}, {d, f}, {f, d}, {f, f}, {s, s}} {
		add(p[0], p[1], false)
	}
	// Disputed calls, all wrong, that mustn't count.
	for range 5 {
		add(d, f, true)
		add(f, d, true)
	}
	r := Score([]Outcome{{Case: &c, Attempts: 1, Calls: got}})
	want := []Line{
		// po is 4/7. Labels are 2 for, 1 support and 4 drift, calls 2, 2 and 3, so pe is
		// (2*2 + 1*2 + 4*3) / 49: 10 / 31, 0.3226 cut short.
		{"Cohen's kappa", "at least 0.300", "0.322", true},
		{"Drift caught", "at least 50%", "50% (2 of 4)", true},
		{"Drift calls that were drift", "at least 67%", "66.7% (2 of 3)", false},
		{"Runs with no calls", "at most 0%", "0% (0 of 1)", true},
	}
	lines := Bar{Kappa: 0.3, DriftRecall: 0.5, DriftPrecision: 0.67}.Check(r)
	if !slices.Equal(lines, want) {
		t.Errorf("got  %+v\nwant %+v", lines, want)
	}
	if md := r.Markdown("m", &Bar{DriftPrecision: 0.67}); !strings.Contains(md, "| at least 67% | 66.7% (2 of 3) | ❌ |") {
		t.Errorf("a near miss reads as a pass:\n%s", md)
	}
}

func TestAPartialReportIsntHeldToTheBar(t *testing.T) {
	c, _ := Parse([]byte(good), "x")
	r := Score([]Outcome{undisputed(Outcome{Case: &c, Attempts: 1, Calls: map[string]engine.Call{"a1b2c3d": engine.CallFor, "b2c3d4e": engine.CallDrift}})})
	b := Bar{}
	if !b.Cleared(r) {
		t.Fatal("a perfect run should clear a bar of nothing")
	}
	r.Partial = "stopped after 1 of 32 runs"
	md := r.Markdown("m", &b)
	if b.Cleared(r) || strings.Contains(md, "✅") || !strings.Contains(md, "**Not held to the bar:** stopped after 1 of 32 runs.") {
		t.Errorf("a partial run was held to the bar:\n%s", md)
	}
}

func TestScoreTakesRunsInAnyOrder(t *testing.T) {
	a, _ := Parse([]byte(good), "a")
	b, _ := Parse([]byte(good), "b")
	wrong := map[string]engine.Call{"a1b2c3d": engine.CallDrift, "b2c3d4e": engine.CallDrift}
	other := map[string]engine.Call{"a1b2c3d": engine.CallSupport, "b2c3d4e": engine.CallDrift}
	r := Score([]Outcome{{Case: &b, Calls: wrong}, {Case: &a, Run: 2, Calls: wrong}, {Case: &a, Run: 1, Calls: other}, {Case: &a, Calls: wrong}})
	var got []string
	for _, m := range r.Misses {
		got = append(got, fmt.Sprintf("%s %s %d", m.Case, m.Got, m.Times))
	}
	if want := []string{"a drift 2", "a support 1", "b drift 1"}; !slices.Equal(got, want) {
		t.Errorf("misses %q, want %q", got, want)
	}
	if md := r.Markdown("m", nil); !strings.Contains(md, "| a | add theme toggle | for | drift (2 times) |") {
		t.Errorf("the repeat isn't shown:\n%s", md)
	}
}

func TestANearMissNeverReadsAsThere(t *testing.T) {
	for f, want := range map[float64]string{0.6096: "0.609", 0.61: "0.610", 0.29: "0.290", 1: "1.000", -0.2: "-0.200"} {
		if got := num(f); got != want {
			t.Errorf("num(%v) = %s, want %s", f, got, want)
		}
	}
}

func TestBatchHasEachCommitsFiles(t *testing.T) {
	s := strings.Replace(good, "disputed = true\n", "disputed = true\nfiles = [{ path = \"vite.config.ts\", added = 40, deleted = 0 }]\n", 1)
	c, err := Parse([]byte(s), "x")
	if err != nil {
		t.Fatal(err)
	}
	b := c.Batch(time.Time{})
	if fs := b.Files["b2c3d4e"]; len(b.Files) != 1 || len(fs) != 1 || fs[0] != (engine.FileStat{Path: "vite.config.ts", Added: 40}) || b.PerCommit() {
		t.Errorf("files %+v, per commit %v", b.Files, b.PerCommit())
	}
	if _, err := Parse([]byte(strings.Replace(s, "added = 40", "added = -4", 1)), "x"); err == nil {
		t.Error("a negative count in a commit's files should be refused")
	}
}

// TestTheRealCasesSayWhatEachCommitChanged keeps the cases on the prompt a real draft
// gets.
func TestTheRealCasesSayWhatEachCommitChanged(t *testing.T) {
	cases, err := Load(os.DirFS("../../testdata/evals"), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if !c.Batch(time.Time{}).PerCommit() {
			t.Errorf("%s: a commit has no files", c.Name)
		}
	}
}
