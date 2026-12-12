// Package backend talks to models. Each backend is one small implementation of
// Backend, and every implementation passes the shared suite in backendtest.
// See docs/adr/0011-local-first-models.md.
package backend

import (
	"context"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// Backend sends a prompt to a model and returns its text.
type Backend interface {
	// Name is the backend's kind, like "openai" or "claude-cli".
	Name() string

	// Complete sends the prompt and returns the model's reply, untouched. The
	// reply is untrusted: the engine checks it before anyone sees it.
	Complete(ctx context.Context, p engine.Prompt) (string, error)
}
