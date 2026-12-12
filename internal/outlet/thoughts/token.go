package thoughts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/sys/unix"
)

// ErrSignedOut means there's no usable sign in: you never signed in, the client
// was revoked or the refresh token was turned down. The fix is to sign in again.
var ErrSignedOut = errors.New("signed out of Thoughts, sign in again")

// Token is one sign in. It holds secrets, so it never prints them.
type Token struct {
	// ClientID is the herdr-pundit client registered at sign in.
	ClientID string `json:"client_id"`
	// TokenURL is the site's token endpoint, found at sign in.
	TokenURL     string    `json:"token_url"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry"`
}

// String describes the token without its secrets.
func (t Token) String() string {
	return fmt.Sprintf("thoughts token for client %s, expires %s", t.ClientID, t.Expiry.Format(time.RFC3339))
}

// GoString keeps %#v from printing the secrets too.
func (t Token) GoString() string { return t.String() }

// TokenStore keeps the sign in. Load returns ErrSignedOut when there's none.
type TokenStore interface {
	Load() (Token, error)
	Save(Token) error
	Delete() error
}

// keychainService is the name the sign in is filed under in the keychain.
const keychainService = "herdr-pundit"

// Keychain keeps the sign in in the macOS Keychain or the Linux Secret Service,
// one entry per site.
type Keychain struct {
	account string
}

// NewKeychain returns the store for one site's sign in.
func NewKeychain(site string) *Keychain {
	return &Keychain{account: "thoughts " + site}
}

// Load reads the sign in.
func (k *Keychain) Load() (Token, error) {
	s, err := keyring.Get(keychainService, k.account)
	if errors.Is(err, keyring.ErrNotFound) {
		return Token{}, ErrSignedOut
	}
	if err != nil {
		return Token{}, keychainError("reading", err)
	}
	var t Token
	if err := json.Unmarshal([]byte(s), &t); err != nil {
		// Never wrap the JSON error: it can quote the secret.
		return Token{}, fmt.Errorf("%w: the sign in in the keychain is unreadable", ErrSignedOut)
	}
	return t, nil
}

// Save stores the sign in, replacing any before it.
func (k *Keychain) Save(t Token) error {
	b, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("encoding the Thoughts sign in: %w", err)
	}
	if err := keyring.Set(keychainService, k.account, string(b)); err != nil {
		return keychainError("saving", err)
	}
	return nil
}

// Delete forgets the sign in. Forgetting one that isn't there is fine.
func (k *Keychain) Delete() error {
	err := keyring.Delete(keychainService, k.account)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return keychainError("removing", err)
	}
	return nil
}

func keychainError(doing string, err error) error {
	hint := ""
	if runtime.GOOS == "linux" {
		hint = " (Linux needs a Secret Service, like GNOME Keyring or KeePassXC, to keep it)"
	}
	return fmt.Errorf("%s the Thoughts sign in in the system keychain%s: %w", doing, hint, err)
}

// MemoryStore keeps the sign in in memory, for tests and for trying things out.
type MemoryStore struct {
	mu  sync.Mutex
	tok *Token
}

// Load returns the token, or ErrSignedOut.
func (m *MemoryStore) Load() (Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tok == nil {
		return Token{}, ErrSignedOut
	}
	return *m.tok, nil
}

// Save keeps a copy of t.
func (m *MemoryStore) Save(t Token) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tok = &t
	return nil
}

// Delete forgets the token.
func (m *MemoryStore) Delete() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tok = nil
	return nil
}

// expirySkew refreshes a little early, so a token doesn't expire in flight.
const expirySkew = time.Minute

// fresh says whether t's access token can still be used.
func (t *Thoughts) fresh(tok Token) bool {
	return tok.AccessToken != "" && t.now().Add(expirySkew).Before(tok.Expiry)
}

// token returns a usable access token, refreshing it if it has expired.
func (t *Thoughts) token(ctx context.Context) (Token, error) {
	tok, err := t.tokens.Load()
	if err != nil {
		return Token{}, err
	}
	if t.fresh(tok) {
		return tok, nil
	}
	return t.refresh(ctx, tok.AccessToken)
}

// refresh swaps the refresh token for a new pair. stale is the access token that
// is no good any more.
//
// Thoughts rotates refresh tokens: each one works once. Two pundits refreshing
// at the same moment would both spend the same one and the second would be
// signed out. So the refresh happens under a file lock, and the store is read
// again inside it. If someone else refreshed while we waited, their token is
// used and no request is made.
func (t *Thoughts) refresh(ctx context.Context, stale string) (Token, error) {
	if t.beforeLock != nil {
		t.beforeLock()
	}
	unlock, err := lock(ctx, t.lockDir)
	if err != nil {
		return Token{}, err
	}
	defer unlock()

	tok, err := t.tokens.Load()
	if err != nil {
		return Token{}, err
	}
	if tok.AccessToken != stale && t.fresh(tok) {
		return tok, nil
	}
	if tok.RefreshToken == "" || tok.ClientID == "" || tok.TokenURL == "" {
		return Token{}, ErrSignedOut
	}

	next, err := t.exchange(ctx, tok.TokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tok.RefreshToken},
		"client_id":     {tok.ClientID},
	})
	var oe *oauthError
	if errors.As(err, &oe) && (oe.Code == "invalid_grant" || oe.Code == "invalid_client") {
		return Token{}, fmt.Errorf("%w: Thoughts turned down the refresh (%s), so the client may have been revoked", ErrSignedOut, oe.Code)
	}
	if err != nil {
		return Token{}, err
	}
	next.ClientID, next.TokenURL = tok.ClientID, tok.TokenURL
	if next.RefreshToken == "" {
		next.RefreshToken = tok.RefreshToken
	}
	if err := t.tokens.Save(next); err != nil {
		return Token{}, err
	}
	return next, nil
}

// oauthError is an error answer from the token endpoint. It carries only the
// error code, never the request or the body.
type oauthError struct {
	Status int
	Code   string
}

func (e *oauthError) Error() string {
	return fmt.Sprintf("thoughts: the token endpoint answered %d %s", e.Status, e.Code)
}

// exchange posts a form to the token endpoint and returns the tokens it hands
// back, without a client id or token URL.
func (t *Thoughts) exchange(ctx context.Context, tokenURL string, form url.Values) (Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, fmt.Errorf("thoughts: building the token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		// url.Error quotes the URL, never the form, so it's safe to wrap.
		return Token{}, fmt.Errorf("thoughts: asking for a token: %w", err)
	}
	defer resp.Body.Close()

	var body struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		if resp.StatusCode != http.StatusOK {
			return Token{}, &oauthError{Status: resp.StatusCode}
		}
		return Token{}, errors.New("thoughts: the token endpoint's answer is unreadable")
	}
	if resp.StatusCode != http.StatusOK || body.Error != "" {
		return Token{}, &oauthError{Status: resp.StatusCode, Code: clip(body.Error)}
	}
	if body.AccessToken == "" || !strings.EqualFold(body.TokenType, "bearer") {
		return Token{}, errors.New("thoughts: the token endpoint didn't hand back a bearer token")
	}
	return Token{
		AccessToken:  body.AccessToken,
		RefreshToken: body.RefreshToken,
		Expiry:       t.now().Add(time.Duration(body.ExpiresIn) * time.Second),
	}, nil
}

// lockFile is the name of the refresh lock in the lock directory.
const lockFile = "thoughts-refresh.lock"

// lockPoll is how often a waiting pundit tries the lock again. flock can't be
// cancelled, so waiting is a poll that stops when ctx does.
const lockPoll = 20 * time.Millisecond

// lock takes the refresh lock, an exclusive flock on a file in dir, and returns
// the function that lets it go. The lock goes when the process does, so a
// crashed pundit never leaves it held.
func lock(ctx context.Context, dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("making the lock directory %s: %w", dir, err)
	}
	path := filepath.Join(dir, lockFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the refresh lock %s: %w", path, err)
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() {
				_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
				f.Close()
			}, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			f.Close()
			return nil, fmt.Errorf("taking the refresh lock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("waiting for the refresh lock: %w", ctx.Err())
		case <-time.After(lockPoll):
		}
	}
}
