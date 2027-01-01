package thoughts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
)

// savedClient is the client this machine registered with a site. Thoughts matches
// redirect URIs exactly, so the client is only any use with the same port. Neither
// is a secret: a public client can do nothing until you press Allow.
type savedClient struct {
	Site     string `json:"site"`
	ClientID string `json:"client_id"`
	Redirect string `json:"redirect"`
}

// clientPath is where the site's client is remembered, beside the refresh lock.
func (t *Thoughts) clientPath() string {
	sum := sha256.Sum256([]byte(t.base))
	return filepath.Join(t.lockDir, "thoughts-client-"+hex.EncodeToString(sum[:8])+".json")
}

// loadClient is the client remembered for the site, and false if there isn't a
// usable one. A file that makes no sense counts as none, and is replaced.
func (t *Thoughts) loadClient() (savedClient, bool) {
	data, err := os.ReadFile(t.clientPath())
	if err != nil {
		return savedClient{}, false
	}
	var c savedClient
	if json.Unmarshal(data, &c) != nil || c.Site != t.base || c.ClientID == "" {
		return savedClient{}, false
	}
	u, err := url.Parse(c.Redirect)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Path != callbackPath {
		return savedClient{}, false
	}
	return c, true
}

// saveClient remembers c.
func (t *Thoughts) saveClient(c savedClient) error {
	f, err := t.clientFile()
	if err != nil {
		return err
	}
	return t.commitClient(f, c)
}

// clientFile makes the file the client will go in, before there's a client. If that
// can't be done there's no point registering one.
func (t *Thoughts) clientFile() (*os.File, error) {
	if err := os.MkdirAll(t.lockDir, 0o700); err != nil {
		return nil, fmt.Errorf("thoughts: remembering the client: %w", err)
	}
	f, err := os.CreateTemp(t.lockDir, "thoughts-client-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("thoughts: remembering the client: %w", err)
	}
	return f, nil
}

// commitClient writes c to f and puts it in place in one go.
func (t *Thoughts) commitClient(f *os.File, c savedClient) error {
	defer os.Remove(f.Name()) // Gone already if the rename worked.
	data, err := json.MarshalIndent(c, "", "  ")
	if err == nil {
		_, err = f.Write(append(data, '\n'))
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), t.clientPath())
	}
	if err != nil {
		return fmt.Errorf("thoughts: remembering the client: %w", err)
	}
	return nil
}

// client is what to sign in with, and a listener on its redirect address. It's the
// remembered client when its port is free and the site still knows it. Otherwise a
// new one is registered on a random port and remembered, before you're asked
// anything, so a sign in you give up on doesn't leave a client behind each time.
func (t *Thoughts) client(ctx context.Context, meta metadata) (savedClient, net.Listener, error) {
	if c, ok := t.loadClient(); ok {
		u, _ := url.Parse(c.Redirect)
		if ln, err := net.Listen("tcp", u.Host); err == nil {
			known, err := t.known(ctx, meta.AuthorizationEndpoint, c)
			if err == nil && known {
				return c, ln, nil
			}
			ln.Close()
			if err != nil {
				return savedClient{}, nil, err
			}
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return savedClient{}, nil, fmt.Errorf("thoughts: listening for the sign in: %w", err)
	}
	c, err := t.newClient(ctx, meta, "http://"+ln.Addr().String()+callbackPath)
	if err != nil {
		ln.Close()
		return savedClient{}, nil, err
	}
	return c, ln, nil
}

// newClient registers a client for redirect and remembers it.
func (t *Thoughts) newClient(ctx context.Context, meta metadata, redirect string) (savedClient, error) {
	f, err := t.clientFile()
	if err != nil {
		return savedClient{}, err
	}
	c := savedClient{Site: t.base, Redirect: redirect}
	if c.ClientID, err = t.register(ctx, meta.RegistrationEndpoint, redirect); err != nil {
		f.Close()
		os.Remove(f.Name())
		return savedClient{}, err
	}
	return c, t.commitClient(f, c)
}

// known asks whether the site still has the client, by asking for its sign in page
// without following it anywhere. Thoughts checks the client before anything else
// and answers 400 if it's been deleted. Nothing is approved by asking.
func (t *Thoughts) known(ctx context.Context, endpoint string, c savedClient) (bool, error) {
	// The challenge is for a verifier nobody keeps, so this can't turn into a sign in.
	page, err := authorizeURL(endpoint, c, randomString(), randomString())
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
	if err != nil {
		return false, fmt.Errorf("thoughts: checking the client: %w", err)
	}
	stay := *t.http
	stay.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := stay.Do(req)
	if err != nil {
		return false, fmt.Errorf("thoughts: checking the client: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	switch {
	case resp.StatusCode == http.StatusBadRequest:
		return false, nil
	case resp.StatusCode < http.StatusInternalServerError:
		// Something in front of the site may turn a program away where it would let
		// your browser through. That says nothing about the client, so carry on.
		return true, nil
	}
	return false, fmt.Errorf("thoughts: checking the client: the site answered %s", resp.Status)
}
