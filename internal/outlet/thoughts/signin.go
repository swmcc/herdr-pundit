package thoughts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"time"
)

// SignIn signs the pundit in to Thoughts through your browser and keeps the
// tokens. It returns once you've pressed Allow (or Deny), the timeout passes or
// ctx is done. It's safe to call when already signed in: the new sign in
// replaces the old one.
//
// It goes like this, following what the Thoughts server does:
//
//  1. Read the site's OAuth metadata from /.well-known/oauth-authorization-server.
//  2. Listen on 127.0.0.1 for the answer, on the port this machine used before or a
//     random one the first time.
//  3. Use the client registered with that exact redirect URI. Thoughts matches them
//     exactly, port and all. If there isn't one, register a public client called
//     herdr-pundit (RFC 7591) and remember it. See client.go.
//  4. Open the authorisation page with PKCE (S256) and a random state. You sign
//     in to Thoughts' admin if you need to and press Allow.
//  5. Take the code from the redirect, swap it for tokens and save them.
func (t *Thoughts) SignIn(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, t.signInTimeout)
	defer cancel()

	meta, err := t.discover(ctx)
	if err != nil {
		return err
	}

	c, ln, err := t.client(ctx, meta)
	if err != nil {
		return err
	}

	verifier := randomString()
	state := randomString()
	page, err := authorizeURL(meta.AuthorizationEndpoint, c, verifier, state)
	if err != nil {
		ln.Close()
		return err
	}

	// The server belongs to SignIn and stops when it returns.
	answers := make(chan answer, 1)
	srv := &http.Server{Handler: callback(state, answers), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	if err := t.open(page); err != nil {
		return fmt.Errorf("thoughts: opening the sign in page: %w", err)
	}

	var a answer
	select {
	case a = <-answers:
	case <-ctx.Done():
		return fmt.Errorf("thoughts: waiting for you to sign in: %w", ctx.Err())
	}
	if a.err != nil {
		return a.err
	}

	tok, err := t.exchange(ctx, meta.TokenEndpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {a.code},
		"redirect_uri":  {c.Redirect},
		"client_id":     {c.ClientID},
		"code_verifier": {verifier},
	})
	if err != nil {
		return err
	}
	tok.ClientID, tok.TokenURL = c.ClientID, meta.TokenEndpoint

	// Saved under the refresh lock, so a refresh in flight can't overwrite it.
	unlock, err := lock(ctx, t.lockDir)
	if err != nil {
		return err
	}
	defer unlock()
	return t.tokens.Save(tok)
}

// callbackPath is where the sign in comes back to.
const callbackPath = "/callback"

// authorizeURL is the sign in page for c, with PKCE and a state.
func authorizeURL(endpoint string, c savedClient, verifier, state string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("thoughts: the authorisation endpoint: %w", err)
	}
	sum := sha256.Sum256([]byte(verifier))
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", c.ClientID)
	q.Set("redirect_uri", c.Redirect)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// metadata is the part of RFC 8414 server metadata the sign in needs.
type metadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
}

// discover reads the site's OAuth metadata and checks it belongs to the site.
func (t *Thoughts) discover(ctx context.Context) (metadata, error) {
	var m metadata
	if err := t.getJSON(ctx, t.base+"/.well-known/oauth-authorization-server", &m); err != nil {
		return m, fmt.Errorf("thoughts: reading the OAuth metadata: %w", err)
	}
	if m.Issuer != t.base {
		return m, fmt.Errorf("thoughts: the OAuth issuer is %q, not %q (set APP_URL on the Thoughts server or fix the URL in config)", clip(m.Issuer), t.base)
	}
	if m.RegistrationEndpoint == "" {
		return m, errors.New("thoughts: the site doesn't let clients register")
	}
	if !slices.Contains(m.CodeChallengeMethods, "S256") {
		return m, errors.New("thoughts: the site doesn't support PKCE with S256")
	}
	for _, e := range []string{m.AuthorizationEndpoint, m.TokenEndpoint, m.RegistrationEndpoint} {
		if err := sameSite(t.base, e); err != nil {
			return m, err
		}
	}
	return m, nil
}

// sameSite refuses an endpoint on another host, so a code or token only ever
// goes to the site you configured.
func sameSite(base, endpoint string) error {
	b, _ := url.Parse(base)
	e, err := url.Parse(endpoint)
	if err != nil || e.Scheme != b.Scheme || e.Host != b.Host {
		return fmt.Errorf("thoughts: the OAuth endpoint %q isn't on %s", clip(endpoint), base)
	}
	return nil
}

// register makes a new public herdr-pundit client for one redirect URI and
// returns its id.
func (t *Thoughts) register(ctx context.Context, endpoint, redirect string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"client_name":                ClientName,
		"redirect_uris":              []string{redirect},
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
	if err != nil {
		return "", fmt.Errorf("thoughts: encoding the registration: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("thoughts: registering: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("thoughts: registering: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("thoughts: registering the %s client: the site answered %s", ClientName, resp.Status)
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil || out.ClientID == "" {
		return "", errors.New("thoughts: registering: the answer had no client id")
	}
	return out.ClientID, nil
}

func (t *Thoughts) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(v)
}

// answer is what came back to the loopback redirect.
type answer struct {
	code string
	err  error
}

// callback handles the redirect back from Thoughts. Only the first answer with the
// right state counts. Any other is turned away and the wait goes on: it may not be
// from Thoughts, or it's from a page an earlier sign in left open on the same port.
func callback(state string, answers chan<- answer) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+callbackPath, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "This isn't the sign in the pundit is waiting for. Use the newest sign in page, or close this tab.", http.StatusBadRequest)
			return
		}
		var a answer
		switch {
		case q.Get("error") != "":
			a.err = fmt.Errorf("thoughts: sign in refused: %s", clip(q.Get("error")))
		case q.Get("code") == "":
			a.err = errors.New("thoughts: the sign in answer had no code")
		default:
			a.code = q.Get("code")
		}
		select {
		case answers <- a:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if a.err != nil {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintln(w, "The pundit couldn't sign in to Thoughts. Go back to herdr and try again.")
			return
		}
		fmt.Fprintln(w, "The pundit is signed in to Thoughts. You can close this tab.")
	})
	return mux
}

// randomString is 32 random bytes, URL safe. It's long enough for a PKCE
// verifier (43 characters) and for a state.
func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails.
	return base64.RawURLEncoding.EncodeToString(b)
}

// OpenBrowser opens u in your browser with open on macOS and xdg-open
// elsewhere. The URL is passed as an argument, never through a shell.
func OpenBrowser(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	if out, err := exec.Command(name, u).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w (%s)", name, err, clip(strconv.Quote(string(out))))
	}
	return nil
}
