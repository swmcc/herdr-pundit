// Package eval measures whether the judge's calls agree with a person's. Cases are
// TOML files of labelled commits. Running them is the caller's job: this package
// loads them, builds what the pipeline needs and scores what came back. See
// docs/evals.md.
package eval

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// Kinds are the kinds of commit a case can label, so results can be broken down
// by the ones where drift hides.
var Kinds = []string{"plain", "deps", "refactor", "build", "tests", "wander", "rebrief", "vague", "docs"}

// Case is one brief, what happened to it and a batch of labelled commits.
type Case struct {
	// Name is the file name without .toml.
	Name    string     `toml:"-"`
	Brief   string     `toml:"brief"`
	Source  string     `toml:"source"`
	Checked bool       `toml:"checked"`
	Steps   []Step     `toml:"steps"`
	Commits []Labelled `toml:"commits"`
	Stat    []Stat     `toml:"stat"`
}

// Step is a checkpoint or a rebrief made before the batch.
type Step struct {
	Kind string `toml:"kind"`
	Text string `toml:"text"`
}

// Labelled is a commit and the call a person would make on it.
type Labelled struct {
	Hash     string      `toml:"hash"`
	Subject  string      `toml:"subject"`
	Call     engine.Call `toml:"call"`
	Reason   string      `toml:"reason"`
	Kind     string      `toml:"kind"`
	Disputed bool        `toml:"disputed"`
	// Files is what this commit changed by itself.
	Files []Stat `toml:"files"`
}

// Stat is one line of a diff stat, the batch's or a commit's.
type Stat struct {
	Path    string `toml:"path"`
	Added   int    `toml:"added"`
	Deleted int    `toml:"deleted"`
	Binary  bool   `toml:"binary"`
}

// hashRE takes a commit unpacked from a squash too, like a41c9e2.1 (ADR 0016).
var hashRE = regexp.MustCompile(`^[0-9a-f]{7,40}(\.[0-9]+)?$`)

// Load reads every .toml case in dir, sorted by name. A case that doesn't parse or
// doesn't make sense is an error naming the file, so a typo can't quietly drop a
// label.
func Load(fsys fs.FS, dir string) ([]Case, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("reading the cases: %w", err)
	}
	var cases []Case
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".toml" || e.Name() == BarFile {
			continue
		}
		data, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", e.Name(), err)
		}
		c, err := Parse(data, strings.TrimSuffix(e.Name(), ".toml"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		cases = append(cases, c)
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("there are no cases in %s", dir)
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].Name < cases[j].Name })
	return cases, nil
}

// Parse reads one case. Unknown keys are an error.
func Parse(data []byte, name string) (Case, error) {
	var c Case
	if err := decodeStrict(data, &c); err != nil {
		return Case{}, err
	}
	c.Name = name
	return c, c.validate()
}

// decodeStrict decodes TOML and refuses keys it doesn't know, naming them.
func decodeStrict(data []byte, v any) error {
	d := toml.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		return nil
	}
	var strict *toml.StrictMissingError
	if errors.As(err, &strict) {
		keys := make([]string, 0, len(strict.Errors))
		for _, e := range strict.Errors {
			keys = append(keys, strings.Join(e.Key(), "."))
		}
		return fmt.Errorf("unknown key %s", strings.Join(keys, ", "))
	}
	var decode *toml.DecodeError
	if errors.As(err, &decode) {
		row, col := decode.Position()
		return fmt.Errorf("line %d, column %d: %v", row, col, decode)
	}
	return err
}

func (c Case) validate() error {
	if strings.TrimSpace(c.Brief) == "" {
		return errors.New("there's no brief")
	}
	if strings.TrimSpace(c.Source) == "" {
		return errors.New("there's no source")
	}
	if len(c.Commits) == 0 {
		return errors.New("there are no commits")
	}
	for _, s := range c.Steps {
		if s.Kind != string(engine.KindCheckpoint) && s.Kind != string(engine.KindRebrief) {
			return fmt.Errorf("step kind %q isn't checkpoint or rebrief", s.Kind)
		}
		if strings.TrimSpace(s.Text) == "" {
			return fmt.Errorf("a %s has no text", s.Kind)
		}
	}
	seen := map[string]bool{}
	for _, l := range c.Commits {
		if !hashRE.MatchString(l.Hash) {
			return fmt.Errorf("commit %q isn't a hash", l.Hash)
		}
		for h := range seen {
			if clash(h, l.Hash) {
				return fmt.Errorf("commits %s and %s can't be told apart", h, l.Hash)
			}
		}
		seen[l.Hash] = true
		if strings.TrimSpace(l.Subject) == "" {
			return fmt.Errorf("commit %s has no subject", l.Hash)
		}
		if !l.Call.Valid() {
			return fmt.Errorf("commit %s has call %q, not for, support or drift", l.Hash, l.Call)
		}
		if strings.TrimSpace(l.Reason) == "" {
			return fmt.Errorf("commit %s has no reason", l.Hash)
		}
		if !validKind(l.Kind) {
			return fmt.Errorf("commit %s has kind %q, not one of %s", l.Hash, l.Kind, strings.Join(Kinds, ", "))
		}
	}
	stats := slices.Clone(c.Stat)
	for _, l := range c.Commits {
		stats = append(stats, l.Files...)
	}
	for _, st := range stats {
		if strings.TrimSpace(st.Path) == "" {
			return errors.New("a stat line has no path")
		}
		if st.Added < 0 || st.Deleted < 0 {
			return fmt.Errorf("stat for %s has a negative count", st.Path)
		}
	}
	return nil
}

// clash is whether two hashes could be taken for each other: the same, or one the
// start of the other. Commits from one squash only differ after the dot.
func clash(a, b string) bool {
	ha, na, _ := strings.Cut(a, ".")
	hb, nb, _ := strings.Cut(b, ".")
	return (strings.HasPrefix(ha, hb) || strings.HasPrefix(hb, ha)) && (na == nb || na == "" || nb == "")
}

func validKind(k string) bool {
	for _, want := range Kinds {
		if k == want {
			return true
		}
	}
	return false
}

// base is the ref a case's thread starts at. Cases have no repository, so it only
// has to be consistent.
const base = "0000000"

// Thread is the thread a case's batch is judged in: the brief written at start, then
// each step a minute apart. add puts a step in the thread, because what a checkpoint
// leaves there includes the pundit's own verdict on it.
func (c Case) Thread(start time.Time, add func(t *engine.Thread, s Step, head string, at time.Time) error) (engine.Thread, error) {
	t := engine.NewThread("eval-"+c.Name, "", c.Name, "", nil, c.Brief, base, start)
	for i, s := range c.Steps {
		if err := add(&t, s, base, start.Add(time.Duration(i+1)*time.Minute)); err != nil {
			return engine.Thread{}, fmt.Errorf("case %s, step %d: %w", c.Name, i+1, err)
		}
	}
	return t, nil
}

// Batch is the case's commits as the pipeline sees them, a minute apart from start.
func (c Case) Batch(start time.Time) engine.Batch {
	b := engine.Batch{From: base}
	for i, l := range c.Commits {
		b.Commits = append(b.Commits, engine.Commit{Hash: l.Hash, Subject: l.Subject, When: start.Add(time.Duration(i+1) * time.Minute)})
	}
	b.Stat = fileStats(c.Stat)
	for _, l := range c.Commits {
		// A commit with none, like one out of a squash, leaves the prompt with the
		// batch's files, as a real one would.
		if len(l.Files) > 0 {
			if b.Files == nil {
				b.Files = map[string][]engine.FileStat{}
			}
			b.Files[l.Hash] = fileStats(l.Files)
		}
	}
	b.To = c.Commits[len(c.Commits)-1].Hash
	return b
}

func fileStats(stats []Stat) []engine.FileStat {
	var fs []engine.FileStat
	for _, s := range stats {
		fs = append(fs, engine.FileStat{Path: s.Path, Added: s.Added, Deleted: s.Deleted, Binary: s.Binary})
	}
	return fs
}
