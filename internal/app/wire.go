package app

import (
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/backend/claudecli"
	"github.com/swmcc/herdr-pundit/internal/backend/codexcli"
	"github.com/swmcc/herdr-pundit/internal/backend/openai"
	"github.com/swmcc/herdr-pundit/internal/config"
	"github.com/swmcc/herdr-pundit/internal/github"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/outlet/markdown"
	"github.com/swmcc/herdr-pundit/internal/outlet/thoughts"
	"github.com/swmcc/herdr-pundit/internal/store"
)

// LoadConfig reads pundit.toml and the pundits from configDir. An empty
// configDir means the defaults and the built-in pundits.
func LoadConfig(configDir string, getenv func(string) string) (*config.Config, error) {
	var fsys fs.FS = emptyFS{}
	if configDir != "" {
		fsys = os.DirFS(configDir)
	}
	return config.Load(fsys, getenv)
}

// emptyFS is a config directory with nothing in it.
type emptyFS struct{}

func (emptyFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// New wires the real thing: the store in stateDir, git, the outlets that are
// set up and the backends the config names.
func New(cfg *config.Config, stateDir string) (*App, error) {
	st, err := store.Open(stateDir)
	if err != nil {
		return nil, err
	}
	outlets, err := Outlets(cfg, stateDir)
	if err != nil {
		return nil, err
	}
	return &App{
		Store:   st,
		Git:     GitLog{},
		Config:  cfg,
		Outlets: outlets,
		Backend: NewBackend,
		Briefs:  github.Client{}.Briefs,
		Now:     time.Now,
	}, nil
}

// Outlets builds every outlet the config sets up. Markdown always is. Thoughts
// is when it has a url, and keeps its refresh lock and client in stateDir so every pundit
// on the machine shares it.
func Outlets(cfg *config.Config, stateDir string) (map[string]outlet.Outlet, error) {
	out := map[string]outlet.Outlet{"markdown": markdown.New(cfg.Markdown.Root)}
	if cfg.Thoughts.URL != "" {
		t, err := thoughts.New(thoughts.Config{URL: cfg.Thoughts.URL, LockDir: stateDir})
		if err != nil {
			return nil, err
		}
		out["thoughts"] = t
	}
	return out, nil
}

// NewBackend makes the backend for a model.
func NewBackend(m config.Model) (backend.Backend, error) {
	if err := m.Ready(); err != nil {
		return nil, err
	}
	switch m.Backend {
	case config.BackendOpenAI:
		return openai.New(openai.Config{BaseURL: m.BaseURL, Model: m.Model, Reasoning: m.Reasoning, APIKey: m.APIKey.Reveal()})
	case config.BackendClaudeCLI:
		return claudecli.New(claudecli.Config{Model: m.Model}), nil
	case config.BackendCodexCLI:
		return codexcli.New(codexcli.Config{Model: m.Model}), nil
	}
	return nil, fmt.Errorf("model %q has an unknown backend %q", m.Name, m.Backend)
}
