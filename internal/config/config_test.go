package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

const fakeKey = "sk-very-secret-do-not-print"

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

var home = env(map[string]string{"HOME": "/home/swm"})

func file(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func TestDefaults(t *testing.T) {
	cfg, err := Load(fstest.MapFS{}, home)
	if err != nil {
		t.Fatal(err)
	}
	wantModels := map[string]Model{
		"local":  {Name: "local", Backend: "openai", BaseURL: "http://localhost:11434/v1", Model: "llama3.1:8b"},
		"claude": {Name: "claude", Backend: "claude-cli", Model: "haiku"},
		"codex":  {Name: "codex", Backend: "codex-cli"},
	}
	if !reflect.DeepEqual(cfg.Models, wantModels) {
		t.Errorf("models:\n got %#v\nwant %#v", cfg.Models, wantModels)
	}
	if !reflect.DeepEqual(cfg.Defaults, Defaults{Pundit: "sport", Outlets: []string{"markdown"}}) {
		t.Errorf("defaults: %#v", cfg.Defaults)
	}
	if cfg.Markdown.Root != "/home/swm/pundit" {
		t.Errorf("markdown root = %q", cfg.Markdown.Root)
	}
	if got := strings.Join(cfg.PunditNames(), " "); got != "sarcastic serious sport" {
		t.Errorf("pundits = %s", got)
	}
}

func TestBuiltInPundits(t *testing.T) {
	cfg, err := Load(fstest.MapFS{}, home)
	if err != nil {
		t.Fatal(err)
	}
	icons := map[string]string{"sport": "🎙️", "sarcastic": "😏", "serious": "🧐"}
	for name, icon := range icons {
		t.Run(name, func(t *testing.T) {
			p, m, err := cfg.Pundit(name)
			if err != nil {
				t.Fatal(err)
			}
			if p.Icon != icon {
				t.Errorf("icon = %q, want %q", p.Icon, icon)
			}
			if m.Name != "claude" {
				t.Errorf("model = %q, want the claude default", m.Name)
			}
			if len(p.Emojis) == 0 {
				t.Error("no emojis")
			}
			// Every voice cares about drift. The judge prompt frames the task, but the
			// persona has to know what it's watching for.
			if !strings.Contains(strings.ToLower(p.Prompt), "drift") || !strings.Contains(p.Prompt, "brief") {
				t.Error("the persona doesn't talk about drift from the brief")
			}
			// The house style: no em or en dashes, and British spelling.
			for _, bad := range []string{"—", "–", "color", "favorite", "analyze"} {
				if strings.Contains(p.Prompt, bad) {
					t.Errorf("the prompt contains %q", bad)
				}
			}
		})
	}
	if _, _, err := cfg.Pundit("pundit-that-isnt"); err == nil {
		t.Error("an unknown pundit should be an error")
	}
}

func TestPunditTOML(t *testing.T) {
	cfg, err := Load(fstest.MapFS{
		FileName: file(`
[models.local]
backend  = "openai"
base_url = "http://localhost:1234/v1"
model    = "qwen2.5:7b"
reasoning = "none"

[models.groq]
backend     = "openai"
base_url    = "https://api.groq.com/openai/v1"
model       = "llama-3.1-8b-instant"
api_key_env = "GROQ_API_KEY"

[defaults]
pundit  = "sarcastic"
outlets = ["markdown", "thoughts"]

[outlets.markdown]
root = "~/notes/pundit"

[outlets.thoughts]
url = "https://thoughts.swm.cc/"
`),
	}, env(map[string]string{"HOME": "/home/swm", "GROQ_API_KEY": fakeKey}))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Models["local"]; got.Model != "qwen2.5:7b" || got.Reasoning != "none" || got.BaseURL != "http://localhost:1234/v1" {
		t.Errorf("local wasn't replaced: %#v", got)
	}
	if _, ok := cfg.Models["claude"]; !ok {
		t.Error("the default claude model was dropped")
	}
	groq := cfg.Models["groq"]
	if groq.APIKey.Reveal() != fakeKey {
		t.Error("the API key wasn't read from the environment")
	}
	if err := groq.Ready(); err != nil {
		t.Errorf("groq should be ready: %v", err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if strings.Contains(fmt.Sprintf(format, cfg), fakeKey) {
			t.Errorf("printing the config with %s shows the key", format)
		}
	}
	if !reflect.DeepEqual(cfg.Defaults, Defaults{Pundit: "sarcastic", Outlets: []string{"markdown", "thoughts"}}) {
		t.Errorf("defaults: %#v", cfg.Defaults)
	}
	if cfg.Markdown.Root != "/home/swm/notes/pundit" {
		t.Errorf("markdown root = %q", cfg.Markdown.Root)
	}
	if cfg.Thoughts.URL != "https://thoughts.swm.cc" {
		t.Errorf("thoughts url = %q", cfg.Thoughts.URL)
	}
}

func TestMissingKeyIsNotFatal(t *testing.T) {
	cfg, err := Load(fstest.MapFS{
		FileName: file(`
[models.openai]
backend     = "openai"
base_url    = "https://api.openai.com/v1"
model       = "gpt-5-mini"
api_key_env = "OPENAI_API_KEY"
`),
	}, home)
	if err != nil {
		t.Fatalf("a model nobody uses shouldn't stop the pundit loading: %v", err)
	}
	err = cfg.Models["openai"].Ready()
	if err == nil || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Errorf("Ready = %v, want it to name the variable", err)
	}
}

func TestUserPundits(t *testing.T) {
	cfg, err := Load(fstest.MapFS{
		"pundits/sport.toml": file(`
name   = "sport"
icon   = "🏏"
emojis = ["🏏"]
model  = "claude"
prompt = "You're a cricket commentator. Drift from the brief is rain stopping play."
`),
		"pundits/nan.toml": file(`
name   = "nan"
icon   = "👵"
model  = "local"
prompt = "You're my nan. You're proud of me whatever, but you'll ask why I'm not doing what I said."
`),
		"pundits/README.md": file("not a pundit"),
	}, home)
	if err != nil {
		t.Fatal(err)
	}
	sport, model, err := cfg.Pundit("sport")
	if err != nil {
		t.Fatal(err)
	}
	if sport.Icon != "🏏" || model.Name != "claude" {
		t.Errorf("the user's sport didn't replace the built-in: %#v", sport)
	}
	if got := strings.Join(cfg.PunditNames(), " "); got != "nan sarcastic serious sport" {
		t.Errorf("pundits = %s", got)
	}
}

func TestInvalid(t *testing.T) {
	pundit := func(name, body string) fstest.MapFS {
		return fstest.MapFS{"pundits/" + name + ".toml": file(body)}
	}
	config := func(body string) fstest.MapFS {
		return fstest.MapFS{FileName: file(body)}
	}

	tests := []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{"a reasoning that isn't one", config(`[models.local]
backend = "openai"
base_url = "http://localhost:1234/v1"
model = "m"
reasoning = "off"`), `reasoning "off" isn't one of none, minimal`},
		{"reasoning on a backend that can't use it", config(`[models.claude]
backend = "claude-cli"
reasoning = "none"`), "doesn't take reasoning"},
		{"pundit without an icon", pundit("quiet", `name = "quiet"
model = "local"
prompt = "Hello"`), "icon is missing"},
		{"pundit whose name isn't its file name", pundit("one", `name = "two"
icon = "🎙️"
model = "local"
prompt = "Hello"`), `doesn't match the file name "one.toml"`},
		{"pundit on a model that doesn't exist", pundit("lost", `name = "lost"
icon = "🎙️"
model = "gpt-9"
prompt = "Hello"`), `model "gpt-9", which isn't in [models]`},
		{"pundit with too many emojis", pundit("loud", `name = "loud"
icon = "📣"
emojis = ["1️⃣", "2️⃣", "3️⃣", "4️⃣", "5️⃣", "6️⃣"]
model = "local"
prompt = "Hello"`), "at most 5"},
		{"pundit with no prompt", pundit("mute", `name = "mute"
icon = "🤐"
model = "local"`), "prompt is missing"},
		{"pundit with a sentence for an icon", pundit("wordy", `name = "wordy"
icon = "a microphone"
model = "local"
prompt = "Hello"`), "single emoji"},
		{"pundit with a typo", pundit("typo", `name = "typo"
icon = "🎙️"
modle = "local"
prompt = "Hello"`), "unknown setting modle"},
		{"pundit that isn't TOML", pundit("broken", `name = `), "not valid TOML"},
		{"unknown backend", config(`[models.x]
backend = "carrier-pigeon"`), `unknown backend "carrier-pigeon"`},
		{"openai with no base_url", config(`[models.x]
backend = "openai"
model = "m"`), "needs a base_url"},
		{"codex-cli with a base_url", config(`[models.x]
backend = "codex-cli"
base_url = "http://localhost:1234/v1"`), "the codex-cli backend doesn't take a base_url"},
		{"default pundit that doesn't exist", config(`[defaults]
pundit = "nobody"`), `[defaults] pundit "nobody" doesn't exist`},
		{"no outlets", config(`[defaults]
outlets = []`), "outlets is empty"},
		{"outlet listed twice", config(`[defaults]
outlets = ["markdown", "markdown"]`), "listed twice"},
		{"empty markdown root", config(`[outlets.markdown]
root = ""`), "root is empty"},
		{"thoughts over plain http", config(`[outlets.thoughts]
url = "http://thoughts.swm.cc"`), "must use https"},
		{"thoughts url that isn't a site", config(`[outlets.thoughts]
url = "thoughts.swm.cc"`), "isn't a site URL"},
		{"thoughts url with a query", config(`[outlets.thoughts]
url = "https://thoughts.swm.cc/?token=x"`), "isn't a site URL"},
		{"thoughts as a default with no url", config(`[defaults]
outlets = ["markdown", "thoughts"]`), "[outlets.thoughts] has no url"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.fsys, home)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

// TestKeysNeverInErrors pastes a key where it doesn't belong and checks no error
// repeats it.
func TestKeysNeverInErrors(t *testing.T) {
	tests := []struct {
		name string
		toml string
	}{
		{"a key pasted as api_key", `[models.x]
backend = "openai"
base_url = "https://example.com/v1"
model = "m"
api_key = "` + fakeKey + `"`},
		{"a key pasted as api_key_env", `[models.x]
backend = "openai"
base_url = "https://example.com/v1"
model = "m"
api_key_env = "` + fakeKey + `"`},
		{"a key in broken TOML", `[models.x]
backend = "openai" "` + fakeKey + `"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(fstest.MapFS{FileName: file(tt.toml)}, home)
			if err == nil {
				t.Fatal("want an error")
			}
			if strings.Contains(err.Error(), fakeKey) || strings.Contains(err.Error(), "sk-") {
				t.Errorf("the error shows the key: %v", err)
			}
		})
	}
}

func TestHomeIsRequiredForTilde(t *testing.T) {
	if _, err := Load(fstest.MapFS{}, env(nil)); err == nil || !strings.Contains(err.Error(), "HOME") {
		t.Errorf("err = %v, want it to say HOME isn't set", err)
	}
	cfg, err := Load(fstest.MapFS{FileName: file(`[outlets.markdown]
root = "/srv/pundit"`)}, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Markdown.Root != "/srv/pundit" {
		t.Errorf("root = %q", cfg.Markdown.Root)
	}
}

func TestSecret(t *testing.T) {
	s := Secret(fakeKey)
	for _, format := range []string{"%v", "%s", "%#v", "%q"} {
		if strings.Contains(fmt.Sprintf(format, s), fakeKey) {
			t.Errorf("%s shows the key", format)
		}
	}
	if Secret("").String() != "" {
		t.Error("an empty secret should print as empty")
	}
}

func TestThoughtsURL(t *testing.T) {
	tests := []struct {
		name, url, want string
	}{
		{"https is kept, without a trailing slash", "https://thoughts.swm.cc/", "https://thoughts.swm.cc"},
		{"http on localhost is fine for a local site", "http://localhost:3000", "http://localhost:3000"},
		{"http on a loopback address is fine", "http://127.0.0.1:3000", "http://127.0.0.1:3000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(fstest.MapFS{FileName: file("[outlets.thoughts]\nurl = \"" + tt.url + "\"")}, home)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Thoughts.URL != tt.want {
				t.Errorf("url = %q, want %q", cfg.Thoughts.URL, tt.want)
			}
		})
	}
}
