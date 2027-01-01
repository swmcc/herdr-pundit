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
	Kappa float64
	// DriftRecall is the least share of drift caught.
	DriftRecall float64
	// DriftPrecision is the least share of drift calls that were drift.
	DriftPrecision float64
	// NoCalls is the most share of runs that came back with no calls.
	NoCalls float64
}

// LoadBar reads the bar from the cases directory. No file means no bar. A file has to
// set every line, so one left out can't quietly lower the bar to nothing.
func LoadBar(fsys fs.FS, dir string) (*Bar, error) {
	data, err := fs.ReadFile(fsys, path.Join(dir, BarFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading the bar: %w", err)
	}
	var f struct {
		Kappa          *float64 `toml:"kappa"`
		DriftRecall    *float64 `toml:"drift_recall"`
		DriftPrecision *float64 `toml:"drift_precision"`
		NoCalls        *float64 `toml:"no_calls"`
	}
	if err := decodeStrict(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", BarFile, err)
	}
	for _, l := range []struct {
		name string
		v    *float64
	}{{"kappa", f.Kappa}, {"drift_recall", f.DriftRecall}, {"drift_precision", f.DriftPrecision}, {"no_calls", f.NoCalls}} {
		if l.v == nil {
			return nil, fmt.Errorf("%s: %s is missing", BarFile, l.name)
		}
		if *l.v < 0 || *l.v > 1 {
			return nil, fmt.Errorf("%s: %s is %v, it has to be between 0 and 1", BarFile, l.name, *l.v)
		}
	}
	return &Bar{Kappa: *f.Kappa, DriftRecall: *f.DriftRecall, DriftPrecision: *f.DriftPrecision, NoCalls: *f.NoCalls}, nil
}

// Line is one line of the bar and how the report did against it.
type Line struct {
	Name, Needs, Got string
	Pass             bool
}

// Check holds the report to the bar. Something that can't be measured doesn't
// pass.
func (b Bar) Check(r Report) []Line {
	at := func(name string, want float64, got Share) Line {
		return Line{name, "at least " + share(want), got.String(), got.Of > 0 && got.Rate() >= want}
	}
	kappa := r.Settled.Kappa()
	noCalls := r.NoCalls()
	return []Line{
		{"Cohen's kappa", "at least " + num(b.Kappa), num(kappa), !math.IsNaN(kappa) && kappa >= b.Kappa},
		at("Drift caught", b.DriftRecall, r.Settled.Recall(engine.CallDrift)),
		at("Drift calls that were drift", b.DriftPrecision, r.Settled.Precision(engine.CallDrift)),
		{"Runs with no calls", "at most " + share(b.NoCalls), noCalls.String(), noCalls.Of > 0 && noCalls.Rate() <= b.NoCalls},
	}
}

// Cleared is whether every line passed, over all the cases.
func (b Bar) Cleared(r Report) bool {
	if r.Partial != "" {
		return false
	}
	for _, l := range b.Check(r) {
		if !l.Pass {
			return false
		}
	}
	return true
}
