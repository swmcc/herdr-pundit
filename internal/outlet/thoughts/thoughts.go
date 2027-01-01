// Package thoughts is the outlet that posts to a Thoughts site
// (https://github.com/swmcc/thoughts) through its MCP server.
//
// The site speaks MCP over streamable HTTP in stateless mode: every request is
// one JSON-RPC POST to <url>/mcp with an OAuth bearer token, and the answer is
// plain JSON. A post is the create_thought tool and a reply is reply_to_thought.
// Thoughts marks both as written by an agent and records the OAuth client's
// name, herdr-pundit, beside them.
//
// Signing in is in signin.go and tokens, the keychain and refreshing under a
// lock are in token.go. See docs/adr/0017-one-thoughts-client-per-machine.md.
//
// Refs look like "thoughts:<id>", where id is the thought's public id.
package thoughts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
)

const (
	// ClientName is the name the pundit registers under. Thoughts shows it beside
	// every post as the agent that wrote it.
	ClientName = "herdr-pundit"

	// MaxLength is Thoughts' limit. Rails counts a string's length in code points.
	MaxLength = 140

	refPrefix = "thoughts:"

	// maxBody caps what is read from any answer, so a broken server can't fill
	// memory.
	maxBody = 1 << 20
)

// Config is everything the outlet needs. Only URL and LockDir are required.
type Config struct {
	// URL is the Thoughts site, like "https://thoughts.swm.cc". It must be https,
	// or http on a loopback address.
	URL string

	// LockDir is where the refresh lock and the remembered client live, normally the plugin's state
	// directory. Every pundit on the machine must use the same one.
	LockDir string

	// Tokens is where the sign in is kept. It defaults to the system keychain.
	Tokens TokenStore

	// HTTP is the client for every request. It defaults to one with a timeout.
	HTTP *http.Client

	// Now is the clock. It defaults to time.Now.
	Now func() time.Time

	// Open shows the sign in page to you. It defaults to OpenBrowser. A popup can
	// pass one that prints the URL as well.
	Open func(url string) error

	// SignInTimeout is how long SignIn waits for you. It defaults to five minutes.
	SignInTimeout time.Duration
}

// Thoughts posts to one Thoughts site.
type Thoughts struct {
	base          string
	lockDir       string
	tokens        TokenStore
	http          *http.Client
	now           func() time.Time
	open          func(string) error
	signInTimeout time.Duration

	// beforeLock runs after a stale token is found and before the refresh lock
	// is taken. Tests use it to line up two refreshers.
	beforeLock func()
}

// New returns an outlet for the site in cfg. It doesn't touch the network or
// the keychain.
func New(cfg Config) (*Thoughts, error) {
	base, err := siteURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	if cfg.LockDir == "" {
		return nil, errors.New("thoughts: a lock directory is needed for refreshing tokens")
	}
	t := &Thoughts{
		base:          base,
		lockDir:       cfg.LockDir,
		tokens:        cfg.Tokens,
		http:          cfg.HTTP,
		now:           cfg.Now,
		open:          cfg.Open,
		signInTimeout: cfg.SignInTimeout,
	}
	if t.tokens == nil {
		t.tokens = NewKeychain(base)
	}
	if t.http == nil {
		t.http = &http.Client{Timeout: 30 * time.Second}
	}
	if t.now == nil {
		t.now = time.Now
	}
	if t.open == nil {
		t.open = OpenBrowser
	}
	if t.signInTimeout <= 0 {
		t.signInTimeout = 5 * time.Minute
	}
	return t, nil
}

// Name is the key used in config.
func (t *Thoughts) Name() string { return "thoughts" }

// Limits says a thought is at most 140 code points.
func (t *Thoughts) Limits() engine.Limits {
	return engine.Limits{Max: MaxLength, Count: engine.CodePoints}
}

// Post publishes p as a new thought.
func (t *Thoughts) Post(ctx context.Context, p outlet.Post) (outlet.Ref, error) {
	if err := t.check(ctx, p); err != nil {
		return "", err
	}
	return t.publish(ctx, "create_thought", map[string]any{"content": p.Text})
}

// Reply publishes p as a reply to the thought parent points to.
func (t *Thoughts) Reply(ctx context.Context, parent outlet.Ref, p outlet.Post) (outlet.Ref, error) {
	if err := t.check(ctx, p); err != nil {
		return "", err
	}
	id, err := parseRef(parent)
	if err != nil {
		return "", err
	}
	return t.publish(ctx, "reply_to_thought", map[string]any{"parent_id": id, "content": p.Text})
}

// SignOut forgets the sign in on this machine.
func (t *Thoughts) SignOut() error {
	return t.tokens.Delete()
}

// check refuses anything that mustn't be sent, before anything is.
func (t *Thoughts) check(ctx context.Context, p outlet.Post) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if utf8.RuneCountInString(p.Text) > MaxLength {
		return outlet.ErrTooLong
	}
	if strings.TrimSpace(p.Text) == "" {
		return errors.New("thoughts: refusing to post an empty thought")
	}
	return nil
}

// publish calls a tool that makes a thought and returns a ref to it. A token
// the site turns down is refreshed and the call tried once more: a 401 means
// nothing was saved.
func (t *Thoughts) publish(ctx context.Context, tool string, args map[string]any) (outlet.Ref, error) {
	tok, err := t.token(ctx)
	if err != nil {
		return "", err
	}
	id, err := t.callTool(ctx, tok.AccessToken, tool, args)
	if errors.Is(err, errUnauthorized) {
		if tok, err = t.refresh(ctx, tok.AccessToken); err != nil {
			return "", err
		}
		id, err = t.callTool(ctx, tok.AccessToken, tool, args)
		if errors.Is(err, errUnauthorized) {
			return "", fmt.Errorf("%w: Thoughts turned down a fresh token", ErrSignedOut)
		}
	}
	if err != nil {
		return "", err
	}
	return outlet.Ref(refPrefix + id), nil
}

// errUnauthorized is a 401 from the MCP endpoint: the token is expired or revoked.
var errUnauthorized = errors.New("thoughts: the access token was turned down")

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcResponse struct {
	Result *struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// callTool runs one MCP tool and returns the id of the thought it made.
func (t *Thoughts) callTool(ctx context.Context, access, tool string, args map[string]any) (string, error) {
	body, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/call",
		Params:  map[string]any{"name": tool, "arguments": args},
	})
	if err != nil {
		return "", fmt.Errorf("thoughts: encoding %s: %w", tool, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/mcp", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("thoughts: %s: %w", tool, err)
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")

	resp, err := t.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("thoughts: %s: %w", tool, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("thoughts: %s: the site answered %s", tool, resp.Status)
	}
	var r rpcResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&r); err != nil {
		return "", fmt.Errorf("thoughts: %s: reading the answer: %w", tool, err)
	}
	switch {
	case r.Error != nil:
		return "", fmt.Errorf("thoughts: %s: %s (%d)", tool, clip(r.Error.Message), r.Error.Code)
	case r.Result == nil || len(r.Result.Content) == 0:
		return "", fmt.Errorf("thoughts: %s: the answer was empty", tool)
	case r.Result.IsError:
		return "", fmt.Errorf("thoughts: %s: %s", tool, clip(r.Result.Content[0].Text))
	}
	var out struct {
		Thought struct {
			ID string `json:"id"`
		} `json:"thought"`
	}
	if err := json.Unmarshal([]byte(r.Result.Content[0].Text), &out); err != nil {
		return "", fmt.Errorf("thoughts: %s: reading the thought: %w", tool, err)
	}
	if !validID(out.Thought.ID) {
		return "", fmt.Errorf("thoughts: %s: the site sent back an id we can't use: %q", tool, clip(out.Thought.ID))
	}
	return out.Thought.ID, nil
}

// parseRef returns the thought id in a ref, refusing anything else.
func parseRef(r outlet.Ref) (string, error) {
	id, ok := strings.CutPrefix(string(r), refPrefix)
	if !ok || !validID(id) {
		return "", fmt.Errorf("not a thoughts ref: %q", r)
	}
	return id, nil
}

// validID accepts the public ids Thoughts makes: short, URL safe tokens.
func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// clip keeps text from the far end short enough for an error message.
func clip(s string) string {
	const max = 200
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "..."
}

// siteURL checks a site or endpoint URL and returns it without a trailing slash.
// It must be https, or http on a loopback address, so a token never crosses
// the network in the clear.
func siteURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("thoughts: %q isn't a site URL", raw)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback(u.Hostname())) {
		return "", fmt.Errorf("thoughts: %q must use https", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
