package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/swmcc/herdr-pundit/internal/backend"
	"github.com/swmcc/herdr-pundit/internal/backend/backendtest"
	"github.com/swmcc/herdr-pundit/internal/engine"
)

const testKey = "sk-test-0123456789abcdef"

// fake is a chat completions server that follows a script.
type fake struct {
	t      *testing.T
	script backendtest.Script

	mu     sync.Mutex
	seen   backendtest.Seen
	header http.Header
	body   map[string]any
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
		http.Error(w, "wrong endpoint "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("reading the request: %v", err)
		return
	}
	var req request
	var body map[string]any
	if json.Unmarshal(raw, &req) != nil || json.Unmarshal(raw, &body) != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}

	seen := backendtest.Seen{JSON: req.ResponseFormat != nil && req.ResponseFormat.Type == "json_object"}
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			seen.System += m.Content
		case "user":
			seen.User += m.Content
		}
	}
	f.mu.Lock()
	f.seen, f.header, f.body = seen, r.Header.Clone(), body
	f.mu.Unlock()

	switch {
	case f.script.Hang:
		<-r.Context().Done()
		return
	case f.script.Fail != "":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": f.script.Fail}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{
			"message":       map[string]string{"role": "assistant", "content": f.script.Reply},
			"finish_reason": "stop",
		}},
	})
}

func (f *fake) last() backendtest.Seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen
}

// serve starts a server with handler and returns a backend pointed at it.
func serve(t *testing.T, h http.Handler, c Config) *Backend {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c.BaseURL = srv.URL + "/v1/"
	if c.Model == "" {
		c.Model = "llama3.1:8b"
	}
	b, err := New(c)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func TestConformance(t *testing.T) {
	backendtest.Run(t, backendtest.Harness{
		Secret: testKey,
		New: func(t *testing.T, s backendtest.Script) (backend.Backend, func() backendtest.Seen) {
			f := &fake{t: t, script: s}
			return serve(t, f, Config{APIKey: testKey}), f.last
		},
	})
}

func TestNew(t *testing.T) {
	tests := []struct {
		name    string
		c       Config
		wantErr string
	}{
		{name: "ollama on localhost is fine", c: Config{BaseURL: "http://localhost:11434/v1", Model: "llama3.1:8b"}},
		{name: "no scheme is refused", c: Config{BaseURL: "localhost:11434/v1", Model: "m"}, wantErr: "isn't an http or https URL"},
		{name: "another scheme is refused", c: Config{BaseURL: "file:///etc/passwd", Model: "m"}, wantErr: "isn't an http or https URL"},
		{name: "no model is refused", c: Config{BaseURL: "http://localhost:11434/v1"}, wantErr: "no model"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(tt.c)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("New: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("New error = %v, want it to say %q", err, tt.wantErr)
			}
		})
	}
}

func TestRequest(t *testing.T) {
	half := 0.5
	tests := []struct {
		name     string
		c        Config
		wantAuth string
		wantTemp float64
		wantMax  float64
		// wantReasoning is nil when the field mustn't be sent at all.
		wantReasoning any
	}{
		{name: "no key sends no auth header", wantTemp: DefaultTemperature, wantMax: DefaultMaxTokens},
		{name: "a key is sent as a bearer token", c: Config{APIKey: testKey}, wantAuth: "Bearer " + testKey, wantTemp: DefaultTemperature, wantMax: DefaultMaxTokens},
		{name: "settings override the defaults", c: Config{Temperature: &half, MaxTokens: 50}, wantTemp: 0.5, wantMax: 50},
		{name: "reasoning is sent when it's set", c: Config{Reasoning: "none"}, wantTemp: DefaultTemperature, wantMax: DefaultMaxTokens, wantReasoning: "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fake{t: t, script: backendtest.Script{Reply: "ok"}}
			b := serve(t, f, tt.c)
			if _, err := b.Complete(context.Background(), engine.Prompt{System: "s", User: "u"}); err != nil {
				t.Fatalf("Complete: %v", err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if got := f.header.Get("Authorization"); got != tt.wantAuth {
				t.Errorf("Authorization = %q, want %q", got, tt.wantAuth)
			}
			if got := f.body["temperature"]; got != tt.wantTemp {
				t.Errorf("temperature = %v, want %v", got, tt.wantTemp)
			}
			if got := f.body["max_tokens"]; got != tt.wantMax {
				t.Errorf("max_tokens = %v, want %v", got, tt.wantMax)
			}
			if got := f.body["model"]; got != "llama3.1:8b" {
				t.Errorf("model = %v, want llama3.1:8b", got)
			}
			if got := f.body["reasoning_effort"]; got != tt.wantReasoning {
				t.Errorf("reasoning_effort = %v, want %v", got, tt.wantReasoning)
			}
			if got := f.body["stream"]; got != false {
				t.Errorf("stream = %v, want false", got)
			}
		})
	}
}

// TestResponses covers the far end misbehaving in ways only HTTP can.
func TestResponses(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		max     int64
		c       Config
		wantErr string
	}{
		{name: "status and body excerpt are in the error", status: http.StatusTooManyRequests, body: "slow down\nplease", wantErr: "429 Too Many Requests: slow down please"},
		{name: "an empty error body says so", status: http.StatusBadGateway, wantErr: "(no body)"},
		{name: "a long error body is cut short", status: http.StatusInternalServerError, body: strings.Repeat("x", 5000), wantErr: strings.Repeat("x", excerptLen) + "..."},
		{name: "a key shaped string in the body is redacted", status: http.StatusUnauthorized, body: "key sk-other-abcdefghijkl is wrong", wantErr: "key [redacted] is wrong"},
		{name: "an error with a 200 is still an error", status: http.StatusOK, body: `{"error":{"message":"model not loaded"}}`, wantErr: "model not loaded"},
		{name: "a model that thought until it ran out says what to set", status: http.StatusOK, body: `{"choices":[{"message":{"content":"","reasoning":"hmm"},"finish_reason":"length"}]}`, wantErr: `set reasoning = "none"`},
		{name: "one that ran out without thinking isn't told to stop thinking", status: http.StatusOK, body: `{"choices":[{"message":{"content":" "},"finish_reason":"length"}]}`, c: Config{Reasoning: "none"}, wantErr: "Try another model"},
		{name: "no choices is an error", status: http.StatusOK, body: `{"choices":[]}`, wantErr: "no choices"},
		{name: "not json is an error", status: http.StatusOK, body: "<html>proxy</html>", wantErr: "isn't JSON"},
		{name: "a body over the cap is refused", status: http.StatusOK, body: strings.Repeat(" ", 100), max: 10, wantErr: "over 10 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			tt.c.MaxResponse = tt.max
			b := serve(t, h, tt.c)
			_, err := b.Complete(context.Background(), engine.Prompt{System: "s", User: "u"})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to say %q", err, tt.wantErr)
			}
		})
	}
}
