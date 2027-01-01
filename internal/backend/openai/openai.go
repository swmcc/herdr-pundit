// Package openai is a backend for anything that speaks the OpenAI chat
// completions API: Ollama, LM Studio, llama.cpp, vLLM, OpenRouter, Groq and
// OpenAI itself. See docs/adr/0011-local-first-models.md.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// Defaults for the settings Config leaves unset.
const (
	// DefaultTemperature is low, because the pundit wants consistent calls more
	// than it wants surprises.
	DefaultTemperature = 0.2
	// DefaultMaxTokens caps the reply. A judgement and a short post fit easily.
	DefaultMaxTokens = 1024
	// DefaultMaxResponse is the most of a response body we'll read.
	DefaultMaxResponse = 1 << 20
	// DefaultTimeout bounds a call when the context doesn't. Local models on a
	// laptop can be slow.
	DefaultTimeout = 5 * time.Minute
)

// excerptLen is how much of a failed response body goes in an error.
const excerptLen = 200

// Config says where the API is and how to call it.
type Config struct {
	// BaseURL is the API root, like http://localhost:11434/v1 for Ollama.
	BaseURL string
	// Model is the model name the API knows, like llama3.1:8b.
	Model string
	// APIKey is sent as a bearer token when set. Config resolves it from an
	// environment variable. It never comes from a file.
	APIKey string
	// Reasoning is sent as reasoning_effort when set, like "none" or "low". Unset
	// sends nothing, because some servers refuse the field.
	Reasoning string
	// Temperature defaults to DefaultTemperature when nil.
	Temperature *float64
	// MaxTokens defaults to DefaultMaxTokens when zero.
	MaxTokens int
	// MaxResponse is the most of a response body to read, in bytes. It defaults
	// to DefaultMaxResponse when zero.
	MaxResponse int64
	// Client defaults to an http.Client with DefaultTimeout.
	Client *http.Client
}

// Backend calls an OpenAI compatible chat completions endpoint.
type Backend struct {
	endpoint    string
	model       string
	key         string
	reasoning   string
	temperature float64
	maxTokens   int
	maxResponse int64
	client      *http.Client
}

// New checks the config and fills in the defaults.
func New(c Config) (*Backend, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("openai: base URL %q isn't an http or https URL", c.BaseURL)
	}
	if strings.TrimSpace(c.Model) == "" {
		return nil, errors.New("openai: no model set")
	}
	b := &Backend{
		endpoint:    strings.TrimRight(c.BaseURL, "/") + "/chat/completions",
		model:       c.Model,
		key:         c.APIKey,
		reasoning:   c.Reasoning,
		temperature: DefaultTemperature,
		maxTokens:   c.MaxTokens,
		maxResponse: c.MaxResponse,
		client:      c.Client,
	}
	if c.Temperature != nil {
		b.temperature = *c.Temperature
	}
	if b.maxTokens <= 0 {
		b.maxTokens = DefaultMaxTokens
	}
	if b.maxResponse <= 0 {
		b.maxResponse = DefaultMaxResponse
	}
	if b.client == nil {
		b.client = &http.Client{Timeout: DefaultTimeout}
	}
	return b, nil
}

// Name is the backend's kind.
func (b *Backend) Name() string { return "openai" }

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type request struct {
	Model          string          `json:"model"`
	Messages       []message       `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	Stream         bool            `json:"stream"`
	Reasoning      string          `json:"reasoning_effort,omitempty"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type apiError struct {
	Message string `json:"message"`
}

type response struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	// Some gateways report errors with a 200 and this field.
	Error *apiError `json:"error"`
}

// Complete sends the prompt as a system and a user message and returns the
// first choice's text, untouched.
func (b *Backend) Complete(ctx context.Context, p engine.Prompt) (string, error) {
	req := request{
		Model: b.model,
		Messages: []message{
			{Role: "system", Content: p.System},
			{Role: "user", Content: p.User},
		},
		Temperature: b.temperature,
		MaxTokens:   b.maxTokens,
		Reasoning:   b.reasoning,
	}
	if p.JSON {
		req.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("openai: encoding the request: %w", err)
	}

	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("openai: building the request: %w", err)
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	if b.key != "" {
		hr.Header.Set("Authorization", "Bearer "+b.key)
	}

	resp, err := b.client.Do(hr)
	if err != nil {
		return "", fmt.Errorf("openai: calling %s: %w", b.model, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, b.maxResponse+1))
	if err != nil {
		return "", fmt.Errorf("openai: reading the response from %s: %w", b.model, err)
	}
	if int64(len(raw)) > b.maxResponse {
		return "", fmt.Errorf("openai: response from %s is over %d bytes", b.model, b.maxResponse)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("openai: %s returned %s: %s", b.model, resp.Status, b.excerpt(raw))
	}

	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", fmt.Errorf("openai: %s sent a response that isn't JSON: %s", b.model, b.excerpt(raw))
	}
	if r.Error != nil {
		return "", fmt.Errorf("openai: %s returned an error: %s", b.model, b.excerpt([]byte(r.Error.Message)))
	}
	if len(r.Choices) == 0 {
		return "", fmt.Errorf("openai: %s returned no choices: %s", b.model, b.excerpt(raw))
	}
	text := r.Choices[0].Message.Content
	if strings.TrimSpace(text) == "" && r.Choices[0].FinishReason == "length" {
		// A model that thinks first can spend the whole reply on it.
		if b.reasoning == "none" {
			return "", fmt.Errorf("openai: %s ran out of room before it said anything, even with reasoning = \"none\". Try another model or give it a bigger context", b.model)
		}
		return "", fmt.Errorf("openai: %s ran out of room before it said anything. If it's a model that thinks first, set reasoning = \"none\" for it in pundit.toml, or \"low\" if it won't take that", b.model)
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("openai: %s returned an empty reply (finish reason %q)", b.model, r.Choices[0].FinishReason)
	}
	return text, nil
}

// keyLike matches strings shaped like common API keys, in case the far end
// echoes one that isn't ours.
var keyLike = regexp.MustCompile(`\b(sk|gsk|pk|rk)[-_][A-Za-z0-9_-]{8,}`)

// excerpt is a short, single line, secret free piece of a body, for errors.
func (b *Backend) excerpt(raw []byte) string {
	s := string(raw)
	if b.key != "" {
		s = strings.ReplaceAll(s, b.key, "[redacted]")
	}
	s = keyLike.ReplaceAllString(s, "[redacted]")
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "(no body)"
	}
	if utf8.RuneCountInString(s) > excerptLen {
		s = string([]rune(s)[:excerptLen]) + "..."
	}
	return s
}
