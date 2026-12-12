package herdr

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// popupContext is what a popup got from herdr 0.9.1, recorded in docs/herdr.md.
const popupContext = `{
  "workspace_id": "w18",
  "workspace_label": "pundit",
  "workspace_cwd": "/Users/swm/Code/herdr-pundit",
  "tab_id": "w18:t1",
  "focused_pane_id": "w18:p1",
  "invocation_source": "api",
  "correlation_id": "cli:plugin"
}`

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestFromEnv(t *testing.T) {
	full := map[string]string{
		ContextEnv:    popupContext,
		StateDirEnv:   "/state",
		ConfigDirEnv:  "/config",
		EntrypointEnv: "say",
	}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for key, val := range full {
			m[key] = val
		}
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}

	tests := []struct {
		name    string
		vars    map[string]string
		want    Env
		wantErr string
		outside bool
	}{
		{
			name: "a popup gets the Space from the JSON",
			vars: full,
			want: Env{
				Space:    Space{ID: "w18", Label: "pundit", Dir: "/Users/swm/Code/herdr-pundit"},
				StateDir: "/state", ConfigDir: "/config", Entrypoint: "say",
			},
		},
		{
			name: "an action has no entrypoint and that's fine",
			vars: with(EntrypointEnv, ""),
			want: Env{
				Space:    Space{ID: "w18", Label: "pundit", Dir: "/Users/swm/Code/herdr-pundit"},
				StateDir: "/state", ConfigDir: "/config",
			},
		},
		{
			name: "no label falls back to the directory's name, and the directory is cleaned",
			vars: with(ContextEnv, `{"workspace_id":"w1","workspace_cwd":"/Users/swm/Code/swm.cc/"}`),
			want: Env{
				Space:    Space{ID: "w1", Label: "swm.cc", Dir: "/Users/swm/Code/swm.cc"},
				StateDir: "/state", ConfigDir: "/config", Entrypoint: "say",
			},
		},
		{name: "run from a shell, it says so", vars: nil, wantErr: ContextEnv + " isn't set", outside: true},
		{name: "no state directory", vars: with(StateDirEnv, ""), wantErr: StateDirEnv + " isn't set", outside: true},
		{name: "JSON that doesn't parse", vars: with(ContextEnv, "{nope"), wantErr: "isn't valid JSON"},
		{name: "no Space directory", vars: with(ContextEnv, `{"workspace_id":"w1"}`), wantErr: "no workspace_cwd"},
		{name: "a relative Space directory", vars: with(ContextEnv, `{"workspace_cwd":"code/app"}`), wantErr: "isn't an absolute path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromEnv(env(tt.vars))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				if errors.Is(err, ErrOutsideHerdr) != tt.outside {
					t.Errorf("errors.Is(err, ErrOutsideHerdr) = %v, want %v", !tt.outside, tt.outside)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FromEnv = %+v, want %+v", got, tt.want)
			}
		})
	}
}
