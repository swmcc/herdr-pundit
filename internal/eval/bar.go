package eval

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// BarFile is the bar's file name in the cases directory. It's committed, so git
// shows it was set before the results it judges. See docs/evals.md.
const BarFile = "bar.toml"

// Bar is what a model has to clear on undisputed calls.
type Bar struct {
	// Kappa is the least Cohen's kappa.
	Kappa float64 `toml:"kappa"`
	// DriftRecall is the least share of drift caught.
	DriftRecall float64 `toml:"drift_recall"`
	// DriftPrecision is the least share of drift calls that were drift.
	DriftPrecision float64 `toml:"drift_precision"`
	// NoCalls is the most share of runs that came back with no calls.
	NoCalls float64 `toml:"no_calls"`
}

// LoadBar reads the bar from the cases directory. No file means no bar.
func LoadBar(fsys fs.FS, dir string) (*Bar, error) {
	data, err := fs.ReadFile(fsys, path.Join(dir, BarFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading the bar: %w", err)
	}
	var b Bar
	if err := decodeStrict(data, &b); err != nil {
		return nil, fmt.Errorf("%s: %w", BarFile, err)
	}
	for name, v := range map[string]float64{"kappa": b.Kappa, "drift_recall": b.DriftRecall, "drift_precision": b.DriftPrecision, "no_calls": b.NoCalls} {
		if v < 0 || v > 1 {
			return nil, fmt.Errorf("%s: %s is %v, it has to be between 0 and 1", BarFile, name, v)
		}
	}
	return &b, nil
}

// Line is one line of the bar and how the report did against it.
type Line struct {
	Name, Needs, Got string
	Pass             bool
}

// Check holds the report to the bar. Something that can't be measured doesn't
// pass.
func (b Bar) Check(r Report) []Line {
	at := func(name string, want, got float64, show func(float64) string) Line {
		return Line{name, "at least " + show(want), show(got), !math.IsNaN(got) && got >= want}
	}
	noCalls := r.NoCalls()
	return []Line{
		at("Cohen's kappa", b.Kappa, r.Settled.Kappa(), num),
		at("Drift caught", b.DriftRecall, r.Settled.Recall(engine.CallDrift), share),
		at("Drift calls that were drift", b.DriftPrecision, r.Settled.Precision(engine.CallDrift), share),
		{"Runs with no calls", "at most " + share(b.NoCalls), share(noCalls), r.Runs > 0 && noCalls <= b.NoCalls},
	}
}

// Cleared is whether every line passed.
func (b Bar) Cleared(r Report) bool {
	for _, l := range b.Check(r) {
		if !l.Pass {
			return false
		}
	}
	return true
}
