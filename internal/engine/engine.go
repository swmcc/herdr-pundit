// Package engine is the pundit's pure core: threads, briefs and checkpoints, the
// drift calls and the score, the prompts and the reply rules.
//
// It takes plain values in and gives plain values out. It never imports another
// internal package, never touches the network, the disk or a process, and never
// reads the clock: time is passed in. boundary_test.go enforces this. See
// docs/adr/0003-pure-engine.md.
//
// The engine owns the types the rest of the pundit shares. Outlets, backends, the
// store and gitlog import this package, never the other way round.
package engine

import "time"

// Counting says how an outlet measures the length of a post.
type Counting int

const (
	// CodePoints counts Unicode code points, as Thoughts does. 🧑‍💻 is three.
	CodePoints Counting = iota
	// Graphemes counts what a reader sees as one character, as Bluesky does.
	// 🧑‍💻 is one.
	Graphemes
)

// Limits says how long a post can be on one outlet, and how it's counted.
type Limits struct {
	// Max is the most a post can be. Zero means no limit.
	Max int
	// Count is how the outlet counts towards Max.
	Count Counting
}

// Unlimited reports whether the outlet has no length limit.
func (l Limits) Unlimited() bool { return l.Max <= 0 }

// Commit is one commit the pundit is told about. It never sees the diff.
type Commit struct {
	// Hash is the abbreviated hash, as git log %h prints it. A commit listed in a
	// squash has the squash's and its place in the list, like a41c9e2.1, which
	// means nothing to git.
	Hash    string
	Subject string
	When    time.Time
}

// FileStat is one line of git diff --stat: a file name and how much changed.
type FileStat struct {
	Path    string
	Added   int
	Deleted int
	// Binary files have no line counts.
	Binary bool
}

// Batch is the new work since the pundit last spoke: commits oldest first, and the
// combined diff stat across them.
type Batch struct {
	Commits []Commit
	Stat    []FileStat
	// Files is what each commit changed by itself, by its hash. A commit that came
	// out of a squash isn't in it, because git only knows what the whole squash did.
	Files map[string][]FileStat
	// From and To are the refs the batch covers, From exclusive. To becomes the
	// next reply's From.
	From string
	To   string
}

// Empty reports whether there's nothing new to talk about.
func (b Batch) Empty() bool { return len(b.Commits) == 0 }

// PerCommit reports whether it's known what every commit changed.
func (b Batch) PerCommit() bool {
	for _, c := range b.Commits {
		if _, ok := b.Files[c.Hash]; !ok {
			return false
		}
	}
	return len(b.Commits) > 0
}

// Call is the pundit's verdict on one commit against the brief.
type Call string

const (
	// CallFor moves the brief forward.
	CallFor Call = "for"
	// CallSupport is needed housekeeping that counts for neither side.
	CallSupport Call = "support"
	// CallDrift is work the brief didn't ask for.
	CallDrift Call = "drift"
)

// Valid reports whether c is one of the three calls.
func (c Call) Valid() bool {
	switch c {
	case CallFor, CallSupport, CallDrift:
		return true
	}
	return false
}

// CommitCall is the call on one commit.
type CommitCall struct {
	Commit Commit
	Call   Call
}

// Kind says what an entry in a thread is.
type Kind string

const (
	// KindBrief is the root of the thread, in your words.
	KindBrief Kind = "brief"
	// KindCheckpoint says what you're about to do next, in your words. 🙋
	KindCheckpoint Kind = "checkpoint"
	// KindRebrief replaces the brief on the record and restarts the score. 🔄
	KindRebrief Kind = "rebrief"
	// KindReply is the pundit's. It carries the calls and the ledger.
	KindReply Kind = "reply"
	// KindWhistle is the pundit's verdict on the whole thread, drafted from the
	// ledger. It has no calls, so it never changes the score or where the next
	// batch starts.
	KindWhistle Kind = "whistle"
)

// Entry is one post in a thread.
type Entry struct {
	Kind Kind
	// Text is what's posted, exactly. For a reply it includes the pundit's icon.
	Text string
	At   time.Time

	// Head is the commit the thread had reached when this entry was made. A reply's
	// Head is its batch's To, and the next batch starts there.
	Head string

	// Pundit is the name of the pundit that wrote a reply.
	Pundit string
	// Calls are a reply's calls on each commit in its batch.
	Calls []CommitCall
	// Description is what the commits did, written before the pundit saw the brief.
	// Descriptions across replies are the ledger. See docs/adr/0005.
	Description string

	// OffBrief is set on a checkpoint the pundit thinks doesn't serve the brief.
	OffBrief bool
	// Verdict is the pundit's one-line reason for OffBrief, if any.
	Verdict string

	// DraftID is the draft a reply or a whistle was approved from, so the same draft
	// can't be approved twice. Empty for anything you wrote, and for replies saved
	// before it was kept.
	DraftID string

	// Refs are where the entry was posted, by outlet name. Outlets own the values.
	Refs map[string]string
}

// Thread is one brief and everything said about it, in order.
type Thread struct {
	// ID is stable for the life of the thread.
	ID string
	// Repo is the Space's directory, as herdr passes it in workspace_cwd. Threads
	// are keyed by it, because Space IDs don't survive a herdr restart.
	Repo string
	// Space is the Space's label, for display.
	Space string
	// Pundit is the name of the pundit for this thread.
	Pundit string
	// Outlets are the names of the outlets replies go to.
	Outlets []string
	// Instruction is the standing instruction, if any. It never reaches an outlet.
	Instruction string
	Entries     []Entry
	Ended       bool
}

// Pundit is a persona: a voice, its emojis and the model it runs on.
type Pundit struct {
	Name string
	// Icon starts every reply, so readers can tell who's talking.
	Icon string
	// Emojis are the ones this pundit likes to use.
	Emojis []string
	// Model names an entry in pundit.toml's [models].
	Model string
	// Prompt is the persona, in the pundit's own words.
	Prompt string
}

// Prompt is what goes to a model: a system prompt and a user message.
type Prompt struct {
	System string
	User   string
	// JSON asks the backend for a JSON object, where it supports that.
	JSON bool
}

// RawCall is one call as the model returned it, before validation. Commit is
// whatever hash the model echoed back, which may be longer or shorter than ours.
type RawCall struct {
	Commit string `json:"commit"`
	Call   string `json:"call"`
	// Subject is the commit's subject as the model echoed it. It only matters when
	// Commit is missing.
	Subject string `json:"subject"`
}

// Judgement is the judge step's reply, parsed but not yet validated. An empty
// Reply means the pundit has nothing worth saying, and there's no draft.
type Judgement struct {
	Calls []RawCall `json:"calls"`
	Reply string    `json:"reply"`
}
