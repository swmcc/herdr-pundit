// Package config loads pundit.toml and the pundits.
//
// pundit.toml names the models, the defaults for a new thread and the outlets'
// settings. Everything has a default, so no file at all is a working
// setup: Claude through `claude -p`, the sport pundit and Markdown.
//
// Three pundits are built in and embedded in the binary. A file in the config
// directory's pundits/ with the same name replaces one.
//
// API keys never live in a file. A model names an environment variable and the key
// is read from it at load time, and no error message ever includes one.
package config

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// FileName is the config file, at the root of the config directory.
const FileName = "pundit.toml"

// PunditsDir is where user pundits live, inside the config directory.
const PunditsDir = "pundits"

// Backend kinds a model can use. See docs/adr/0011-local-first-models.md.
const (
	BackendOpenAI    = "openai"
	BackendClaudeCLI = "claude-cli"
	BackendCodexCLI  = "codex-cli"
)

// MaxEmojis is the most emojis a pundit can list. A handful gives it a voice;
// more and small models scatter them everywhere.
const MaxEmojis = 5

//go:embed pundits/*.toml
var builtin embed.FS

// Secret is an API key. It prints as [redacted] so it can't leak into a log or an
// error by accident. Use Reveal where the key is actually needed.
type Secret string

func (s Secret) String() string {
	if s == "" {
		return ""
	}
	return "[redacted]"
}

// GoString keeps %#v from printing the key.
func (s Secret) GoString() string { return `config.Secret("` + s.String() + `")` }

// Reveal returns the key itself.
func (s Secret) Reveal() string { return string(s) }

// Model is one [models.<name>] entry.
type Model struct {
	Name    string
	Backend string
	// BaseURL is the OpenAI-compatible endpoint. Only the openai backend uses it.
	BaseURL string
	// Model is the model's own name, like "llama3.1:8b".
	Model string
	// Reasoning is how hard a model that thinks first should think, like "none".
	// Empty leaves it to the model. Only the openai backend uses it.
	Reasoning string
	// APIKeyEnv names the environment variable holding the key, if there is one.
	APIKeyEnv string
	// APIKey is read from APIKeyEnv at load time. It's never in the file.
	APIKey Secret
}

// Ready reports whether the model has everything it needs to run. A model that
// names a key variable which isn't set isn't ready. That's only an error when a
// pundit actually uses the model, so Load doesn't fail on it.
func (m Model) Ready() error {
	if m.APIKeyEnv != "" && m.APIKey == "" {
		return fmt.Errorf("model %q needs an API key in the environment variable %s, which isn't set", m.Name, m.APIKeyEnv)
	}
	return nil
}

// Defaults are what a new thread starts with.
type Defaults struct {
	Pundit  string
	Outlets []string
}

// Markdown is [outlets.markdown].
type Markdown struct {
	// Root is the directory threads are written to, with ~ expanded.
	Root string
}

// Thoughts is [outlets.thoughts]. The outlet is only there when URL is set.
type Thoughts struct {
	// URL is the Thoughts site, like "https://thoughts.swm.cc". It must be https,
	// or http on a loopback address, so a token never crosses the network in the
	// clear.
	URL string
}

// Config is everything loaded: pundit.toml, its defaults and the pundits.
type Config struct {
	Models   map[string]Model
	Defaults Defaults
	Markdown Markdown
	Thoughts Thoughts
	Pundits  map[string]engine.Pundit
}

// Pundit returns the named pundit and its model.
func (c *Config) Pundit(name string) (engine.Pundit, Model, error) {
	p, ok := c.Pundits[name]
	if !ok {
		return engine.Pundit{}, Model{}, fmt.Errorf("there's no pundit called %q (have %s)", name, strings.Join(c.PunditNames(), ", "))
	}
	return p, c.Models[p.Model], nil
}

// PunditNames returns the pundits' names, sorted.
func (c *Config) PunditNames() []string {
	names := make([]string, 0, len(c.Pundits))
	for n := range c.Pundits {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Default is the config with no pundit.toml, before ~ is expanded. The built-in
// pundits are added by Load.
func Default() Config {
	return Config{
		Models: map[string]Model{
			"local": {
				Name:    "local",
				Backend: BackendOpenAI,
				BaseURL: "http://localhost:11434/v1",
				Model:   "llama3.1:8b",
			},
			"claude": {
				Name:    "claude",
				Backend: BackendClaudeCLI,
				Model:   "haiku",
			},
			"codex": {
				Name:    "codex",
				Backend: BackendCodexCLI,
			},
		},
		Defaults: Defaults{Pundit: "sport", Outlets: []string{"markdown"}},
		Markdown: Markdown{Root: "~/pundit"},
	}
}

// fileConfig is pundit.toml as written. Pointers tell "not set" from "set empty".
type fileConfig struct {
	Models   map[string]fileModel `toml:"models"`
	Defaults struct {
		Pundit  *string   `toml:"pundit"`
		Outlets *[]string `toml:"outlets"`
	} `toml:"defaults"`
	Outlets struct {
		Markdown struct {
			Root *string `toml:"root"`
		} `toml:"markdown"`
		Thoughts struct {
			URL *string `toml:"url"`
		} `toml:"thoughts"`
	} `toml:"outlets"`
}

type fileModel struct {
	Backend   string `toml:"backend"`
	BaseURL   string `toml:"base_url"`
	Model     string `toml:"model"`
	Reasoning string `toml:"reasoning"`
	APIKeyEnv string `toml:"api_key_env"`
}

type filePundit struct {
	Name   string   `toml:"name"`
	Icon   string   `toml:"icon"`
	Emojis []string `toml:"emojis"`
	Model  string   `toml:"model"`
	Prompt string   `toml:"prompt"`
}

// Load reads pundit.toml and pundits/*.toml from fsys, the plugin's config
// directory, on top of the defaults and the built-in pundits. Neither has to
// exist. getenv reads the environment, for API keys and HOME.
func Load(fsys fs.FS, getenv func(string) string) (*Config, error) {
	cfg := Default()

	data, err := fs.ReadFile(fsys, FileName)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("reading %s: %w", FileName, err)
	default:
		if err := apply(&cfg, data); err != nil {
			return nil, fmt.Errorf("reading %s: %w", FileName, err)
		}
	}

	for name, m := range cfg.Models {
		if m.APIKeyEnv != "" {
			m.APIKey = Secret(getenv(m.APIKeyEnv))
			cfg.Models[name] = m
		}
	}

	root, err := expandHome(cfg.Markdown.Root, getenv)
	if err != nil {
		return nil, fmt.Errorf("reading %s: [outlets.markdown] root: %w", FileName, err)
	}
	cfg.Markdown.Root = root

	cfg.Pundits = map[string]engine.Pundit{}
	if err := loadPundits(cfg.Pundits, builtin, "built-in "); err != nil {
		return nil, err
	}
	if err := loadPundits(cfg.Pundits, fsys, ""); err != nil {
		return nil, err
	}
	for _, p := range cfg.Pundits {
		if _, ok := cfg.Models[p.Model]; !ok {
			return nil, fmt.Errorf("pundit %q uses model %q, which isn't in [models] (have %s)",
				p.Name, p.Model, strings.Join(sortedKeys(cfg.Models), ", "))
		}
	}

	if _, ok := cfg.Pundits[cfg.Defaults.Pundit]; !ok {
		return nil, fmt.Errorf("reading %s: [defaults] pundit %q doesn't exist (have %s)",
			FileName, cfg.Defaults.Pundit, strings.Join(cfg.PunditNames(), ", "))
	}
	return &cfg, nil
}

// Validate says what's wrong with a model's settings, as loading it from pundit.toml
// would. It's for settings that were changed after loading.
func (m Model) Validate() error { return validateModel(m) }

// reasonings are the values of reasoning, as the OpenAI API names them.
var reasonings = []string{"none", "minimal", "low", "medium", "high"}

// apply lays pundit.toml over the defaults. A model with the same name as a
// default replaces it, so the built-in pundits always have "claude" to run on.
func apply(cfg *Config, data []byte) error {
	var f fileConfig
	if err := decodeStrict(data, &f); err != nil {
		return err
	}
	for name, fm := range f.Models {
		m := Model{Name: name, Backend: fm.Backend, BaseURL: fm.BaseURL, Model: fm.Model, Reasoning: fm.Reasoning, APIKeyEnv: fm.APIKeyEnv}
		if err := validateModel(m); err != nil {
			return err
		}
		cfg.Models[name] = m
	}
	if f.Defaults.Pundit != nil {
		cfg.Defaults.Pundit = *f.Defaults.Pundit
	}
	if f.Defaults.Outlets != nil {
		outlets, err := validateOutlets(*f.Defaults.Outlets)
		if err != nil {
			return err
		}
		cfg.Defaults.Outlets = outlets
	}
	if r := f.Outlets.Markdown.Root; r != nil {
		if strings.TrimSpace(*r) == "" {
			return errors.New("[outlets.markdown] root is empty")
		}
		cfg.Markdown.Root = *r
	}
	if u := f.Outlets.Thoughts.URL; u != nil {
		if err := validateSiteURL(*u); err != nil {
			return fmt.Errorf("[outlets.thoughts] url: %w", err)
		}
		cfg.Thoughts.URL = strings.TrimRight(*u, "/")
	}
	for _, o := range cfg.Defaults.Outlets {
		if o == "thoughts" && cfg.Thoughts.URL == "" {
			return errors.New("[defaults] outlets has thoughts, but [outlets.thoughts] has no url")
		}
	}
	return nil
}

// validateSiteURL checks a Thoughts site URL: https, or http on a loopback
// address, with no user, query or fragment.
func validateSiteURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("isn't a site URL like https://thoughts.example.com")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil
		}
	}
	return errors.New("must use https, so your sign in never crosses the network in the clear")
}

// backendNames lists the backends for errors.
var backendNames = strings.Join([]string{BackendOpenAI, BackendClaudeCLI, BackendCodexCLI}, ", ")

var (
	safeName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	envName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func validateModel(m Model) error {
	where := fmt.Sprintf("[models.%s]", m.Name)
	if !safeName.MatchString(m.Name) {
		return fmt.Errorf("%s: model names are lower case letters, digits, - and _", where)
	}
	switch m.Backend {
	case BackendOpenAI:
		if m.BaseURL == "" {
			return fmt.Errorf("%s: the openai backend needs a base_url", where)
		}
		if !strings.HasPrefix(m.BaseURL, "http://") && !strings.HasPrefix(m.BaseURL, "https://") {
			return fmt.Errorf("%s: base_url must start with http:// or https://", where)
		}
		if m.Model == "" {
			return fmt.Errorf("%s: the openai backend needs a model", where)
		}
		if m.Reasoning != "" && !slices.Contains(reasonings, m.Reasoning) {
			return fmt.Errorf("%s: reasoning %q isn't one of %s", where, m.Reasoning, strings.Join(reasonings, ", "))
		}
	case BackendClaudeCLI, BackendCodexCLI:
		if m.BaseURL != "" {
			return fmt.Errorf("%s: the %s backend doesn't take a base_url", where, m.Backend)
		}
		if m.Reasoning != "" {
			return fmt.Errorf("%s: the %s backend doesn't take reasoning", where, m.Backend)
		}
	case "":
		return fmt.Errorf("%s: backend is missing (%s)", where, backendNames)
	default:
		return fmt.Errorf("%s: unknown backend %q (%s)", where, m.Backend, backendNames)
	}
	if m.APIKeyEnv != "" && !envName.MatchString(m.APIKeyEnv) {
		// Don't echo it: someone may have pasted the key itself in here.
		return fmt.Errorf("%s: api_key_env must be the name of an environment variable, not the key", where)
	}
	return nil
}

func validateOutlets(outlets []string) ([]string, error) {
	if len(outlets) == 0 {
		return nil, errors.New("[defaults] outlets is empty: a thread needs somewhere to post")
	}
	seen := map[string]bool{}
	for _, o := range outlets {
		if !safeName.MatchString(o) {
			return nil, fmt.Errorf("[defaults] outlets: %q isn't an outlet name", o)
		}
		if seen[o] {
			return nil, fmt.Errorf("[defaults] outlets: %q is listed twice", o)
		}
		seen[o] = true
	}
	return outlets, nil
}

// loadPundits reads pundits/*.toml from fsys into into, replacing any with the
// same name.
func loadPundits(into map[string]engine.Pundit, fsys fs.FS, kind string) error {
	files, err := fs.Glob(fsys, PunditsDir+"/*.toml")
	if err != nil {
		return fmt.Errorf("listing %spundits: %w", kind, err)
	}
	for _, file := range files {
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			return fmt.Errorf("reading %spundit %s: %w", kind, file, err)
		}
		p, err := parsePundit(data, strings.TrimSuffix(path.Base(file), ".toml"))
		if err != nil {
			return fmt.Errorf("reading %spundit %s: %w", kind, file, err)
		}
		into[p.Name] = p
	}
	return nil
}

func parsePundit(data []byte, stem string) (engine.Pundit, error) {
	var f filePundit
	if err := decodeStrict(data, &f); err != nil {
		return engine.Pundit{}, err
	}
	switch {
	case f.Name == "":
		return engine.Pundit{}, errors.New("name is missing")
	case f.Name != stem:
		return engine.Pundit{}, fmt.Errorf("name %q doesn't match the file name %q", f.Name, stem+".toml")
	case !safeName.MatchString(f.Name):
		return engine.Pundit{}, errors.New("names are lower case letters, digits, - and _")
	case strings.TrimSpace(f.Icon) == "":
		return engine.Pundit{}, errors.New("icon is missing: every reply starts with it, so readers know who's talking")
	case strings.IndexFunc(f.Icon, unicode.IsSpace) >= 0 || len(f.Icon) > 32:
		return engine.Pundit{}, fmt.Errorf("icon %q should be a single emoji", f.Icon)
	case len(f.Emojis) > MaxEmojis:
		return engine.Pundit{}, fmt.Errorf("%d emojis is too many, a pundit can have at most %d", len(f.Emojis), MaxEmojis)
	case f.Model == "":
		return engine.Pundit{}, errors.New("model is missing: name a [models] entry from pundit.toml")
	case strings.TrimSpace(f.Prompt) == "":
		return engine.Pundit{}, errors.New("prompt is missing: it's the pundit's voice")
	}
	for _, e := range f.Emojis {
		if strings.TrimSpace(e) == "" || strings.IndexFunc(e, unicode.IsSpace) >= 0 || len(e) > 32 {
			return engine.Pundit{}, fmt.Errorf("emoji %q should be a single emoji", e)
		}
	}
	return engine.Pundit{
		Name:   f.Name,
		Icon:   f.Icon,
		Emojis: f.Emojis,
		Model:  f.Model,
		Prompt: strings.TrimSpace(f.Prompt),
	}, nil
}

// decodeStrict decodes TOML and refuses keys it doesn't know, so a typo is an
// error rather than a setting that silently does nothing. Its errors name keys and
// positions only. go-toml's detailed errors quote the document, and the document
// might hold a key someone pasted in by mistake.
func decodeStrict(data []byte, v any) error {
	d := toml.NewDecoder(strings.NewReader(string(data)))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		return nil
	}
	var strict *toml.StrictMissingError
	if errors.As(err, &strict) {
		keys := make([]string, 0, len(strict.Errors))
		for _, e := range strict.Errors {
			keys = append(keys, strings.Join(e.Key(), "."))
		}
		return fmt.Errorf("unknown setting %s", strings.Join(keys, ", "))
	}
	var decode *toml.DecodeError
	if errors.As(err, &decode) {
		row, col := decode.Position()
		return fmt.Errorf("line %d, column %d: not valid TOML", row, col)
	}
	return errors.New("not valid TOML")
}

// expandHome turns a leading ~ into the home directory.
func expandHome(p string, getenv func(string) string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home := getenv("HOME")
	if home == "" {
		return "", fmt.Errorf("%s starts with ~ but HOME isn't set", p)
	}
	return path.Join(home, strings.TrimPrefix(p, "~")), nil
}

func sortedKeys(m map[string]Model) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
