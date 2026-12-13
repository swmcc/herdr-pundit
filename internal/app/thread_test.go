package app

import (
	"testing"

	"github.com/swmcc/herdr-pundit/internal/config"
)

func TestDescribeModel(t *testing.T) {
	tests := []struct {
		name string
		m    config.Model
		want string
	}{
		{name: "claude names its model", m: config.Model{Name: "claude", Backend: config.BackendClaudeCLI, Model: "haiku"}, want: "haiku (claude)"},
		{name: "codex with no model says it's codex's default", m: config.Model{Name: "codex", Backend: config.BackendCodexCLI}, want: "codex's default (codex)"},
		{name: "codex names a model it's given", m: config.Model{Name: "codex", Backend: config.BackendCodexCLI, Model: "gpt-5.5"}, want: "gpt-5.5 (codex)"},
		{name: "ollama on localhost is local", m: config.Model{Name: "local", Backend: config.BackendOpenAI, BaseURL: "http://localhost:11434/v1", Model: "llama3.1:8b"}, want: "llama3.1:8b (local)"},
		{name: "a remote api names its host", m: config.Model{Name: "groq", Backend: config.BackendOpenAI, BaseURL: "https://api.groq.com/openai/v1", Model: "llama"}, want: "llama (api.groq.com)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DescribeModel(tt.m); got != tt.want {
				t.Errorf("DescribeModel = %q, want %q", got, tt.want)
			}
		})
	}
}
