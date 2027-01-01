package eval

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// Outcome is what one run of a case came back with.
type Outcome struct {
	Case *Case
	// Run is which run of the case it was, from 0.
	Run int
	// Calls are the judge's calls, by commit hash. Empty when Failed is set.
	Calls map[string]engine.Call
	// Failed says why there were no calls: "no draft" or "model error". Empty when the judge made its calls.
	Failed string
	// NoReply says why there were calls but no draft: "nothing to say" or "reply
	// refused". The calls still count.
	NoReply string
	// Attempts is how many times the judge was asked.
	Attempts int
}

// None is the column for a commit that got no call because the run failed.
const None engine.Call = "none"

var calls = []engine.Call{engine.CallFor, engine.CallSupport, engine.CallDrift}

// Tally counts agreement over a set of labelled commits.
type Tally struct {
	Agree, Answered, Total int
}

func (t *Tally) add(label, got engine.Call) {
	t.Total++
	if got == None {
		return
	}
	t.Answered++
	if got == label {
		t.Agree++
	}
}

// Rate is agreement over the commits that got a call.
func (t Tally) Rate() float64 { return ratio(t.Agree, t.Answered) }

// Strict is agreement over every commit, so a run with no answer counts against it.
func (t Tally) Strict() float64 { return ratio(t.Agree, t.Total) }

func ratio(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}

// Matrix counts label by got, with None for no call.
type Matrix map[engine.Call]map[engine.Call]int

func (m Matrix) add(label, got engine.Call) {
	if m[label] == nil {
		m[label] = map[engine.Call]int{}
	}
	m[label][got]++
}

// Kappa is Cohen's kappa over the commits that got a call: agreement corrected for
// what two raters would agree on by chance, given how often each uses each call.
// It's NaN when there's nothing to measure or chance alone explains everything.
func (m Matrix) Kappa() float64 {
	n, agree := 0, 0
	rows, cols := map[engine.Call]int{}, map[engine.Call]int{}
	for _, l := range calls {
		for _, g := range calls {
			c := m[l][g]
			n += c
			rows[l] += c
			cols[g] += c
			if l == g {
				agree += c
			}
		}
	}
	if n == 0 {
		return math.NaN()
	}
	po := float64(agree) / float64(n)
	pe := 0.0
	for _, c := range calls {
		pe += float64(rows[c]) / float64(n) * float64(cols[c]) / float64(n)
	}
	if pe == 1 {
		return math.NaN()
	}
	return (po - pe) / (1 - pe)
}

// Share is so many out of so many.
type Share struct{ N, Of int }

// Rate is the share as a fraction, and 0 of nothing is 0.
func (s Share) Rate() float64 { return ratio(s.N, s.Of) }

// String shows the counts too: with this few commits a percentage alone hides how
// little it takes to move it.
func (s Share) String() string {
	if s.Of == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%s (%d of %d)", share(s.Rate()), s.N, s.Of)
}

// Recall is how many commits labelled c were called c. One that got no call was
// missed, so a run with no answer can't make a judge look better.
func (m Matrix) Recall(c engine.Call) Share {
	s := Share{N: m[c][c], Of: m[c][None]}
	for _, g := range calls {
		s.Of += m[c][g]
	}
	return s
}

// Precision is how many commits called c were labelled c.
func (m Matrix) Precision(c engine.Call) Share {
	s := Share{N: m[c][c]}
	for _, l := range calls {
		s.Of += m[l][c]
	}
	return s
}

// Miss is a commit the judge called differently from the label, and in how many runs
// it made that same call.
type Miss struct {
	Case  string
	Label Labelled
	Got   engine.Call
	Times int
}

// Report is everything measured over a set of outcomes.
type Report struct {
	// Setup says what was judging, like the pundit and the prompts' version.
	Setup string
	// Partial says why this isn't every case. A partial report isn't held to the
	// bar: the cases left out could be the ones that fail it.
	Partial              string
	Cases, Checked, Runs int
	All, Undisputed      Tally
	// Confusion is over every commit. Settled leaves out the disputed ones, and
	// is what the bar is held to.
	Confusion, Settled Matrix
	Kinds              map[string]*Tally
	// FirstTry is runs that answered on the first attempt. Retried is runs that
	// answered on the second. NoReply and Failures count the rest by reason.
	FirstTry, Retried int
	NoReply, Failures map[string]int
	Misses            []Miss
}

// Score compares every outcome's calls with its case's labels. The order the runs
// finished in makes no difference.
func Score(outcomes []Outcome) Report {
	outcomes = slices.Clone(outcomes)
	slices.SortStableFunc(outcomes, func(a, b Outcome) int {
		return cmp.Or(cmp.Compare(a.Case.Name, b.Case.Name), cmp.Compare(a.Run, b.Run))
	})
	r := Report{
		Confusion: Matrix{},
		Settled:   Matrix{},
		Kinds:     map[string]*Tally{},
		NoReply:   map[string]int{},
		Failures:  map[string]int{},
		Runs:      len(outcomes),
	}
	seen := map[*Case]bool{}
	for _, o := range outcomes {
		if !seen[o.Case] {
			seen[o.Case] = true
			r.Cases++
			if o.Case.Checked {
				r.Checked++
			}
		}
		switch {
		case o.Failed != "":
			r.Failures[o.Failed]++
		case o.NoReply != "":
			r.NoReply[o.NoReply]++
		case o.Attempts <= 1:
			r.FirstTry++
		default:
			r.Retried++
		}
		for _, l := range o.Case.Commits {
			got := None
			if o.Failed == "" {
				if c, ok := o.Calls[l.Hash]; ok {
					got = c
				}
			}
			r.All.add(l.Call, got)
			r.Confusion.add(l.Call, got)
			if !l.Disputed {
				r.Undisputed.add(l.Call, got)
				r.Settled.add(l.Call, got)
			}
			if r.Kinds[l.Kind] == nil {
				r.Kinds[l.Kind] = &Tally{}
			}
			r.Kinds[l.Kind].add(l.Call, got)
			if got != None && got != l.Call {
				r.miss(Miss{Case: o.Case.Name, Label: l, Got: got, Times: 1})
			}
		}
	}
	return r
}

// miss records m, or counts it again if an earlier run made the same call.
func (r *Report) miss(m Miss) {
	for i, have := range r.Misses {
		if have.Case == m.Case && have.Label.Hash == m.Label.Hash && have.Got == m.Got {
			r.Misses[i].Times++
			return
		}
	}
	r.Misses = append(r.Misses, m)
}

// NoCalls is the share of runs that came back with no calls at all.
func (r Report) NoCalls() Share {
	n := 0
	for _, c := range r.Failures {
		n += c
	}
	return Share{n, r.Runs}
}

// Markdown writes the report as a page section, ready to paste into docs/evals.md.
// With a bar, it says line by line whether the bar was cleared.
func (r Report) Markdown(title string, bar *Bar) string {
	var s strings.Builder
	fmt.Fprintf(&s, "### %s\n\n", title)
	if r.Checked < r.Cases {
		fmt.Fprintf(&s, "> **Not for publishing:** %d of %d cases have been checked by a person. The rest are draft labels.\n\n", r.Checked, r.Cases)
	}
	fmt.Fprintf(&s, "%s, %s.\n\n", plural(r.Cases, "case", "cases"), plural(r.Runs, "run", "runs"))
	if r.Setup != "" {
		fmt.Fprintf(&s, "%s\n\n", r.Setup)
	}

	switch {
	case r.Partial != "":
		fmt.Fprintf(&s, "**Not held to the bar:** %s.\n\n", r.Partial)
	case bar != nil:
		s.WriteString("**The bar**, on undisputed calls:\n\n| | Needs | Got | |\n| --- | --- | --- | --- |\n")
		for _, c := range bar.Check(r) {
			mark := "✅"
			if !c.Pass {
				mark = "❌"
			}
			fmt.Fprintf(&s, "| %s | %s | %s | %s |\n", c.Name, c.Needs, c.Got, mark)
		}
		s.WriteString("\n")
	}

	s.WriteString("| | All calls | Undisputed |\n| --- | --- | --- |\n")
	fmt.Fprintf(&s, "| Cohen's kappa | %s | %s |\n", num(r.Confusion.Kappa()), num(r.Settled.Kappa()))
	fmt.Fprintf(&s, "| Agreement | %s | %s |\n", pct(r.All.Rate(), r.All.Agree, r.All.Answered), pct(r.Undisputed.Rate(), r.Undisputed.Agree, r.Undisputed.Answered))
	fmt.Fprintf(&s, "| Agreement over every commit | %s | %s |\n", pct(r.All.Strict(), r.All.Agree, r.All.Total), pct(r.Undisputed.Strict(), r.Undisputed.Agree, r.Undisputed.Total))
	fmt.Fprintf(&s, "| Drift caught (recall) | %s | %s |\n", r.Confusion.Recall(engine.CallDrift), r.Settled.Recall(engine.CallDrift))
	fmt.Fprintf(&s, "| Drift calls that were drift (precision) | %s | %s |\n\n", r.Confusion.Precision(engine.CallDrift), r.Settled.Precision(engine.CallDrift))

	s.WriteString("**What the judge called, by label.** For or support where a person said drift is drift that got away. Drift where a person said for or support is crying wolf.\n\n")
	s.WriteString("| Label | for | support | drift | no call |\n| --- | --- | --- | --- | --- |\n")
	for _, l := range calls {
		row := r.Confusion[l]
		fmt.Fprintf(&s, "| %s | %d | %d | %d | %d |\n", l, row[engine.CallFor], row[engine.CallSupport], row[engine.CallDrift], row[None])
	}
	s.WriteString("\n")

	s.WriteString("**By kind.**\n\n| Kind | Agreement |\n| --- | --- |\n")
	for _, k := range Kinds {
		if t := r.Kinds[k]; t != nil {
			fmt.Fprintf(&s, "| %s | %s |\n", k, pct(t.Rate(), t.Agree, t.Answered))
		}
	}
	s.WriteString("\n")

	fmt.Fprintf(&s, "**Answers.** First try: %d. After the retry: %d.", r.FirstTry, r.Retried)
	writeCounts(&s, "Calls but no draft", r.NoReply)
	writeCounts(&s, "No calls", r.Failures)
	s.WriteString("\n")

	if len(r.Misses) > 0 {
		s.WriteString("\n**Where it disagreed.**\n\n| Case | Commit | Label | Called |\n| --- | --- | --- | --- |\n")
		for _, m := range r.Misses {
			label := string(m.Label.Call)
			if m.Label.Disputed {
				label += " (disputed)"
			}
			got := string(m.Got)
			if m.Times > 1 {
				got += fmt.Sprintf(" (%d times)", m.Times)
			}
			fmt.Fprintf(&s, "| %s | %s | %s | %s |\n", m.Case, cell(m.Label.Subject), label, got)
		}
	}
	return s.String()
}

func writeCounts(s *strings.Builder, what string, counts map[string]int) {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(s, " %s, %s: %d.", what, k, counts[k])
	}
}

func pct(rate float64, n, d int) string {
	if d == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.0f%% (%d of %d)", rate*100, n, d)
}

// share shows a tenth of a percent when there is one, so 79.6% never reads as 80%
// beside a bar it missed.
func share(f float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", f*100), ".0") + "%"
}

func num(f float64) string {
	if math.IsNaN(f) {
		return "n/a"
	}
	// Cut short, not rounded, so a kappa just under the bar never reads as on it. The
	// nudge is for fractions like 0.61 that a float holds as slightly less.
	return fmt.Sprintf("%.3f", math.Floor(f*1000+1e-6)/1000)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// cell keeps a subject from breaking the table.
func cell(s string) string {
	return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s)
}
