// Package backendtest is the conformance suite every Backend passes. A backend's
// own test builds it against a fake far end and calls Run. The backend doesn't
// write its own versions of these checks. See docs/adr/0010.
package backendtest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/engine"
)

// Script is what the fake far end does with the next call.
type Script struct {
	// Reply is the model's text. Empty means the model said nothing.
	Reply string
	// Fail, when set, makes the far end fail instead of replying, with this as its
	// explanation (an error body, or stderr and a non-zero exit).
	Fail string
	// Hang makes the far end wait until the caller gives up.
	Hang bool
}

// Seen is what the fake far end received, as the model would understand it.
type Seen struct {
	System string
	User   string
	// JSON is whether the model was asked for a JSON object, by whatever means
	// the backend uses.
	JSON bool
}

// Harness builds a backend against a fake that follows the script. It returns
// the backend and a function that reports what the fake saw on its last call.
type Harness struct {
	New func(t *testing.T, s Script) (backend.Backend, func() Seen)
	// Secret is the credential New configures the backend with, if it has one.
	// The suite checks it never shows up in an error.
	Secret string
}

// patience is how long a call may take to stop once its context is done.
const patience = 5 * time.Second

// Run runs the whole suite.
func Run(t *testing.T, h Harness) {
	t.Helper()
	t.Run("has a name", func(t *testing.T) {
		b, _ := h.New(t, Script{Reply: "ok"})
		if b.Name() == "" {
			t.Error("Name() is empty")
		}
	})
	t.Run("prompt reaches the model", func(t *testing.T) { prompts(t, h) })
	t.Run("reply comes back untouched", func(t *testing.T) { replies(t, h) })
	t.Run("context stops the call", func(t *testing.T) { cancellation(t, h) })
	t.Run("failures are errors", func(t *testing.T) { failures(t, h) })
}

func prompts(t *testing.T, h Harness) {
	tests := []struct {
		name string
		p    engine.Prompt
	}{
		{name: "plain text", p: engine.Prompt{System: "You are a pundit.", User: "abc123 add theme toggle"}},
		{name: "json asked for", p: engine.Prompt{System: "Judge it.", User: "abc123 fix flaky test", JSON: true}},
		{name: "emoji and newlines", p: engine.Prompt{System: "Voice: 🎙️\nKeep it short.", User: "🧑‍💻 one\n\ntwo\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, seen := h.New(t, Script{Reply: "ok"})
			if _, err := b.Complete(context.Background(), tt.p); err != nil {
				t.Fatalf("Complete: %v", err)
			}
			got := seen()
			// A backend may add to the system prompt (to ask for JSON, say) but
			// must not lose any of it.
			if !strings.Contains(got.System, tt.p.System) {
				t.Errorf("system = %q, want it to contain %q", got.System, tt.p.System)
			}
			if got.User != tt.p.User {
				t.Errorf("user = %q, want %q", got.User, tt.p.User)
			}
			if got.JSON != tt.p.JSON {
				t.Errorf("JSON = %v, want %v", got.JSON, tt.p.JSON)
			}
		})
	}
}

func replies(t *testing.T, h Harness) {
	tests := []struct {
		name  string
		reply string
	}{
		{name: "plain", reply: "Back of the net."},
		{name: "emoji, joiners and newlines", reply: "⚽️ Goal!\n\n🧑‍💻 still on the brief 👏🏽\n"},
		{name: "json", reply: `{"calls":[{"commit":"abc123","call":"for"}],"reply":"🎯"}`},
		{name: "leading and trailing space", reply: "  spaced out  "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := h.New(t, Script{Reply: tt.reply})
			got, err := b.Complete(context.Background(), engine.Prompt{System: "s", User: "u"})
			if err != nil {
				t.Fatalf("Complete: %v", err)
			}
			if got != tt.reply {
				t.Errorf("reply = %q, want %q", got, tt.reply)
			}
		})
	}
}

func cancellation(t *testing.T, h Harness) {
	tests := []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{
			name: "already cancelled",
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			want: context.Canceled,
		},
		{
			name: "deadline passes while the model thinks",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 200*time.Millisecond)
			},
			want: context.DeadlineExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := h.New(t, Script{Hang: true})
			ctx, cancel := tt.ctx()
			defer cancel()
			start := time.Now()
			got, err := b.Complete(ctx, engine.Prompt{System: "s", User: "u"})
			if err == nil {
				t.Fatalf("Complete = %q, want an error", got)
			}
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want it to wrap %v", err, tt.want)
			}
			if took := time.Since(start); took > patience {
				t.Errorf("Complete took %s to stop, want under %s", took, patience)
			}
		})
	}
}

func failures(t *testing.T, h Harness) {
	tests := []struct {
		name   string
		script Script
		// want is what the error must say, so you can tell what happened.
		want string
	}{
		{name: "far end fails", script: Script{Fail: "model llama9 not found"}, want: "model llama9 not found"},
		{name: "empty reply", script: Script{Reply: ""}, want: "empty"},
		{name: "blank reply", script: Script{Reply: " \n\t\n"}, want: "empty"},
	}
	if h.Secret != "" {
		tests = append(tests, struct {
			name   string
			script Script
			want   string
		}{name: "far end echoes the secret", script: Script{Fail: "bad key " + h.Secret + " rejected"}, want: "bad key"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := h.New(t, tt.script)
			got, err := b.Complete(context.Background(), engine.Prompt{System: "s", User: "u"})
			if err == nil {
				t.Fatalf("Complete = %q, want an error", got)
			}
			if got != "" {
				t.Errorf("Complete returned %q alongside an error, want nothing", got)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to say %q", err, tt.want)
			}
			if h.Secret != "" && strings.Contains(err.Error(), h.Secret) {
				t.Errorf("error = %q, which gives away the secret", err)
			}
		})
	}
}
