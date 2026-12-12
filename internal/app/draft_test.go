package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

func TestSay(t *testing.T) {
	tooLong := `{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"},{"commit":"7be03d1","call":"drift"}],"reply":"` + strings.Repeat("Nobody asked for a build pipeline. ", 6) + `"}`
	missingCall := `{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"}],"reply":"Two of three."}`

	tests := []struct {
		name   string
		script []answer
		// wantErr is what the error must say. Empty means a draft.
		wantErr string
		is      error
		as      any
		// wantPrompts is how many prompts the model was sent.
		wantPrompts int
		// retryHas is what the retry prompt must contain, if there was one.
		retryHas []string
		attempts int
	}{
		{
			name:        "a good answer is a draft",
			script:      []answer{{text: described}, {text: judged}},
			wantPrompts: 2, attempts: 1,
		},
		{
			name:        "an answer in code fences with prose around it is fine",
			script:      []answer{{text: described}, {text: "Here you go:\n```json\n" + judged + "\n```\nEnjoy!"}},
			wantPrompts: 2, attempts: 1,
		},
		{
			name:        "an answer that doesn't parse gets one retry, with the problem",
			script:      []answer{{text: described}, {text: "I think it's all drift."}, {text: judged}},
			wantPrompts: 3, attempts: 2,
			retryHas: []string{"YOUR LAST ANSWER:\nI think it's all drift.", "WHAT WAS WRONG WITH IT:"},
		},
		{
			name:        "a missing call gets one retry, with the CallError",
			script:      []answer{{text: described}, {text: missingCall}, {text: judged}},
			wantPrompts: 3, attempts: 2,
			retryHas: []string{"commit 7be03d1 has no call"},
		},
		{
			name:        "a reply too long for thoughts gets one retry, with the rule it broke",
			script:      []answer{{text: described}, {text: tooLong}, {text: judged}},
			wantPrompts: 3, attempts: 2,
			retryHas: []string{"the limit is 140"},
		},
		{
			name:        "two bad answers mean no draft",
			script:      []answer{{text: described}, {text: missingCall}, {text: tooLong}},
			wantPrompts: 3,
			wantErr:     "even on a second try",
			as:          new(*NoDraftError),
		},
		{
			name:        "an empty reply with good calls means nothing worth saying",
			script:      []answer{{text: described}, {text: `{"calls":[{"commit":"a41c9e2","call":"drift"},{"commit":"e9f20aa","call":"support"},{"commit":"7be03d1","call":"drift"}],"reply":""}`}},
			wantPrompts: 2,
			is:          ErrNothingToSay,
			wantErr:     "nothing worth saying",
		},
		{
			name:        "a backend failure isn't retried",
			script:      []answer{{text: described}, {err: errors.New("connection refused")}},
			wantPrompts: 2,
			wantErr:     "asking the model to judge: connection refused",
			as:          new(*ModelError),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.start(t)
			h.threeCommits()
			h.clock.advance(25 * time.Minute)
			h.model.say(tt.script...)

			r, err := h.app.Say(h.ctx, h.space, SayRequest{})
			prompts := h.model.calls()
			if len(prompts) != tt.wantPrompts {
				t.Errorf("the model was asked %d times, want %d", len(prompts), tt.wantPrompts)
			}
			if len(tt.retryHas) > 0 && len(prompts) >= 3 {
				contains(t, "the retry prompt", prompts[2].User, tt.retryHas...)
				if !strings.HasPrefix(prompts[2].User, prompts[1].User) {
					t.Error("the retry prompt should be the judge prompt with the problem added")
				}
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				if tt.is != nil && !errors.Is(err, tt.is) {
					t.Errorf("err = %v, want %v", err, tt.is)
				}
				if tt.as != nil && !errors.As(err, tt.as) {
					t.Errorf("err = %T, want %T", err, tt.as)
				}
				if ds := h.drafts(t); len(ds) != 0 {
					t.Errorf("%d drafts saved, want none", len(ds))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			d := r.Draft
			if d.Attempts != tt.attempts {
				t.Errorf("attempts = %d, want %d", d.Attempts, tt.attempts)
			}
			if d.Entry.Text != "🎙️ Three commits in and not a single colour touched! The crowd is restless ⚽" {
				t.Errorf("reply = %q, want it with the pundit's icon", d.Entry.Text)
			}
			if got := strings.TrimSpace(Calls(d.Entry.Calls)); got != "drift    a41c9e2  add vite build pipeline\n  support  e9f20aa  bump deps\n  drift    7be03d1  refactor layout partials" {
				t.Errorf("calls:\n%s", got)
			}
			if r.Score != "BRIEF 0-2 DRIFT (1 support) · 25'" || d.Score != r.Score {
				t.Errorf("score = %q (saved %q), want BRIEF 0-2 DRIFT (1 support) · 25'", r.Score, d.Score)
			}
			if d.Entry.Description != described || d.Batch.From != "a0a0a0a" || d.Batch.To != "7be03d1" {
				t.Errorf("draft = %+v", d)
			}
			if r.Stale {
				t.Error("a fresh draft is stale")
			}
			if strings.Contains(prompts[0].User+prompts[0].System, "dark mode") {
				t.Error("the describe step saw the brief")
			}
			contains(t, "the judge prompt", prompts[1].User, darkModeBrief, described, "SCORE BEFORE THESE COMMITS: BRIEF 0-0 DRIFT · 25'")
			contains(t, "the judge prompt", prompts[1].System, "At most 140 characters")
			if n := len(h.markdown.posts()); n != 1 {
				t.Errorf("drafting posted something: markdown has %d posts", n)
			}
		})
	}
}

func TestSayWithNothingNew(t *testing.T) {
	h := newHarness(t)
	h.start(t)
	_, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if !errors.Is(err, ErrNothingNew) {
		t.Fatalf("err = %v, want ErrNothingNew", err)
	}
	if n := len(h.model.calls()); n != 0 {
		t.Errorf("the model was asked %d times about nothing", n)
	}
}

func TestSayWithNoThread(t *testing.T) {
	h := newHarness(t)
	for _, req := range []SayRequest{{}, {Instruction: "be kind", Standing: true}} {
		if _, err := h.app.Say(h.ctx, h.space, req); !errors.Is(err, ErrNoThread) {
			t.Errorf("Say(%+v) with no thread: err = %v, want ErrNoThread", req, err)
		}
	}
}

func TestInstructions(t *testing.T) {
	tests := []struct {
		name         string
		standingWas  string
		req          SayRequest
		wantStanding string
		wantPrompt   []string
		notInPrompt  []string
	}{
		{
			name:         "until I change it keeps the instruction for every reply",
			req:          SayRequest{Instruction: "Be brutal about the lack of tests.", Standing: true},
			wantStanding: "Be brutal about the lack of tests.",
			wantPrompt:   []string{"- Every reply: Be brutal about the lack of tests."},
			notInPrompt:  []string{"This reply only"},
		},
		{
			name:         "this reply only goes to this prompt and isn't kept",
			standingWas:  "Mention the footer.",
			req:          SayRequest{Instruction: "Be brutal about the lack of tests."},
			wantStanding: "Mention the footer.",
			wantPrompt:   []string{"- Every reply: Mention the footer.", "- This reply only: Be brutal about the lack of tests."},
		},
		{
			name:        "a blank standing instruction clears it",
			standingWas: "Mention the footer.",
			req:         SayRequest{Standing: true},
			notInPrompt: []string{"Mention the footer.", "INSTRUCTIONS"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.start(t)
			if tt.standingWas != "" {
				if _, err := h.app.Store.Update(h.ctx, h.space.Dir, func(th *engine.Thread) error {
					th.Instruction = tt.standingWas
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			h.threeCommits()
			h.model.say(answer{text: described}, answer{text: judged})
			if _, err := h.app.Say(h.ctx, h.space, tt.req); err != nil {
				t.Fatal(err)
			}
			if got := h.thread(t).Instruction; got != tt.wantStanding {
				t.Errorf("standing instruction = %q, want %q", got, tt.wantStanding)
			}
			judge := h.model.calls()[1].User
			contains(t, "the judge prompt", judge, tt.wantPrompt...)
			for _, n := range tt.notInPrompt {
				if strings.Contains(judge, n) {
					t.Errorf("the judge prompt contains %q", n)
				}
			}
		})
	}
}

func TestHistoryRewritten(t *testing.T) {
	h := newHarness(t)
	h.start(t)
	h.git.rewrite("b0b0b0b", "c0c0c0c")

	_, err := h.app.Say(h.ctx, h.space, SayRequest{})
	var he *HistoryError
	if !errors.As(err, &he) {
		t.Fatalf("err = %v, want a *HistoryError", err)
	}
	contains(t, "the error", err.Error(), "history was rewritten", "Re-anchor at HEAD")

	if err := h.app.Reanchor(h.ctx, h.space); err != nil {
		t.Fatal(err)
	}
	if got := h.thread(t).LastHead(); got != "c0c0c0c" {
		t.Errorf("LastHead = %q after re-anchoring, want HEAD", got)
	}
	if _, err := h.app.Say(h.ctx, h.space, SayRequest{}); !errors.Is(err, ErrNothingNew) {
		t.Errorf("after re-anchoring: err = %v, want ErrNothingNew", err)
	}
	h.git.commit("d0d0d0d", "add theme toggle")
	h.model.say(answer{text: described}, answer{text: `{"calls":[{"commit":"d0d0d0d","call":"for"}],"reply":"Back on the plan!"}`})
	r, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Draft.Batch.Commits) != 1 {
		t.Errorf("the draft after re-anchoring covers %d commits, want only the new one", len(r.Draft.Batch.Commits))
	}
}

// draft starts a thread, commits the three commits and drafts a reply.
func (h *harness) draft(t *testing.T) Review {
	t.Helper()
	h.start(t)
	h.threeCommits()
	h.clock.advance(25 * time.Minute)
	h.model.say(answer{text: described}, answer{text: judged})
	r, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestApprove(t *testing.T) {
	h := newHarness(t)
	r := h.draft(t)
	h.clock.advance(time.Minute)

	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); err != nil {
		t.Fatal(err)
	}
	th := h.thread(t)
	reply := th.Entries[len(th.Entries)-1]
	if reply.Kind != engine.KindReply || reply.Text != r.Draft.Entry.Text || reply.Head != "7be03d1" || !reply.At.Equal(kickOff.Add(26*time.Minute)) {
		t.Errorf("the thread's last entry is %+v, want the approved reply", reply)
	}
	if got := th.Score().Line(h.clock.Now()); got != "BRIEF 0-2 DRIFT (1 support) · 26'" {
		t.Errorf("score = %q", got)
	}
	for _, o := range []*fakeOutlet{h.markdown, h.thoughts} {
		posts := o.posts()
		if len(posts) != 2 {
			t.Fatalf("%s has %d posts, want the brief and the reply", o.name, len(posts))
		}
		got := posts[1]
		if got.Parent != posts[0].Ref || got.Post.Text != reply.Text || got.Post.Kind != engine.KindReply {
			t.Errorf("%s got %+v, want the reply under the root", o.name, got)
		}
		if got.Post.Score != "BRIEF 0-2 DRIFT (1 support) · 26'" {
			t.Errorf("%s was given the score %q", o.name, got.Post.Score)
		}
		if reply.Refs[o.name] != string(got.Ref) {
			t.Errorf("%s ref = %q, want %q", o.name, reply.Refs[o.name], got.Ref)
		}
	}
	if ds := h.drafts(t); len(ds) != 0 {
		t.Errorf("%d drafts left after approving", len(ds))
	}
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); !errors.Is(err, ErrDraftGone) {
		t.Errorf("approving twice: err = %v, want ErrDraftGone", err)
	}
	if n := len(h.thoughts.posts()); n != 2 {
		t.Errorf("thoughts has %d posts after approving twice, want 2", n)
	}

	// The next draft starts where this one ended.
	h.git.commit("5f6a7b8", "add theme toggle button to header")
	h.model.say(answer{text: "Added a theme toggle."}, answer{text: `{"calls":[{"commit":"5f6a7b8","call":"for"}],"reply":"A toggle! Scenes!"}`})
	next, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if next.Draft.Batch.From != "7be03d1" || next.Score != "BRIEF 1-2 DRIFT (1 support) · 26'" {
		t.Errorf("next draft is from %q with score %q", next.Draft.Batch.From, next.Score)
	}
	contains(t, "the next judge prompt", h.model.calls()[3].User, "what happened: "+described)
}

func TestApproveWhenAnOutletFails(t *testing.T) {
	h := newHarness(t)
	r := h.draft(t)
	h.thoughts.failWith(errors.New("503"))

	err := h.app.Approve(h.ctx, h.space, r.Draft.ID)
	var pe *PostError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want a *PostError", err)
	}
	contains(t, "the error", err.Error(), "posted to markdown", "thoughts: 503")
	if ds := h.drafts(t); len(ds) != 0 {
		t.Errorf("the draft is still waiting, so it could be approved and posted again")
	}
	h.thoughts.failWith(nil)
	if err := h.app.PostUnsent(h.ctx, h.space); err != nil {
		t.Fatal(err)
	}
	if md, th := len(h.markdown.posts()), len(h.thoughts.posts()); md != 2 || th != 2 {
		t.Errorf("markdown has %d posts and thoughts %d, want 2 each", md, th)
	}
}

func TestApproveTwiceAtOnce(t *testing.T) {
	h := newHarness(t)
	r := h.draft(t)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = h.app.Approve(h.ctx, h.space, r.Draft.ID)
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrDraftGone), errors.Is(err, ErrStaleDraft):
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d approvals went through, want exactly 1", ok)
	}
	if md, th := len(h.markdown.posts()), len(h.thoughts.posts()); md != 2 || th != 2 {
		t.Errorf("markdown has %d posts and thoughts %d, want 2 each: the reply went out more than once", md, th)
	}
	if n := len(h.thread(t).Entries); n != 2 {
		t.Errorf("the thread has %d entries, want the brief and one reply", n)
	}
}

func TestEdit(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		want    string
		wantErr string
	}{
		{"your words get the pundit's icon", "Three commits and no colour. Restless ⚽", "🎙️ Three commits and no colour. Restless ⚽", ""},
		{"a hashtag is refused", "No colour yet #darkmode", "", "Don't use hashtags"},
		{"too long for thoughts is refused", strings.Repeat("no colour ", 20), "", "the limit is 140"},
		{"three emojis is refused", "⚽ 🏆 🟥 no colour", "", "Use fewer emojis"},
		{"an empty edit is refused", "   ", "", "The reply is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			r := h.draft(t)
			got, err := h.app.Edit(h.ctx, h.space, r.Draft.ID, tt.text)
			saved := h.drafts(t)[0].Draft.Entry.Text
			if tt.wantErr != "" {
				var re *RuleError
				if !errors.As(err, &re) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want a *RuleError mentioning %q", err, tt.wantErr)
				}
				if saved != r.Draft.Entry.Text {
					t.Errorf("a refused edit changed the draft to %q", saved)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Draft.Entry.Text != tt.want || saved != tt.want {
				t.Errorf("reply = %q (saved %q), want %q", got.Draft.Entry.Text, saved, tt.want)
			}
		})
	}
}

func TestOverride(t *testing.T) {
	tests := []struct {
		name      string
		hash      string
		call      engine.Call
		wantScore string
		wantErr   string
	}{
		{"support to for moves the score", "e9f20aa", engine.CallFor, "BRIEF 1-2 DRIFT · 25'", ""},
		{"drift to support takes one off drift", "a41c", engine.CallSupport, "BRIEF 0-1 DRIFT (2 support) · 25'", ""},
		{"a commit that isn't in the draft", "ffffff0", engine.CallFor, "", "isn't one of the new commits"},
		{"a call that isn't a call", "e9f20aa", engine.Call("maybe"), "", "isn't for, support or drift"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			r := h.draft(t)
			got, err := h.app.Override(h.ctx, h.space, r.Draft.ID, tt.hash, tt.call)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Score != tt.wantScore || h.drafts(t)[0].Score != tt.wantScore {
				t.Errorf("score = %q, want %q", got.Score, tt.wantScore)
			}
			if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); err != nil {
				t.Fatal(err)
			}
			if got := h.thread(t).Score().Line(h.clock.Now()); got != tt.wantScore {
				t.Errorf("the approved reply scores %q, want %q", got, tt.wantScore)
			}
		})
	}
}

func TestSkipAndRetry(t *testing.T) {
	h := newHarness(t)
	r := h.draft(t)

	h.model.say(answer{text: described}, answer{text: strings.Replace(judged, "restless", "silent", 1)})
	again, err := h.app.Retry(h.ctx, h.space, r.Draft.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	ds := h.drafts(t)
	if len(ds) != 1 || ds[0].Draft.ID != again.Draft.ID || !strings.Contains(again.Draft.Entry.Text, "silent") {
		t.Fatalf("after trying again the drafts are %+v, want only the fresh one", ds)
	}
	if n := len(h.model.calls()); n != 4 {
		t.Errorf("trying again asked the model %d times in all, want a fresh describe and judge", n)
	}

	h.model.say(answer{err: errors.New("model down")})
	if _, err := h.app.Retry(h.ctx, h.space, again.Draft.ID, ""); err == nil {
		t.Fatal("a failed retry should say so")
	}
	if ds := h.drafts(t); len(ds) != 1 || ds[0].Draft.ID != again.Draft.ID {
		t.Errorf("a failed retry lost the draft: %+v", ds)
	}

	if err := h.app.Skip(h.ctx, h.space, again.Draft.ID); err != nil {
		t.Fatal(err)
	}
	if ds := h.drafts(t); len(ds) != 0 {
		t.Errorf("%d drafts after skipping", len(ds))
	}
	h.model.say(answer{text: described}, answer{text: judged})
	next, err := h.app.Say(h.ctx, h.space, SayRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(next.Draft.Batch.Commits); n != 3 {
		t.Errorf("the draft after skipping covers %d commits, want the same three", n)
	}
	if n := len(h.markdown.posts()); n != 1 {
		t.Errorf("skipping and retrying posted something: markdown has %d posts", n)
	}
}

func TestStaleDraft(t *testing.T) {
	h := newHarness(t)
	r := h.draft(t)
	// Approve the draft's twin from another popup, by hand.
	if _, err := h.app.Store.Update(h.ctx, h.space.Dir, func(th *engine.Thread) error {
		e := r.Draft.Entry
		e.At = h.clock.Now()
		return th.AddReply(e)
	}); err != nil {
		t.Fatal(err)
	}
	ds := h.drafts(t)
	if len(ds) != 1 || !ds[0].Stale {
		t.Fatalf("drafts = %+v, want the one draft marked stale", ds)
	}
	if err := h.app.Approve(h.ctx, h.space, r.Draft.ID); !errors.Is(err, ErrStaleDraft) {
		t.Errorf("approving a stale draft: err = %v, want ErrStaleDraft", err)
	}
}

func TestCancel(t *testing.T) {
	h := newHarness(t)
	h.start(t)
	h.threeCommits()
	h.model.block = true
	ctx, cancel := context.WithCancel(h.ctx)
	done := make(chan error, 1)
	go func() {
		_, err := h.app.Say(ctx, h.space, SayRequest{})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling didn't stop the draft")
	}
	if ds := h.drafts(t); len(ds) != 0 {
		t.Errorf("a cancelled draft was saved")
	}
}
