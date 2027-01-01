package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// TestGenerateKeepsGoodCalls checks the calls come back whenever they were fine,
// even with no draft, so the evals score the judgement apart from the writing.
func TestGenerateKeepsGoodCalls(t *testing.T) {
	goodCalls := `{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"},{"commit":"7be03d1","call":"drift"}],"reply":`
	tooLong := goodCalls + `"` + strings.Repeat("Nobody asked for a build pipeline. ", 6) + `"}`
	missingCall := `{"calls":[{"commit":"a41c9e2","call":"drift"}],"reply":"One of three."}`

	tests := []struct {
		name   string
		script []answer
		// calls is how many calls must come back with the error.
		calls int
	}{
		{"nothing to say keeps the calls", []answer{{text: described}, {text: goodCalls + `""}`}}, 3},
		{"no draft over the reply alone keeps the calls", []answer{{text: described}, {text: tooLong}, {text: tooLong}}, 3},
		{"no draft over the calls keeps none", []answer{{text: described}, {text: missingCall}, {text: missingCall}}, 0},
		{"no draft over both keeps none", []answer{{text: described}, {text: tooLong}, {text: `{"calls":[],"reply":"` + strings.Repeat("x", 200) + `"}`}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			th := h.start(t)
			h.threeCommits()
			h.model.say(tt.script...)
			b, err := h.git.Since(h.ctx, "", th.LastHead())
			if err != nil {
				t.Fatal(err)
			}
			limits := []engine.Limits{{Max: 140, Count: engine.CodePoints}}
			g, err := h.app.Generate(h.ctx, Request{Thread: th, Pundit: engine.Pundit{Name: "sport", Icon: "🎙️"}, Backend: h.model, Batch: b, Limits: limits})
			if err == nil {
				t.Fatal("got a draft, want an error")
			}
			got := g.Calls
			var nd *NoDraftError
			if errors.As(err, &nd) {
				got = nd.Calls
			} else if !errors.Is(err, ErrNothingToSay) {
				t.Fatalf("err = %v", err)
			}
			if len(got) != tt.calls {
				t.Errorf("%d calls came back, want %d", len(got), tt.calls)
			}
		})
	}
}

func TestUnquote(t *testing.T) {
	if got, want := unquote("They ran “add vite” and \"fix `x`\", and it's done."), "They ran add vite and fix x, and it's done."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestTheJudgeSeesNoQuotes checks subjects quoted by the describe step reach the
// judge without their marks.
func TestTheJudgeSeesNoQuotes(t *testing.T) {
	h := newHarness(t)
	h.start(t)
	h.threeCommits()
	h.model.say(answer{text: `The commits "add vite" and “fix a flaky test”.`}, answer{text: judged})
	if _, err := h.app.Say(h.ctx, h.space, SayRequest{}); err != nil {
		t.Fatal(err)
	}
	ps := h.model.prompts
	if got := ps[len(ps)-1].User; !strings.Contains(got, "The commits add vite and fix a flaky test.") {
		t.Errorf("the judge saw the quotes:\n%s", got)
	}
}
