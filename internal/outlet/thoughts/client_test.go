package thoughts

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clientCount is how many clients have ever been registered and still exist.
func (f *fake) clientCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.clients)
}

func TestSignInAgainUsesTheSameClient(t *testing.T) {
	f := newFake(t)
	store := &MemoryStore{}
	o := signInTo(t, f, store, browser(&http.Client{}), time.Minute)
	for i := range 3 {
		if err := o.SignIn(context.Background()); err != nil {
			t.Fatalf("sign in %d: %v", i+1, err)
		}
	}
	if n := f.clientCount(); n != 1 {
		t.Errorf("%d clients registered for three sign ins, want 1", n)
	}
	if _, err := o.Post(context.Background(), brief("Still signed in")); err != nil {
		t.Errorf("Post: %v", err)
	}
	info, err := os.Stat(o.clientPath())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the client's file: %v, %v", info, err)
	}
	data, _ := os.ReadFile(o.clientPath())
	if strings.Contains(string(data), "secret") {
		t.Errorf("the file holds a token:\n%s", data)
	}
}

func TestGivingUpDoesntPileUpClients(t *testing.T) {
	f := newFake(t)
	f.deny = true
	o := signInTo(t, f, &MemoryStore{}, browser(&http.Client{}), time.Minute)
	for range 3 {
		if err := o.SignIn(context.Background()); err == nil {
			t.Fatal("SignIn succeeded")
		}
	}
	if n := f.clientCount(); n != 1 {
		t.Errorf("%d clients registered, want 1", n)
	}
}

func TestSignInRegistersAfresh(t *testing.T) {
	tests := []struct {
		name string
		// spoil changes things after the first sign in.
		spoil func(t *testing.T, f *fake, o *Thoughts, c savedClient)
		// clients is how many the site has after the second.
		clients int
	}{
		{
			name:    "when the client was revoked",
			spoil:   func(_ *testing.T, f *fake, _ *Thoughts, c savedClient) { f.revokeClient(c.ClientID) },
			clients: 1,
		},
		{
			name: "when its port is taken",
			spoil: func(t *testing.T, _ *fake, _ *Thoughts, c savedClient) {
				u, err := url.Parse(c.Redirect)
				if err != nil {
					t.Fatal(err)
				}
				ln, err := net.Listen("tcp", u.Host)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { ln.Close() })
			},
			clients: 2,
		},
		{
			name: "when its file is broken",
			spoil: func(t *testing.T, _ *fake, o *Thoughts, _ savedClient) {
				if err := os.WriteFile(o.clientPath(), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			clients: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			store := &MemoryStore{}
			o := signInTo(t, f, store, browser(&http.Client{}), time.Minute)
			if err := o.SignIn(context.Background()); err != nil {
				t.Fatal(err)
			}
			first, ok := o.loadClient()
			if !ok {
				t.Fatal("no client was remembered")
			}
			tt.spoil(t, f, o, first)
			if err := o.SignIn(context.Background()); err != nil {
				t.Fatalf("signing in again: %v", err)
			}
			second, ok := o.loadClient()
			tok, err := store.Load()
			if !ok || err != nil || second.ClientID == first.ClientID || tok.ClientID != second.ClientID {
				t.Errorf("remembered %+v after %+v, signed in as %s, %v", second, first, tok.ClientID, err)
			}
			if n := f.clientCount(); n != tt.clients {
				t.Errorf("the site has %d clients, want %d", n, tt.clients)
			}
		})
	}
}

// TestASiteInTroubleDoesntCostAClient checks an error that says nothing about the
// client isn't taken to mean it's gone.
func TestASiteInTroubleDoesntCostAClient(t *testing.T) {
	f := newFake(t)
	o := signInTo(t, f, &MemoryStore{}, browser(&http.Client{}), time.Minute)
	if err := o.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, _ := o.loadClient()
	f.mu.Lock()
	f.authorizeDown = true
	f.mu.Unlock()
	if err := o.SignIn(context.Background()); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("err = %v, want the 503", err)
	}
	u, err := url.Parse(before.Redirect)
	if err != nil {
		t.Fatal(err)
	}
	// A listener left open would cost a client next time.
	if ln, err := net.Listen("tcp", u.Host); err != nil {
		t.Errorf("the port wasn't let go: %v", err)
	} else {
		ln.Close()
	}
	if after, _ := o.loadClient(); after != before || f.clientCount() != 1 {
		t.Errorf("the client changed from %+v to %+v, with %d registered", before, after, f.clientCount())
	}
}

func TestEachSiteHasItsOwnClient(t *testing.T) {
	a, b := newFake(t), newFake(t)
	dir := t.TempDir()
	for _, f := range []*fake{a, b, a, b} {
		o := signInTo(t, f, &MemoryStore{}, browser(&http.Client{}), time.Minute)
		o.lockDir = dir
		if err := o.SignIn(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if a.clientCount() != 1 || b.clientCount() != 1 {
		t.Errorf("%d and %d clients, want one each", a.clientCount(), b.clientCount())
	}
}

func TestAClientThatCantBeRememberedIsntRegistered(t *testing.T) {
	f := newFake(t)
	o := signInTo(t, f, &MemoryStore{}, func(string) error { t.Error("the browser was opened"); return nil }, time.Minute)
	// A file where the directory should be fails for root too, unlike permissions.
	o.lockDir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(o.lockDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := o.SignIn(context.Background()); err == nil || !strings.Contains(err.Error(), "remembering the client") {
		t.Errorf("err = %v", err)
	}
	if n := f.clientCount(); n != 0 {
		t.Errorf("%d clients were registered and lost", n)
	}
}

func TestLoadClientRefuses(t *testing.T) {
	o := signInTo(t, newFake(t), &MemoryStore{}, nil, time.Minute)
	good := savedClient{Site: o.base, ClientID: "c", Redirect: "http://127.0.0.1:4000/callback"}
	with := func(change func(*savedClient)) savedClient { c := good; change(&c); return c }
	tests := []struct {
		name string
		c    savedClient
		ok   bool
	}{
		{"a good one is fine", good, true},
		{"another site's", with(func(c *savedClient) { c.Site = "https://other.example" }), false},
		{"no client id", with(func(c *savedClient) { c.ClientID = "" }), false},
		{"every address on the machine", with(func(c *savedClient) { c.Redirect = "http://0.0.0.0:4000/callback" }), false},
		{"no port", with(func(c *savedClient) { c.Redirect = "http://127.0.0.1/callback" }), false},
		{"another path", with(func(c *savedClient) { c.Redirect = "http://127.0.0.1:4000/else" }), false},
		{"https", with(func(c *savedClient) { c.Redirect = "https://127.0.0.1:4000/callback" }), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := o.saveClient(tt.c); err != nil {
				t.Fatal(err)
			}
			if got, ok := o.loadClient(); ok != tt.ok || ok && got != tt.c {
				t.Errorf("got %+v, %v, want ok %v", got, ok, tt.ok)
			}
		})
	}
	if left, _ := filepath.Glob(filepath.Join(o.lockDir, "*.tmp")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}
