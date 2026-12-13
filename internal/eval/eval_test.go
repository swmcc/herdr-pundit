package eval

import (
	"math"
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
	th, err := c.Thread(start)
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
	if got := m.Recall(d); got != 0.75 {
		t.Errorf("recall = %v, want 0.75", got)
	}
	if got := m.Precision(d); got != 0.75 {
		t.Errorf("precision = %v, want 0.75", got)
	}
	if got := (Matrix{f: {f: 1}}).Recall(d); !math.IsNaN(got) {
		t.Errorf("recall with no drift = %v, want NaN", got)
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
	for _, bad := range []string{"kappa = 1.5", "kapa = 0.6"} {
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
