package thoughts

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// signInTo returns an outlet for f with no sign in yet, opening the sign in page
// with open.
func signInTo(t *testing.T, f *fake, store *MemoryStore, open func(string) error, timeout time.Duration) *Thoughts {
	t.Helper()
	o, err := New(Config{
		URL:           f.srv.URL,
		LockDir:       t.TempDir(),
		Tokens:        store,
		HTTP:          f.srv.Client(),
		Now:           func() time.Time { return now },
		Open:          open,
		SignInTimeout: timeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestSignIn(t *testing.T) {
	f := newFake(t)
	store := &MemoryStore{}
	var opened string
	open := func(u string) error {
		opened = u
		return browser(&http.Client{})(u)
	}
	o := signInTo(t, f, store, open, time.Minute)

	if err := o.SignIn(context.Background()); err != nil {
		t.Fatalf("SignIn: %v", err)
	}

	u, err := url.Parse(opened)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Path != "/oauth/authorize" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" {
		t.Errorf("the sign in page isn't an authorisation request with PKCE: %s", opened)
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.Port() == "" {
		t.Errorf("the redirect isn't a loopback address on its own port: %q", q.Get("redirect_uri"))
	}

	tok, err := store.Load()
	if err != nil {
		t.Fatalf("nothing was saved: %v", err)
	}
	if tok.ClientID != q.Get("client_id") || tok.TokenURL != f.srv.URL+"/oauth/token" || !tok.Expiry.Equal(now.Add(time.Hour)) {
		t.Errorf("saved %v", tok)
	}
	f.mu.Lock()
	c := f.clients[tok.ClientID]
	f.mu.Unlock()
	if c.name != ClientName {
		t.Errorf("registered as %q, want %q", c.name, ClientName)
	}

	if _, err := o.Post(context.Background(), brief("Signed in")); err != nil {
		t.Fatalf("Post after signing in: %v", err)
	}
	if got := f.agents(); len(got) != 1 || got[0] != ClientName {
		t.Errorf("posts are written by %v, want [%s]", got, ClientName)
	}
}

func TestSignInFails(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(f *fake)
		open    func(t *testing.T, cancel context.CancelFunc) func(string) error
		timeout time.Duration
		want    error  // checked with errors.Is when set
		says    string // in the error otherwise
		opens   bool
	}{
		{
			name:  "you press Deny",
			setup: func(f *fake) { f.deny = true },
			open:  func(*testing.T, context.CancelFunc) func(string) error { return browser(&http.Client{}) },
			says:  "access_denied",
			opens: true,
		},
		{
			name:  "the issuer isn't the site",
			setup: func(f *fake) { f.issuer = "https://evil.example" },
			open:  func(*testing.T, context.CancelFunc) func(string) error { return browser(&http.Client{}) },
			says:  "issuer",
		},
		{
			name: "the browser won't open",
			open: func(*testing.T, context.CancelFunc) func(string) error {
				return func(string) error { return errors.New("no display") }
			},
			says:  "no display",
			opens: true,
		},
		{
			name: "you close the popup",
			open: func(_ *testing.T, cancel context.CancelFunc) func(string) error {
				return func(string) error { cancel(); return nil }
			},
			want:  context.Canceled,
			opens: true,
		},
		{
			name:    "nobody signs in before the timeout",
			open:    func(*testing.T, context.CancelFunc) func(string) error { return func(string) error { return nil } },
			timeout: 20 * time.Millisecond,
			want:    context.DeadlineExceeded,
			opens:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			if tt.setup != nil {
				tt.setup(f)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			opened := false
			open := tt.open(t, cancel)
			store := &MemoryStore{}
			timeout := tt.timeout
			if timeout == 0 {
				timeout = time.Minute
			}
			o := signInTo(t, f, store, func(u string) error { opened = true; return open(u) }, timeout)

			err := o.SignIn(ctx)
			switch {
			case err == nil:
				t.Fatal("SignIn succeeded")
			case tt.want != nil && !errors.Is(err, tt.want):
				t.Errorf("got %v, want %v", err, tt.want)
			case tt.says != "" && !strings.Contains(err.Error(), tt.says):
				t.Errorf("got %v, want it to say %q", err, tt.says)
			}
			if opened != tt.opens {
				t.Errorf("the sign in page was opened: %v, want %v", opened, tt.opens)
			}
			if _, err := store.Load(); !errors.Is(err, ErrSignedOut) {
				t.Errorf("a failed sign in saved something: %v", err)
			}
		})
	}
}

// answerTo builds a redirect back to the pundit from a sign in page URL, as if
// something other than Thoughts sent it.
func answerTo(t *testing.T, signIn string, q url.Values) string {
	t.Helper()
	u, err := url.Parse(signIn)
	if err != nil {
		t.Fatal(err)
	}
	back, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatal(err)
	}
	back.RawQuery = q.Encode()
	return back.String()
}

// TestAnAnswerWithTheWrongStateIsIgnored sends a forged answer, or one from an old
// tab, before the real one.
func TestAnAnswerWithTheWrongStateIsIgnored(t *testing.T) {
	f := newFake(t)
	store := &MemoryStore{}
	open := func(u string) error {
		for _, q := range []url.Values{{"code": {"stolen"}, "state": {"forged"}}, {"error": {"access_denied"}}} {
			resp, err := http.Get(answerTo(t, u, q))
			if err != nil {
				return err
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("the wrong answer got %s", resp.Status)
			}
		}
		return browser(&http.Client{})(u)
	}
	if err := signInTo(t, f, store, open, time.Minute).SignIn(context.Background()); err != nil {
		t.Fatalf("the real answer didn't count: %v", err)
	}
	if _, err := store.Load(); err != nil {
		t.Errorf("nothing was saved: %v", err)
	}
}
