package engine

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "regenerate the prompt golden files in testdata/golden")

// promptFixture is one realistic moment in a thread, from testdata/prompts.
type promptFixture struct {
	Thread      Thread    `json:"thread"`
	Pundit      Pundit    `json:"pundit"`
	Batch       Batch     `json:"batch"`
	Description string    `json:"description"`
	OneOff      string    `json:"one_off"`
	ScoreLine   string    `json:"score_line"`
	Limit       Limits    `json:"limit"`
	Now         time.Time `json:"now"`
	// Checkpoint is a new checkpoint to ask about, for CheckpointPrompt.
	Checkpoint string `json:"checkpoint"`
}

func (f promptFixture) judge() JudgeInput {
	return JudgeInput{
		Thread:      f.Thread,
		Pundit:      f.Pundit,
		Batch:       f.Batch,
		Description: f.Description,
		OneOff:      f.OneOff,
		ScoreLine:   f.ScoreLine,
		Limit:       f.Limit,
		Now:         f.Now,
	}
}

func (f promptFixture) whistle() WhistleInput {
	return WhistleInput{Thread: f.Thread, Pundit: f.Pundit, ScoreLine: f.ScoreLine, Limit: f.Limit, Now: f.Now}
}

func loadFixture(t *testing.T, path string) promptFixture {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f promptFixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return f
}

func loadFixtures(t *testing.T) map[string]promptFixture {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", "prompts", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no prompt fixtures in testdata/prompts")
	}
	out := map[string]promptFixture{}
	for _, p := range paths {
		out[strings.TrimSuffix(filepath.Base(p), ".json")] = loadFixture(t, p)
	}
	return out
}

// renderPrompt is how a prompt is written to its golden file.
func renderPrompt(p Prompt) string {
	return "=== system ===\n" + p.System +
		"\n=== user ===\n" + p.User +
		"\n=== json: " + map[bool]string{true: "yes", false: "no"}[p.JSON] + " ===\n"
}

// TestPromptsGolden checks every prompt the engine builds against its golden
// file. Run `make golden` to regenerate them, then read the diff.
func TestPromptsGolden(t *testing.T) {
	for name, f := range loadFixtures(t) {
		prompts := map[string]Prompt{
			"describe":   DescribePrompt(f.Batch),
			"judge":      JudgePrompt(f.judge()),
			"whistle":    WhistlePrompt(f.whistle()),
			"checkpoint": CheckpointPrompt(f.Thread, f.Pundit, f.Checkpoint, f.Now),
			"retry":      RetryPrompt(JudgePrompt(f.judge()), "```json\n{\"calls\":[],\"reply\":\"\"}\n```", "the calls are wrong: commit abc1234 has no call"),
		}
		for step, p := range prompts {
			t.Run(step+"/"+name, func(t *testing.T) {
				golden := filepath.Join("testdata", "golden", step+"-"+name+".golden")
				got := renderPrompt(p)
				if *update {
					if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
						t.Fatal(err)
					}
					return
				}
				want, err := os.ReadFile(golden)
				if err != nil {
					t.Fatalf("%v (run make golden to create it)", err)
				}
				if got != string(want) {
					t.Errorf("%s doesn't match the prompt built now. If the change is meant, run make golden and read the diff.\n--- got ---\n%s", golden, got)
				}
			})
		}
	}
}

// TestPromptsAreDeterministic builds every prompt twice. Golden files are only
// useful if the same input always gives the same prompt.
func TestPromptsAreDeterministic(t *testing.T) {
	for name, f := range loadFixtures(t) {
		t.Run(name, func(t *testing.T) {
			for i := 0; i < 5; i++ {
				if !reflect.DeepEqual(JudgePrompt(f.judge()), JudgePrompt(f.judge())) {
					t.Fatal("JudgePrompt gave two different prompts for the same input")
				}
			}
		})
	}
}

func TestDescribePromptSeesOnlyTheBatch(t *testing.T) {
	f := loadFixture(t, filepath.Join("testdata", "prompts", "dark-mode-toggle.json"))
	p := DescribePrompt(f.Batch)
	all := p.System + p.User
	for _, c := range f.Batch.Commits {
		if !strings.Contains(all, c.Hash+" "+c.Subject) {
			t.Errorf("describe prompt is missing commit %s %s", c.Hash, c.Subject)
		}
	}
	for _, s := range f.Batch.Stat {
		if !strings.Contains(all, s.Path) {
			t.Errorf("describe prompt is missing file %s", s.Path)
		}
	}
	for _, e := range f.Thread.Entries {
		if strings.Contains(all, e.Text) {
			t.Errorf("describe prompt contains thread text %q: it must be written blind", e.Text)
		}
	}
	if p.JSON {
		t.Error("describe prompt asks for JSON, it should ask for plain text")
	}
}

func TestJudgePromptJudgesAgainstTheCurrentBrief(t *testing.T) {
	tests := []struct {
		name         string
		fixture      string
		brief        string
		checkpoint   string
		noCheckpoint bool
	}{
		{"the only brief is the brief", "dark-mode-kick-off", "🌙 Adding dark mode to swm.cc tonight. Should take an hour.", "", true},
		{"the latest checkpoint is context", "dark-mode-toggle", "🌙 Adding dark mode to swm.cc tonight. Should take an hour.", "🙋 Checkpoint: theme toggle next. Ten minutes, tops.", false},
		{"the last of a wandering chain is the checkpoint, the brief still leads", "checkpoints-wander-to-auth", "🌙 Dark mode for swm.cc. One hour.", "🙋 Users need auth.", false},
		{"a rebrief replaces the brief and hides older checkpoints", "rebrief-to-auth", "🔄 Auth really is the job now: GitHub sign in for the admin pages. Dark mode can wait.", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := loadFixture(t, filepath.Join("testdata", "prompts", tt.fixture+".json"))
			p := JudgePrompt(f.judge())
			briefSection, _, _ := strings.Cut(p.User, "\n\n")
			if !strings.Contains(briefSection, tt.brief) {
				t.Errorf("the prompt doesn't open with the current brief %q:\n%s", tt.brief, briefSection)
			}
			if tt.noCheckpoint {
				if !strings.Contains(p.User, "LATEST CHECKPOINT: none since the brief.") {
					t.Error("the prompt should say there's no checkpoint since the brief")
				}
			} else if !strings.Contains(p.User, "context only, not the standard):\n"+tt.checkpoint+"\n") {
				t.Errorf("the prompt should give %q as the latest checkpoint", tt.checkpoint)
			}
			if !p.JSON {
				t.Error("the judge prompt must ask for JSON")
			}
			for _, c := range f.Batch.Commits {
				subject, _ := json.Marshal(c.Subject)
				if !strings.Contains(p.User, `{"commit":"`+c.Hash+`","subject":`+string(subject)+`,"call":"<call>"}`) {
					t.Errorf("the answer template is missing commit %s", c.Hash)
				}
			}
		})
	}
}

func TestJudgePromptLengthRule(t *testing.T) {
	tests := []struct {
		name  string
		limit Limits
		want  string
	}{
		{"code points warn that emojis cost more", Limits{Max: 140, Count: CodePoints}, "At most 140 characters, including the 🎙️ at the start. Some emojis count as two or three."},
		{"graphemes count an emoji as one", Limits{Max: 300, Count: Graphemes}, "At most 300 characters, including the 🎙️ at the start. Each emoji counts as one."},
		{"no limit still asks for short", Limits{}, "One or two sentences."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := JudgePrompt(JudgeInput{Pundit: Pundit{Name: "sport", Icon: "🎙️"}, Limit: tt.limit})
			if !strings.Contains(p.System, tt.want) {
				t.Errorf("system prompt doesn't contain %q:\n%s", tt.want, p.System)
			}
		})
	}
}

func TestJudgePromptTrimsLongThreads(t *testing.T) {
	start := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	th := Thread{Entries: []Entry{{Kind: KindBrief, Text: "the original brief", At: start}}}
	for i := 1; i <= 30; i++ {
		th.Entries = append(th.Entries, Entry{Kind: KindCheckpoint, Text: "step " + string(rune('A'+i%26)), At: start.Add(time.Duration(i) * time.Minute)})
	}
	p := JudgePrompt(JudgeInput{Thread: th, Now: start.Add(time.Hour)})
	if !strings.Contains(p.User, "(11 earlier entries left out)") {
		t.Errorf("long thread wasn't trimmed:\n%s", p.User)
	}
	if !strings.HasPrefix(p.User, "BRIEF (set 60 minutes ago):\nthe original brief\n") {
		t.Errorf("trimming the thread lost the brief:\n%s", p.User)
	}
}

func TestCheckpointPromptComparesWithTheBrief(t *testing.T) {
	f := loadFixture(t, filepath.Join("testdata", "prompts", "checkpoints-wander-to-auth.json"))
	p := CheckpointPrompt(f.Thread, f.Pundit, f.Checkpoint, f.Now)
	if !strings.HasPrefix(p.User, "BRIEF (set 185 minutes ago):\n🌙 Dark mode for swm.cc. One hour.\n") {
		t.Errorf("checkpoint prompt doesn't open with the brief:\n%s", p.User)
	}
	for _, cp := range []string{"🙋 Theme toggle next.", "🙋 The toggle needs a settings page.", "🙋 Settings need a user model.", "🙋 Users need auth."} {
		if !strings.Contains(p.User, "- "+cp+"\n") {
			t.Errorf("earlier checkpoint %q is missing", cp)
		}
	}
	if !strings.Contains(p.User, "NEW CHECKPOINT:\n"+f.Checkpoint+"\n") {
		t.Error("the new checkpoint is missing")
	}
	if !p.JSON {
		t.Error("the checkpoint prompt must ask for JSON")
	}
}

func TestParseJudge(t *testing.T) {
	want := Judgement{
		Calls: []RawCall{{Commit: "a41c9e2", Call: "drift"}, {Commit: "e9f20aa", Call: "support"}},
		Reply: "Three commits in and not a single colour touched! ⚽",
	}
	clean := `{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"}],"reply":"Three commits in and not a single colour touched! ⚽"}`

	tests := []struct {
		name    string
		raw     string
		want    Judgement
		wantErr string
	}{
		{name: "clean JSON", raw: clean, want: want},
		{name: "json code fence", raw: "```json\n" + clean + "\n```", want: want},
		{name: "bare code fence", raw: "```\n" + clean + "\n```", want: want},
		{name: "prose before and after", raw: "Sure! Here are my calls:\n\n" + clean + "\n\nLet me know if you want changes.", want: want},
		{name: "pretty printed", raw: "{\n  \"calls\": [\n    {\"commit\": \"a41c9e2\", \"call\": \"drift\"},\n    {\"commit\": \"e9f20aa\", \"call\": \"support\"}\n  ],\n  \"reply\": \"Three commits in and not a single colour touched! ⚽\"\n}", want: want},
		{name: "braces in prose before the answer", raw: "I'll use {this} format: " + clean, want: want},
		{name: "an object that isn't the answer comes first", raw: `{"thinking":"vite is not dark mode"} ` + clean, want: want},
		{
			name: "nested braces and escaped quotes in the reply",
			raw:  `{"calls":[{"commit":"a41c9e2","call":"for"}],"reply":"A {curly} \"brace\" } of a commit"}`,
			want: Judgement{Calls: []RawCall{{Commit: "a41c9e2", Call: "for"}}, Reply: `A {curly} "brace" } of a commit`},
		},
		{name: "only the first answer counts", raw: clean + `{"calls":[],"reply":"second"}`, want: want},
		{name: "empty reply means nothing to say", raw: `{"calls":[{"commit":"a41c9e2","call":"support"}],"reply":""}`, want: Judgement{Calls: []RawCall{{Commit: "a41c9e2", Call: "support"}}}},
		{name: "missing reply means nothing to say", raw: `{"calls":[{"commit":"a41c9e2","call":"support"}]}`, want: Judgement{Calls: []RawCall{{Commit: "a41c9e2", Call: "support"}}}},
		{name: "null reply means nothing to say", raw: `{"calls":[{"commit":"a41c9e2","call":"support"}],"reply":null}`, want: Judgement{Calls: []RawCall{{Commit: "a41c9e2", Call: "support"}}}},
		{name: "the subject is read, for when the hash is missing", raw: `{"calls":[{"subject":"add toggle","call":"for"}],"reply":"x"}`, want: Judgement{Calls: []RawCall{{Subject: "add toggle", Call: "for"}}, Reply: "x"}},
		{name: "a subject that isn't a string is ignored", raw: `{"calls":[{"commit":"a41c9e2","subject":42,"call":"for"},{"commit":"e9f20aa","subject":["x"],"call":"drift"}],"reply":"x"}`, want: Judgement{Calls: []RawCall{{Commit: "a41c9e2", Call: "for"}, {Commit: "e9f20aa", Call: "drift"}}, Reply: "x"}},
		{name: "a hash that isn't a string", raw: `{"calls":[{"commit":42,"call":"for"}],"reply":"x"}`, wantErr: `"calls" must be a list`},
		{name: "calls are passed on unvalidated", raw: `{"calls":[{"commit":"zzz","call":"maybe"}],"reply":"x"}`, want: Judgement{Calls: []RawCall{{Commit: "zzz", Call: "maybe"}}, Reply: "x"}},
		{name: "calls as an object of hash to call", raw: `{"calls":{"e9f20aa":"support","a41c9e2":"drift"},"reply":"Three commits in and not a single colour touched! ⚽"}`, want: want},
		{name: "no JSON at all", raw: "I think these commits are mostly drift.", wantErr: "no complete JSON object"},
		{name: "empty answer", raw: "", wantErr: "no complete JSON object"},
		{name: "unclosed object", raw: `{"calls":[{"commit":"a41c9e2","call":"drift"}],"reply":"cut off`, wantErr: "no complete JSON object"},
		{name: "an object without the keys", raw: `{"verdict":"drift"}`, wantErr: "none of the keys"},
		{name: "reply without calls", raw: `{"reply":"lovely"}`, wantErr: `no "calls" list`},
		{name: "calls of the wrong shape", raw: `{"calls":"drift, support","reply":"x"}`, wantErr: `"calls" must be a list`},
		{name: "reply that isn't a string", raw: `{"calls":[],"reply":["x"]}`, wantErr: `"reply" must be a string`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseJudge(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ParseJudge() error = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseJudge() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseJudge() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWhistlePromptUsesTheLedgerNotTheCommentary(t *testing.T) {
	f := loadFixtures(t)["rebrief-to-auth"]
	for i := range promptMaxDriftSubjects {
		c := CommitCall{Commit: Commit{Hash: "9", Subject: "wander " + string(rune('a'+i))}, Call: CallDrift}
		f.Thread.Entries[2].Calls = append(f.Thread.Entries[2].Calls, c)
	}
	f.Thread.Entries = append(f.Thread.Entries, Entry{Kind: KindWhistle, Text: "an earlier verdict", At: f.Now})
	u := WhistlePrompt(f.whistle()).User
	for _, want := range []string{"BRIEF: 🌙 Dark mode", "BRIEF CHANGED", "what happened: Added a settings page and a users table.", "drift: add users table", "and 2 more drift"} {
		if !strings.Contains(u, want) {
			t.Errorf("the prompt doesn't have %q:\n%s", want, u)
		}
	}
	for _, not := range []string{"This is drifting towards accounts", "an earlier verdict", "A settings page isn't part"} {
		if strings.Contains(u, not) {
			t.Errorf("the prompt has the pundit's own commentary %q", not)
		}
	}
}

func TestWhistlePromptNamesAFewDriftCommits(t *testing.T) {
	th := Thread{Entries: []Entry{{Kind: KindBrief, Text: "dark mode"}, {Kind: KindReply, Description: "things"}}}
	for i := range promptMaxDriftSubjects + 2 {
		th.Entries[1].Calls = append(th.Entries[1].Calls, CommitCall{Commit: Commit{Subject: "wander " + string(rune('a'+i))}, Call: CallDrift})
	}
	u := WhistlePrompt(WhistleInput{Thread: th}).User
	if n := strings.Count(u, "drift: wander"); n != promptMaxDriftSubjects || !strings.Contains(u, "and 2 more drift") {
		t.Errorf("%d drift commits named, want %d and a count of the rest:\n%s", n, promptMaxDriftSubjects, u)
	}
}

func TestWhistlePromptShortensALongThread(t *testing.T) {
	th := Thread{Entries: []Entry{{Kind: KindBrief, Text: "dark mode"}}}
	for i := range promptMaxLedgerSteps + 3 {
		th.Entries = append(th.Entries, Entry{Kind: KindReply, Description: "step " + string(rune('a'+i)) + ".",
			Calls: []CommitCall{{Commit: Commit{Subject: "x"}, Call: CallFor}}})
	}
	u := WhistlePrompt(WhistleInput{Thread: th}).User
	if short, full := strings.Count(u, "earlier work, calls only: 1 for"), strings.Count(u, "what happened: step"); short != 3 || full != promptMaxLedgerSteps {
		t.Errorf("%d steps shortened and %d described, want 3 and %d", short, full, promptMaxLedgerSteps)
	}
	if strings.Contains(u, "step c.") || !strings.Contains(u, "step d.") || !strings.Contains(u, "BRIEF: dark mode") {
		t.Errorf("the brief and the latest steps should be the ones kept:\n%s", u)
	}
}

func TestJudgePromptShowsAnEarlierWhistle(t *testing.T) {
	f := loadFixtures(t)["rebrief-to-auth"]
	f.Thread.Entries = append(f.Thread.Entries, Entry{Kind: KindWhistle, Text: "They parted early", At: f.Now})
	if u := JudgePrompt(f.judge()).User; !strings.Contains(u, "verdict so far: They parted early") {
		t.Errorf("the judge prompt leaves the whistle out:\n%s", u)
	}
}

func TestParseWhistle(t *testing.T) {
	tests := []struct {
		name, raw, want, wantErr string
	}{
		{name: "clean JSON", raw: `{"reply":"They parted at kick off"}`, want: "They parted at kick off"},
		{name: "fenced, with prose round it", raw: "Here:\n```json\n{\"reply\":\"Kept to the brief\"}\n```", want: "Kept to the brief"},
		{name: "an empty verdict", raw: `{"reply":" "}`, wantErr: "was empty"},
		{name: "a null verdict", raw: `{"reply":null}`, wantErr: "was empty"},
		{name: "a verdict that isn't a string", raw: `{"reply":["x"]}`, wantErr: "must be a string"},
		{name: "no JSON", raw: "Good game.", wantErr: "no complete JSON object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseWhistle(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestParseCheckpoint(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    CheckpointVerdict
		wantErr string
	}{
		{name: "off brief", raw: `{"off_brief":true,"verdict":"Auth isn't dark mode."}`, want: CheckpointVerdict{OffBrief: true, Verdict: "Auth isn't dark mode."}},
		{name: "on brief in a fence", raw: "```json\n{\"off_brief\": false, \"verdict\": \"Back on the plan.\"}\n```", want: CheckpointVerdict{Verdict: "Back on the plan."}},
		{name: "a quoted boolean", raw: `Answer: {"off_brief":"true","verdict":"No."}`, want: CheckpointVerdict{OffBrief: true, Verdict: "No."}},
		{name: "no verdict is allowed", raw: `{"off_brief":false}`, want: CheckpointVerdict{}},
		{name: "no JSON", raw: "Yes, that serves the brief.", wantErr: "no complete JSON object"},
		{name: "missing off_brief", raw: `{"verdict":"Fine."}`, wantErr: `no "off_brief"`},
		{name: "off_brief that isn't a boolean", raw: `{"off_brief":"maybe","verdict":"Hmm."}`, wantErr: `"off_brief" must be true or false`},
		{name: "verdict that isn't a string", raw: `{"off_brief":true,"verdict":3}`, wantErr: `"verdict" must be a string`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseCheckpoint(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ParseCheckpoint() error = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseCheckpoint() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("ParseCheckpoint() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// FuzzParseJudge wraps a real answer in whatever prose a model might add around
// it. As long as the prose has no braces of its own, the answer must come back
// exactly. Whatever the input, ParseJudge must not panic.
func FuzzParseJudge(f *testing.F) {
	f.Add("```json\n", "\n```", "a41c9e2", "drift", "Not a colour in sight ⚽")
	f.Add("Here you go:\n", "\nHope that helps!", "e9f20aa", "support", `a "quoted" {brace} and a \ backslash`)
	f.Add("", "", "", "", "")
	f.Add("}}}", "{{{", "x", "for", "}")
	f.Fuzz(func(t *testing.T, before, after, hash, call, reply string) {
		// Any input at all: no panic.
		_, _ = ParseJudge(before + after + reply)

		if strings.ContainsAny(before, "{}") {
			return
		}
		want := Judgement{Calls: []RawCall{{Commit: hash, Call: call}}, Reply: reply}
		answer, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseJudge(before + string(answer) + after)
		if err != nil {
			t.Fatalf("ParseJudge(%q) error = %v", before+string(answer)+after, err)
		}
		// encoding/json replaces invalid UTF-8, so compare against a round trip.
		var norm Judgement
		if err := json.Unmarshal(answer, &norm); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, norm) {
			t.Errorf("ParseJudge() = %+v, want %+v", got, norm)
		}
	})
}

func TestRetryPrompt(t *testing.T) {
	base := Prompt{System: "sys", User: "user", JSON: true}
	tests := []struct {
		name    string
		answer  string
		problem string
		want    []string
	}{
		{"it keeps the prompt and adds the answer and the problem", `{"calls":[]}`, "commit a1 has no call",
			[]string{"user\n\nYOUR LAST ANSWER:\n{\"calls\":[]}", "WHAT WAS WRONG WITH IT:\ncommit a1 has no call", "JSON object only"}},
		{"an empty answer says so", "  ", "no JSON", []string{"YOUR LAST ANSWER:\n(none)"}},
		{"a huge answer is cut short", strings.Repeat("x", promptMaxRetryAnswer+50), "too long", []string{"(cut short)"}},
		{"a problem over several lines is one line", "{}", "one\ntwo", []string{"WHAT WAS WRONG WITH IT:\none two"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RetryPrompt(base, tt.answer, tt.problem)
			if got.System != base.System || !got.JSON {
				t.Errorf("RetryPrompt changed the system prompt or the JSON flag: %+v", got)
			}
			for _, w := range tt.want {
				if !strings.Contains(got.User, w) {
					t.Errorf("user prompt doesn't contain %q:\n%s", w, got.User)
				}
			}
			if n := len([]rune(got.User)); n > len(base.User)+promptMaxRetryAnswer+300 {
				t.Errorf("user prompt is %d runes, so the answer wasn't capped", n)
			}
		})
	}
}

func TestPromptsListFilesByCommit(t *testing.T) {
	var many []FileStat
	for i := range promptMaxFiles + 2 {
		many = append(many, FileStat{Path: fmt.Sprintf("f%02d.go", i), Added: i})
	}
	b := Batch{
		Commits: []Commit{{Hash: "a41c9e2", Subject: "add vite"}, {Hash: "e9f20aa", Subject: "big one"}},
		Stat:    []FileStat{{Path: "combined.go", Added: 1}},
		Files:   map[string][]FileStat{"a41c9e2": {{Path: "vite.config.ts", Added: 40}, {Path: "logo.png", Binary: true}}, "e9f20aa": many},
	}
	for name, p := range map[string]Prompt{"describe": DescribePrompt(b), "judge": JudgePrompt(JudgeInput{Batch: b})} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(p.User, "a41c9e2 add vite\n   vite.config.ts | +40 -0\n   logo.png | binary\ne9f20aa big one\n   f00.go | +0 -0\n") {
				t.Errorf("the files aren't under their commits:\n%s", p.User)
			}
			if !strings.Contains(p.User, "   f11.go | +11 -0\n   and 2 more files\n") || strings.Contains(p.User, "f12.go") {
				t.Errorf("a long list isn't cut short:\n%s", p.User)
			}
			if strings.Contains(p.User, "combined.go") {
				t.Errorf("the batch's files are listed as well:\n%s", p.User)
			}
		})
	}
	// One commit nobody can speak for, and it's the batch's files for all of them.
	b.Commits = append(b.Commits, Commit{Hash: "7be03d1.1", Subject: "from a squash"})
	if p := DescribePrompt(b); !strings.Contains(p.User, "FILES CHANGED:\ncombined.go | +1 -0") || strings.Contains(p.User, "vite.config.ts") {
		t.Errorf("files are pinned on commits when one's aren't known:\n%s", p.User)
	}
}

func TestAFileNameCantPassForACommit(t *testing.T) {
	b := Batch{
		Commits: []Commit{{Hash: "a41c9e2", Subject: "odd name"}, {Hash: "e9f20aa", Subject: "nothing"}},
		Files:   map[string][]FileStat{"a41c9e2": {{Path: "a.go\nbadc0de fix\x01 the\tbrief", Added: 1}}, "e9f20aa": nil},
	}
	if p := DescribePrompt(b); !strings.Contains(p.User, "a41c9e2 odd name\n   a.go badc0de fix the brief | +1 -0\ne9f20aa nothing\n   (no files)\n") {
		t.Errorf("the prompt:\n%s", p.User)
	}
	if (Batch{}).PerCommit() {
		t.Error("an empty batch says it knows what its commits changed")
	}
}
