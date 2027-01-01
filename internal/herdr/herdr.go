// Package herdr reads what herdr passes the pundit's actions and popups.
//
// Actions and popups get the same HERDR_PLUGIN_CONTEXT_JSON, so this is the one
// code path for both. Popups don't get HERDR_WORKSPACE_ID, so the Space always
// comes from the JSON. See docs/herdr.md.
package herdr

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// The variables herdr sets for a plugin's actions and popups.
const (
	ContextEnv    = "HERDR_PLUGIN_CONTEXT_JSON"
	StateDirEnv   = "HERDR_PLUGIN_STATE_DIR"
	ConfigDirEnv  = "HERDR_PLUGIN_CONFIG_DIR"
	EntrypointEnv = "HERDR_PLUGIN_ENTRYPOINT_ID"
)

// ErrOutsideHerdr means the pundit was run without herdr's variables, most
// likely straight from a shell.
var ErrOutsideHerdr = errors.New("this runs inside herdr, from the Pundit actions (in a terminal, leave out popup: `pundit start`)")

// Space is the herdr Space an action or popup was run in.
type Space struct {
	// ID is herdr's id for the Space, like "w18". It doesn't survive a restart,
	// so threads are never keyed by it.
	ID string
	// Label is the Space's name, for display.
	Label string
	// Dir is the Space's directory, workspace_cwd. Threads are keyed by it.
	Dir string
}

// Env is everything the pundit takes from herdr.
type Env struct {
	Space Space
	// StateDir is where threads, drafts and locks live.
	StateDir string
	// ConfigDir holds pundit.toml and pundits/. It may be empty, which means the
	// defaults.
	ConfigDir string
	// Entrypoint is the popup's id from herdr-plugin.toml. Empty for an action.
	Entrypoint string
}

// context is the part of HERDR_PLUGIN_CONTEXT_JSON the pundit uses.
type context struct {
	WorkspaceID    string `json:"workspace_id"`
	WorkspaceLabel string `json:"workspace_label"`
	WorkspaceCwd   string `json:"workspace_cwd"`
}

// FromEnv reads herdr's variables with getenv. It fails with ErrOutsideHerdr
// when they aren't there at all, and says what's wrong when they are but don't
// make sense.
func FromEnv(getenv func(string) string) (Env, error) {
	raw := strings.TrimSpace(getenv(ContextEnv))
	if raw == "" {
		return Env{}, fmt.Errorf("%s isn't set: %w", ContextEnv, ErrOutsideHerdr)
	}
	var c context
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return Env{}, fmt.Errorf("%s isn't valid JSON: %w", ContextEnv, err)
	}
	if c.WorkspaceCwd == "" {
		return Env{}, fmt.Errorf("%s has no workspace_cwd, so there's no Space to work in. Run the action from a Space", ContextEnv)
	}
	if !filepath.IsAbs(c.WorkspaceCwd) {
		return Env{}, fmt.Errorf("%s has a workspace_cwd that isn't an absolute path: %q", ContextEnv, c.WorkspaceCwd)
	}
	state := getenv(StateDirEnv)
	if state == "" {
		return Env{}, fmt.Errorf("%s isn't set, so there's nowhere to keep threads: %w", StateDirEnv, ErrOutsideHerdr)
	}
	dir := filepath.Clean(c.WorkspaceCwd)
	label := strings.TrimSpace(c.WorkspaceLabel)
	if label == "" {
		label = filepath.Base(dir)
	}
	return Env{
		Space:      Space{ID: c.WorkspaceID, Label: label, Dir: dir},
		StateDir:   state,
		ConfigDir:  getenv(ConfigDirEnv),
		Entrypoint: getenv(EntrypointEnv),
	}, nil
}
