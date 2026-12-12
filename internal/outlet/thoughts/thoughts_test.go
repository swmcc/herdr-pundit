package thoughts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/outlet/outlettest"
)

// now is the tests' fixed clock.
var now = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)

// signedIn is a fake site and a store already holding a good sign in for it.
type signedIn struct {
	f       *fake
	store   *MemoryStore
	lockDir string
	client  string
	tok     Token
}

func newSignedIn(t *testing.T) *signedIn {
	t.Helper()
	f := newFake(t)
	id := f.addClient(ClientName)
	a, r := f.issue(id)
	s := &signedIn{f: f, store: &MemoryStore{}, lockDir: t.TempDir(), client: id}
	s.tok = Token{ClientID: id, TokenURL: f.srv.URL + "/oauth/token", AccessToken: a, RefreshToken: r, Expiry: now.Add(time.Hour)}
	if err := s.store.Save(s.tok); err != nil {
		t.Fatal(err)
	}
	return s
}

// open returns a new outlet, as a fresh pundit process would make.
func (s *signedIn) open(t *testing.T) *Thoughts {
	t.Helper()
	o, err := New(Config{
		URL:     s.f.srv.URL,
		LockDir: s.lockDir,
		Tokens:  s.store,
		HTTP:    s.f.srv.Client(),
		Now:     func() time.Time { return now },
		Open:    func(string) error { return errors.New("no browser in tests") },
	})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// expire makes the stored access token out of date by the clock.
func (s *signedIn) expire(t *testing.T) {
	t.Helper()
	tok, _ := s.store.Load()
	tok.Expiry = now.Add(-time.Minute)
	if err := s.store.Save(tok); err != nil {
		t.Fatal(err)
	}
}

func TestThoughts(t *testing.T) {
	outlettest.Run(t, func(t *testing.T) outlettest.Fixture {
		s := newSignedIn(t)
		return outlettest.Fixture{
			Open: func() outlet.Outlet { return s.open(t) },
			Parent: func(r outlet.Ref) (outlet.Ref, bool) {
				p, ok := s.f.parent(string(r))
				return outlet.Ref(p), ok
			},
			Sent: s.f.sent,
			Fail: s.f.fail,
		}
	})
}

func brief(text string) outlet.Post {
	return outlet.Post{Text: text, Kind: engine.KindBrief, At: now}
}

func TestPostsAreAttributedToThePundit(t *testing.T) {
	s := newSignedIn(t)
	if _, err := s.open(t).Post(context.Background(), brief("Dark mode")); err != nil {
		t.Fatal(err)
	}
	if got := s.f.agents(); len(got) != 1 || got[0] != ClientName {
		t.Errorf("posts are written by %v, want [%s]", got, ClientName)
	}
}

func TestRefsThatAreNotThoughtsAreRefused(t *testing.T) {
	tests := []struct {
		name string
		ref  outlet.Ref
	}{
		{"another outlet's ref", "markdown:/tmp/a.md#1"},
		{"no id", "thoughts:"},
		{"a path in the id", "thoughts:../admin"},
		{"a query in the id", "thoughts:abc?x=1"},
		{"white space in the id", "thoughts:a b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignedIn(t)
			if _, err := s.open(t).Reply(context.Background(), tt.ref, brief("hi")); err == nil {
				t.Error("Reply accepted the ref")
			}
			if n := s.f.sent(); n != 0 {
				t.Errorf("%d posts reached the site", n)
			}
		})
	}
}

func TestRefresh(t *testing.T) {
	tests := []struct {
		name  string
		stale func(s *signedIn)
	}{
		{"the clock says the token has expired", func(s *signedIn) { s.expire(t) }},
		{"the site turns down a token the clock thinks is good", func(s *signedIn) { s.f.expireAccess(s.tok.AccessToken) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignedIn(t)
			tt.stale(s)
			if _, err := s.open(t).Post(context.Background(), brief("Dark mode")); err != nil {
				t.Fatal(err)
			}
			if s.f.refreshCount() != 1 {
				t.Errorf("%d refreshes, want 1", s.f.refreshCount())
			}
			got, _ := s.store.Load()
			if got.RefreshToken == s.tok.RefreshToken || got.AccessToken == s.tok.AccessToken {
				t.Error("the new tokens weren't saved")
			}
			if got.ClientID != s.client || got.TokenURL != s.tok.TokenURL {
				t.Errorf("the client was lost in the refresh: %v", got)
			}
			if !got.Expiry.Equal(now.Add(time.Hour)) {
				t.Errorf("expiry is %s, want an hour from now", got.Expiry)
			}
			if !s.f.spent(s.tok.RefreshToken) {
				t.Error("the old refresh token still works, so the fake doesn't rotate")
			}
		})
	}
}

// TestRefreshUnderTheLock lines two pundits up so both have read the expired
// token before either refreshes. Without the lock both would spend the same
// refresh token and the fake would sign the second one out.
func TestRefreshUnderTheLock(t *testing.T) {
	s := newSignedIn(t)
	s.expire(t)

	var ready sync.WaitGroup
	ready.Add(2)
	barrier := func() { ready.Done(); ready.Wait() }

	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		o := s.open(t)
		o.beforeLock = barrier
		wg.Go(func() {
			_, err := o.Post(context.Background(), brief(fmt.Sprintf("Pundit %d", i)))
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("Post: %v", err)
		}
	}
	if s.f.refreshCount() != 1 {
		t.Errorf("%d refreshes, want 1", s.f.refreshCount())
	}
	if n := s.f.sent(); n != 2 {
		t.Errorf("%d posts reached the site, want 2", n)
	}
}

func TestTheLockWaitIsCancellable(t *testing.T) {
	dir := t.TempDir()
	unlock, err := lock(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := lock(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
}

func TestSignedOut(t *testing.T) {
	tests := []struct {
		name  string
		spoil func(s *signedIn)
	}{
		{"never signed in", func(s *signedIn) { _ = s.store.Delete() }},
		{"the client was revoked", func(s *signedIn) { s.f.revokeClient(s.client) }},
		{"the client was revoked and the token has expired", func(s *signedIn) { s.expire(t); s.f.revokeClient(s.client) }},
		{"the refresh token was spent elsewhere", func(s *signedIn) {
			s.expire(t)
			if _, err := s.open(t).exchange(context.Background(), s.tok.TokenURL, url.Values{
				"grant_type": {"refresh_token"}, "refresh_token": {s.tok.RefreshToken}, "client_id": {s.client},
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{"signed out on this machine", func(s *signedIn) { _ = s.open(t).SignOut() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignedIn(t)
			tt.spoil(s)
			_, err := s.open(t).Post(context.Background(), brief("Dark mode"))
			if !errors.Is(err, ErrSignedOut) {
				t.Fatalf("got %v, want ErrSignedOut", err)
			}
			if n := s.f.sent(); n != 0 {
				t.Errorf("%d posts reached the site", n)
			}
			for _, secret := range []string{s.tok.AccessToken, s.tok.RefreshToken} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error gives away a token: %v", err)
				}
			}
		})
	}
}

func TestTokensNeverPrint(t *testing.T) {
	tok := Token{ClientID: "c1", AccessToken: "access-secret", RefreshToken: "refresh-secret", Expiry: now}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if got := fmt.Sprintf(verb, tok); strings.Contains(got, "secret") {
			t.Errorf("%s prints a secret: %s", verb, got)
		}
	}
}

func TestKeychain(t *testing.T) {
	keyring.MockInit()
	k := NewKeychain("https://thoughts.example")
	if _, err := k.Load(); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("empty keychain: got %v, want ErrSignedOut", err)
	}
	want := Token{ClientID: "c1", TokenURL: "https://thoughts.example/oauth/token", AccessToken: "a", RefreshToken: "r", Expiry: now}
	if err := k.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := k.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got %#v back", got)
	}
	if err := NewKeychain("https://other.example").Delete(); err != nil {
		t.Errorf("deleting a sign in that isn't there: %v", err)
	}
	if _, err := k.Load(); err != nil {
		t.Errorf("another site's sign out removed this one: %v", err)
	}
	if err := k.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Load(); !errors.Is(err, ErrSignedOut) {
		t.Errorf("after Delete: got %v, want ErrSignedOut", err)
	}
}

func TestNewChecksTheConfig(t *testing.T) {
	tests := []struct {
		name, url, lockDir string
		ok                 bool
	}{
		{"https", "https://thoughts.example/", "/tmp/x", true},
		{"http on loopback", "http://127.0.0.1:3000", "/tmp/x", true},
		{"http on the network", "http://thoughts.example", "/tmp/x", false},
		{"not a URL", "thoughts", "/tmp/x", false},
		{"credentials in the URL", "https://me:pw@thoughts.example", "/tmp/x", false},
		{"no lock directory", "https://thoughts.example", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(Config{URL: tt.url, LockDir: tt.lockDir, Tokens: &MemoryStore{}})
			if (err == nil) != tt.ok {
				t.Errorf("New: err = %v, want ok %v", err, tt.ok)
			}
		})
	}
}

// browser follows the sign in page the way your browser would: the fake's
// authorise page redirects straight back to the pundit.
func browser(c *http.Client) func(string) error {
	return func(u string) error {
		resp, err := c.Get(u)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
}
