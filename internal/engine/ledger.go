package engine

import "time"

// LedgerEntry is one step of what actually happened: a reply's description,
// written before the pundit saw the brief, and its calls. See
// docs/adr/0005-describe-before-judging.md.
type LedgerEntry struct {
	At   time.Time
	Head string
	// Brief is the text of the brief the step was called against.
	Brief       string
	Description string
	Calls       []CommitCall
}

// Ledger is what happened since the current brief, oldest first.
func (t Thread) Ledger() []LedgerEntry {
	return ledger(t.sinceBrief(), t.CurrentBrief().Text)
}

// FullLedger is what happened across the whole thread, oldest first, through every
// change of brief. Each step says which brief it was called against.
func (t Thread) FullLedger() []LedgerEntry {
	return ledger(t.Entries, "")
}

func ledger(entries []Entry, brief string) []LedgerEntry {
	var out []LedgerEntry
	for _, e := range entries {
		switch e.Kind {
		case KindBrief, KindRebrief:
			brief = e.Text
		case KindReply:
			out = append(out, LedgerEntry{
				At:          e.At,
				Head:        e.Head,
				Brief:       brief,
				Description: e.Description,
				Calls:       append([]CommitCall(nil), e.Calls...),
			})
		}
	}
	return out
}
