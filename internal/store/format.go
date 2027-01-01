package store

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// formatVersion is the version of the on-disk format written now. Bump it when the
// format changes in a way an older pundit can't read, keep reading the old one,
// and add a fixture for the new one in testdata/.
const formatVersion = 1

// These types are the on-disk format. They copy the engine's types on purpose:
// the JSON names are fixed here, so renaming an engine field is a compile error in
// the mapping below, not a thread that quietly loses its history.

type threadFile struct {
	Version     int         `json:"version"`
	ID          string      `json:"id"`
	Repo        string      `json:"repo"`
	Space       string      `json:"space,omitempty"`
	Pundit      string      `json:"pundit,omitempty"`
	Outlets     []string    `json:"outlets,omitempty"`
	Instruction string      `json:"instruction,omitempty"`
	Entries     []entryFile `json:"entries,omitempty"`
	Ended       bool        `json:"ended,omitempty"`
}

type entryFile struct {
	Kind        string     `json:"kind"`
	Text        string     `json:"text"`
	At          time.Time  `json:"at"`
	Head        string     `json:"head,omitempty"`
	Pundit      string     `json:"pundit,omitempty"`
	Calls       []callFile `json:"calls,omitempty"`
	Description string     `json:"description,omitempty"`
	OffBrief    bool       `json:"off_brief,omitempty"`
	Verdict     string     `json:"verdict,omitempty"`
	// DraftID was added without a version bump, like a draft's OneOff: it's optional
	// and an older pundit ignores it.
	DraftID string            `json:"draft_id,omitempty"`
	Refs    map[string]string `json:"refs,omitempty"`
}

type callFile struct {
	Commit commitFile `json:"commit"`
	Call   string     `json:"call"`
}

type commitFile struct {
	Hash    string    `json:"hash"`
	Subject string    `json:"subject"`
	When    time.Time `json:"when"`
}

type statFile struct {
	Path    string `json:"path"`
	Added   int    `json:"added,omitempty"`
	Deleted int    `json:"deleted,omitempty"`
	Binary  bool   `json:"binary,omitempty"`
}

type batchFile struct {
	Commits []commitFile `json:"commits,omitempty"`
	Stat    []statFile   `json:"stat,omitempty"`
	From    string       `json:"from,omitempty"`
	To      string       `json:"to,omitempty"`
}

type draftFile struct {
	Version  int       `json:"version"`
	ID       string    `json:"id"`
	ThreadID string    `json:"thread_id"`
	Entry    entryFile `json:"entry"`
	Batch    batchFile `json:"batch"`
	Score    string    `json:"score,omitempty"`
	Created  time.Time `json:"created"`
	Attempts int       `json:"attempts,omitempty"`
	// OneOff was added without a version bump: it's optional, a draft without it
	// has no one-off instruction, and an older pundit ignores it.
	OneOff string `json:"one_off,omitempty"`
}

// checkVersion refuses a file this pundit can't read, rather than guessing.
func checkVersion(data []byte) error {
	var v struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("not a pundit file: %w", err)
	}
	switch {
	case v.Version == 0:
		return fmt.Errorf("the file has no format version")
	case v.Version > formatVersion:
		return fmt.Errorf("the file is format version %d and this pundit reads up to %d, so it was written by a newer pundit", v.Version, formatVersion)
	}
	return nil
}

func encodeThread(t engine.Thread) ([]byte, error) {
	f := threadFile{
		Version:     formatVersion,
		ID:          t.ID,
		Repo:        t.Repo,
		Space:       t.Space,
		Pundit:      t.Pundit,
		Outlets:     nilIfEmpty(t.Outlets),
		Instruction: t.Instruction,
		Ended:       t.Ended,
	}
	for _, e := range t.Entries {
		f.Entries = append(f.Entries, toEntryFile(e))
	}
	return marshal(f)
}

func decodeThread(data []byte) (engine.Thread, error) {
	if err := checkVersion(data); err != nil {
		return engine.Thread{}, err
	}
	var f threadFile
	if err := json.Unmarshal(data, &f); err != nil {
		return engine.Thread{}, err
	}
	t := engine.Thread{
		ID:          f.ID,
		Repo:        f.Repo,
		Space:       f.Space,
		Pundit:      f.Pundit,
		Outlets:     nilIfEmpty(f.Outlets),
		Instruction: f.Instruction,
		Ended:       f.Ended,
	}
	for _, e := range f.Entries {
		t.Entries = append(t.Entries, fromEntryFile(e))
	}
	return t, nil
}

func encodeDraft(d Draft) ([]byte, error) {
	return marshal(draftFile{
		Version:  formatVersion,
		ID:       d.ID,
		ThreadID: d.ThreadID,
		Entry:    toEntryFile(d.Entry),
		Batch:    toBatchFile(d.Batch),
		Score:    d.Score,
		Created:  d.Created,
		Attempts: d.Attempts,
		OneOff:   d.OneOff,
	})
}

func decodeDraft(data []byte) (Draft, error) {
	if err := checkVersion(data); err != nil {
		return Draft{}, err
	}
	var f draftFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Draft{}, err
	}
	return Draft{
		ID:       f.ID,
		ThreadID: f.ThreadID,
		Entry:    fromEntryFile(f.Entry),
		Batch:    fromBatchFile(f.Batch),
		Score:    f.Score,
		Created:  f.Created,
		Attempts: f.Attempts,
		OneOff:   f.OneOff,
	}, nil
}

func toEntryFile(e engine.Entry) entryFile {
	f := entryFile{
		Kind:        string(e.Kind),
		Text:        e.Text,
		At:          e.At,
		Head:        e.Head,
		Pundit:      e.Pundit,
		Description: e.Description,
		OffBrief:    e.OffBrief,
		Verdict:     e.Verdict,
		DraftID:     e.DraftID,
	}
	for _, c := range e.Calls {
		f.Calls = append(f.Calls, callFile{Commit: toCommitFile(c.Commit), Call: string(c.Call)})
	}
	if len(e.Refs) > 0 {
		f.Refs = e.Refs
	}
	return f
}

func fromEntryFile(f entryFile) engine.Entry {
	e := engine.Entry{
		Kind:        engine.Kind(f.Kind),
		Text:        f.Text,
		At:          f.At,
		Head:        f.Head,
		Pundit:      f.Pundit,
		Description: f.Description,
		OffBrief:    f.OffBrief,
		Verdict:     f.Verdict,
		DraftID:     f.DraftID,
	}
	for _, c := range f.Calls {
		e.Calls = append(e.Calls, engine.CommitCall{Commit: fromCommitFile(c.Commit), Call: engine.Call(c.Call)})
	}
	if len(f.Refs) > 0 {
		e.Refs = f.Refs
	}
	return e
}

func toCommitFile(c engine.Commit) commitFile {
	return commitFile{Hash: c.Hash, Subject: c.Subject, When: c.When}
}

func fromCommitFile(f commitFile) engine.Commit {
	return engine.Commit{Hash: f.Hash, Subject: f.Subject, When: f.When}
}

func toBatchFile(b engine.Batch) batchFile {
	f := batchFile{From: b.From, To: b.To}
	for _, c := range b.Commits {
		f.Commits = append(f.Commits, toCommitFile(c))
	}
	for _, s := range b.Stat {
		f.Stat = append(f.Stat, statFile{Path: s.Path, Added: s.Added, Deleted: s.Deleted, Binary: s.Binary})
	}
	return f
}

func fromBatchFile(f batchFile) engine.Batch {
	b := engine.Batch{From: f.From, To: f.To}
	for _, c := range f.Commits {
		b.Commits = append(b.Commits, fromCommitFile(c))
	}
	for _, s := range f.Stat {
		b.Stat = append(b.Stat, engine.FileStat{Path: s.Path, Added: s.Added, Deleted: s.Deleted, Binary: s.Binary})
	}
	return b
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}
