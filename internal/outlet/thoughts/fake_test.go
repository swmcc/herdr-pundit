package thoughts

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// fake is a Thoughts server in memory, built from what the real one does
// (swmcc/thoughts: app/controllers/oauth, app/models/oauth, app/mcp). It does
// dynamic registration, authorisation codes with PKCE, refresh tokens that work
// once and a stateless MCP endpoint with create_thought and reply_to_thought.
type fake struct {
	t   *testing.T
	srv *httptest.Server

	mu      sync.Mutex
	clients map[string]client // by client_id
	codes   map[string]grant  // by code
	access  map[string]string // access token to client_id
	refresh map[string]string // refresh token to client_id
	posts   map[string]post   // by id
	failing bool
	deny    bool // the admin presses Deny
	// authorizeDown makes the sign in page answer 503.
	authorizeDown bool
	issuer        string // overrides the issuer when set
	refreshes     int    // successful refreshes
	issued        int
}

type client struct {
	name     string
	redirect string
}

type grant struct {
	client, redirect, challenge string
}

type post struct {
	parent, content, agent string
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{
		t:       t,
		clients: map[string]client{},
		codes:   map[string]grant{},
		access:  map[string]string{},
		refresh: map[string]string{},
		posts:   map[string]post{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", f.metadata)
	mux.HandleFunc("POST /oauth/register", f.register)
	mux.HandleFunc("GET /oauth/authorize", f.authorize)
	mux.HandleFunc("POST /oauth/token", f.token)
	mux.HandleFunc("POST /mcp", f.mcp)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) next(prefix string) string {
	f.issued++
	return fmt.Sprintf("%s%d", prefix, f.issued)
}

// addClient registers a client the way /oauth/register does.
func (f *fake) addClient(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.next("client-")
	f.clients[id] = client{name: name, redirect: "http://127.0.0.1:1/callback"}
	return id
}

// issue hands a client a token pair, as an approved sign in would.
func (f *fake) issue(clientID string) (access, refresh string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.issueLocked(clientID)
}

func (f *fake) issueLocked(clientID string) (string, string) {
	a, r := f.next("access-secret-"), f.next("refresh-secret-")
	f.access[a] = clientID
	f.refresh[r] = clientID
	return a, r
}

// revokeClient deletes a client and every token it holds, the way destroying an
// Oauth::Client does.
func (f *fake) revokeClient(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.clients, id)
	for k, c := range f.access {
		if c == id {
			delete(f.access, k)
		}
	}
	for k, c := range f.refresh {
		if c == id {
			delete(f.refresh, k)
		}
	}
}

// expireAccess makes one access token stop working, as an hour passing would.
func (f *fake) expireAccess(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.access, token)
}

func (f *fake) metadata(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	issuer := f.issuer
	f.mu.Unlock()
	if issuer == "" {
		issuer = f.srv.URL
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                f.srv.URL + "/oauth/authorize",
		"token_endpoint":                        f.srv.URL + "/oauth/token",
		"registration_endpoint":                 f.srv.URL + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"},
	})
}

func (f *fake) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.RedirectURIs) != 1 || req.AuthMethod != "none" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_client_metadata"})
		return
	}
	u, err := url.Parse(req.RedirectURIs[0])
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_redirect_uri"})
		return
	}
	f.mu.Lock()
	id := f.next("client-")
	f.clients[id] = client{name: req.ClientName, redirect: req.RedirectURIs[0]}
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"client_id": id, "token_endpoint_auth_method": "none"})
}

// authorize stands in for you signing in and pressing Allow or Deny.
func (f *fake) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.authorizeDown {
		http.Error(w, "back soon", http.StatusServiceUnavailable)
		return
	}
	c, ok := f.clients[q.Get("client_id")]
	if !ok || c.redirect != q.Get("redirect_uri") {
		http.Error(w, "Unknown client or redirect URI.", http.StatusBadRequest)
		return
	}
	back, _ := url.Parse(c.redirect)
	v := url.Values{"state": {q.Get("state")}}
	switch {
	case q.Get("response_type") != "code":
		v.Set("error", "unsupported_response_type")
	case q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256":
		v.Set("error", "invalid_request")
	case f.deny:
		v.Set("error", "access_denied")
	default:
		code := f.next("code-")
		f.codes[code] = grant{client: q.Get("client_id"), redirect: c.redirect, challenge: q.Get("code_challenge")}
		v.Set("code", code)
	}
	back.RawQuery = v.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (f *fake) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	clientID := r.PostForm.Get("client_id")
	if _, ok := f.clients[clientID]; !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		g, ok := f.codes[r.PostForm.Get("code")]
		delete(f.codes, r.PostForm.Get("code")) // single use
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || g.client != clientID || g.redirect != r.PostForm.Get("redirect_uri") ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
	case "refresh_token":
		old := r.PostForm.Get("refresh_token")
		if f.refresh[old] != clientID {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		// Rotation: the old refresh token is spent.
		delete(f.refresh, old)
		f.refreshes++
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	a, rt := f.issueLocked(clientID)
	writeJSON(w, http.StatusOK, map[string]any{"access_token": a, "token_type": "Bearer", "expires_in": 3600, "refresh_token": rt})
}

func (f *fake) mcp(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	clientID, ok := f.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.srv.URL+`/.well-known/oauth-protected-resource"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}
	if f.failing {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	var req struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Method != "tools/call" {
		writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32600, "message": "Invalid Request"}})
		return
	}
	toolError := func(msg string) {
		writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"content": []map[string]string{{"type": "text", "text": msg}}, "isError": true,
		}})
	}
	content, parent := req.Params.Arguments["content"], ""
	switch req.Params.Name {
	case "create_thought":
	case "reply_to_thought":
		parent = req.Params.Arguments["parent_id"]
		if _, ok := f.posts[parent]; !ok {
			toolError("No thought with id " + parent)
			return
		}
	default:
		toolError("Unknown tool")
		return
	}
	if content == "" || utf8.RuneCountInString(content) > 140 {
		toolError("Could not save thought: Content is too long (maximum is 140 characters)")
		return
	}
	id := f.next("Th")
	f.posts[id] = post{parent: parent, content: content, agent: f.clients[clientID].name}
	text, _ := json.Marshal(map[string]any{"thought": map[string]any{"id": id, "content": content, "source": "agent", "parent_id": parent}})
	writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
		"content": []map[string]string{{"type": "text", "text": string(text)}}, "isError": false,
	}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// parent, sent and fail are the suite's window onto the far end.
func (f *fake) parent(r string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.posts[strings.TrimPrefix(r, refPrefix)]
	if !ok || p.parent == "" {
		return "", ok
	}
	return refPrefix + p.parent, true
}

func (f *fake) sent() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *fake) fail() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = true
}

// agents lists who the site says wrote each post.
func (f *fake) agents() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, p := range f.posts {
		if !slices.Contains(out, p.agent) {
			out = append(out, p.agent)
		}
	}
	return out
}

func (f *fake) refreshCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshes
}

// spent says whether a refresh token no longer works.
func (f *fake) spent(refresh string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.refresh[refresh]
	return !ok
}
