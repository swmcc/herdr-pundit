package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

func TestCheckpoint(t *testing.T) {
	tests := []struct {
		name        string
		text        string
		script      []answer
		want        Verdict
		wantPrompts int
		wantErr     string
	}{
		{
			name:        "on the brief",
			text:        "Theme toggle next. Ten minutes, tops.",
			script:      []answer{{text: `{"off_brief":false,"verdict":"Straight back to the match plan."}`}},
			want:        Verdict{CheckpointVerdict: engine.CheckpointVerdict{Verdict: "Straight back to the match plan."}, Known: true},
			wantPrompts: 1,
		},
		{
			name:        "off the brief",
			text:        "Users need auth first.",
			script:      []answer{{text: `{"off_brief":true,"verdict":"Auth? The brief was dark mode."}`}},
			want:        Verdict{CheckpointVerdict: engine.CheckpointVerdict{OffBrief: true, Verdict: "Auth? The brief was dark mode."}, Known: true},
			wantPrompts: 1,
		},
		{
			name:        "an answer that doesn't parse gets one retry",
			text:        "Theme toggle next.",
			script:      []answer{{text: "Looks fine to me"}, {text: `{"off_brief":"false","verdict":"Fine."}`}},
			want:        Verdict{CheckpointVerdict: engine.CheckpointVerdict{Verdict: "Fine."}, Known: true},
			wantPrompts: 2,
		},
		{
			name:        "two bad answers and nobody knows",
			text:        "Theme toggle next.",
			script:      []answer{{text: "Looks fine to me"}, {text: "Still fine"}},
			want:        Verdict{},
			wantPrompts: 2,
		},
		{
			name:        "a verdict with control characters is cleaned",
			text:        "Theme toggle next.",
			script:      []answer{{text: `{"off_brief":false,"verdict":"Fine.\u001b[31m Red\nline"}`}},
			want:        Verdict{CheckpointVerdict: engine.CheckpointVerdict{Verdict: "Fine. [31m Red line"}, Known: true},
			wantPrompts: 1,
		},
		{
			name:    "too long for thoughts is refused before the model is asked",
			text:    strings.Repeat("toggle ", 21),
			wantErr: "The checkpoint is 148 characters and thoughts takes at most 140",
		},
		{name: "an empty checkpoint is refused", text: " ", wantErr: "say what you're about to do next"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.start(t)
			h.model.say(tt.script...)
			got, err := h.app.JudgeCheckpoint(h.ctx, h.space, tt.text)
			if n := len(h.model.calls()); n != tt.wantPrompts {
				t.Errorf("the model was asked %d times, want %d", n, tt.wantPrompts)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("verdict = %+v, want %+v", got, tt.want)
			}
			if n := len(h.markdown.posts()); n != 1 {
				t.Errorf("judging a checkpoint posted something")
			}
		})
	}
}

func TestPostCheckpoint(t *testing.T) {
	h := newHarness(t)
	h.start(t)
	h.clock.advance(30 * time.Minute)
	v := Verdict{CheckpointVerdict: engine.CheckpointVerdict{OffBrief: true, Verdict: "Auth? Really?"}, Known: true}
	if err := h.app.PostCheckpoint(h.ctx, h.space, "users need\nauth first", v); err != nil {
		t.Fatal(err)
	}
	th := h.thread(t)
	cp, ok := th.LatestCheckpoint()
	if !ok || cp.Text != "🙋 users need auth first" || !cp.OffBrief || cp.Verdict != "Auth? Really?" || cp.Head != "a0a0a0a" {
		t.Errorf("checkpoint = %+v", cp)
	}
	if th.LastHead() != "a0a0a0a" {
		t.Errorf("a checkpoint moved LastHead to %q", th.LastHead())
	}
	for _, o := range []*fakeOutlet{h.markdown, h.thoughts} {
		posts := o.posts()
		if len(posts) != 2 || posts[1].Post.Text != "🙋 users need auth first" || posts[1].Parent != posts[0].Ref || posts[1].Post.Kind != engine.KindCheckpoint {
			t.Errorf("%s got %+v, want the checkpoint under the root, without the verdict", o.name, posts)
		}
	}
}

func TestRebrief(t *testing.T) {
	h := newHarness(t)
	r := h.draft(t)
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); err != nil {
		t.Fatal(err)
	}
	h.git.commit("aaaa111", "add user model")
	h.model.say(answer{text: described}, answer{text: `{"calls":[{"commit":"aaaa111","call":"drift"}],"reply":"A user model?"}`})
	waiting, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}

	h.clock.advance(10 * time.Minute)
	if err := h.app.Rebrief(h.ctx, h.space, "Auth, properly. Dark mode can wait."); err != nil {
		t.Fatal(err)
	}
	th := h.thread(t)
	if b := th.CurrentBrief(); b.Kind != engine.KindRebrief || b.Text != "🔄 Auth, properly. Dark mode can wait." {
		t.Errorf("current brief = %+v", b)
	}
	if got := th.Score().Line(h.clock.Now()); got != "BRIEF 0-0 DRIFT · 0'" {
		t.Errorf("score after the rebrief = %q, want it started again", got)
	}
	if th.LastHead() != "aaaa111" {
		t.Errorf("LastHead = %q, want HEAD at the rebrief", th.LastHead())
	}
	if ds := h.drafts(t); len(ds) != 0 {
		t.Errorf("the draft judged against the old brief is still waiting")
	}
	if err := h.app.Approve(h.ctx, h.space, waiting.Draft.ID); !errors.Is(err, ErrDraftGone) {
		t.Errorf("approving the old draft: err = %v, want ErrDraftGone", err)
	}
	for _, o := range []*fakeOutlet{h.markdown, h.thoughts} {
		posts := o.posts()
		last := posts[len(posts)-1]
		if last.Post.Text != "🔄 Auth, properly. Dark mode can wait." || last.Parent != posts[0].Ref || last.Post.Kind != engine.KindRebrief {
			t.Errorf("%s got %+v, want the new brief under the root", o.name, last)
		}
	}

	tooLong := strings.Repeat("auth ", 30)
	if err := h.app.Rebrief(h.ctx, h.space, tooLong); err == nil || !strings.Contains(err.Error(), "thoughts takes at most 140") {
		t.Errorf("a rebrief too long for thoughts: err = %v", err)
	}
}

func TestChoices(t *testing.T) {
	h := newHarness(t)
	pundits, outlets, def := h.app.Choices()
	var names []string
	for _, p := range pundits {
		names = append(names, p.Icon+" "+p.Name+" "+p.Model)
	}
	if got := strings.Join(names, ", "); got != "😏 sarcastic llama3.1:8b (local), 🧐 serious llama3.1:8b (local), 🎙️ sport llama3.1:8b (local)" {
		t.Errorf("pundits = %s", got)
	}
	if len(outlets) != 2 || outlets[0].Name != "markdown" || !outlets[0].Default || outlets[1].Default || outlets[1].Limits.Max != 140 {
		t.Errorf("outlets = %+v", outlets)
	}
	if def != "sport" {
		t.Errorf("default pundit = %q", def)
	}
}
