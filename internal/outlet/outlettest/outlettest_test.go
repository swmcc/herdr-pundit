package outlettest_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
	"github.com/swmcc/herdr-pundit/internal/outlet/outlettest"
)

// farEnd is an in-memory service: posts by id, each with its parent.
type farEnd struct {
	mu      sync.Mutex
	parents map[string]string
	failing bool
}

func (f *farEnd) store(parent string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failing {
		return "", errors.New("503 from the far end")
	}
	if parent != "" {
		if _, ok := f.parents[parent]; !ok {
			return "", fmt.Errorf("no post %s", parent)
		}
	}
	id := fmt.Sprintf("p%d", len(f.parents)+1)
	f.parents[id] = parent
	return id, nil
}

// fake is the smallest well behaved outlet, so the suite can check itself,
// including the limit checks the unlimited markdown outlet skips.
type fake struct {
	far    *farEnd
	limits engine.Limits
}

func (o fake) Name() string          { return "fake" }
func (o fake) Limits() engine.Limits { return o.limits }

func (o fake) Post(ctx context.Context, p outlet.Post) (outlet.Ref, error) {
	return o.Reply(ctx, "", p)
}

func (o fake) Reply(ctx context.Context, parent outlet.Ref, p outlet.Post) (outlet.Ref, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !o.limits.Unlimited() && outlettest.Count(p.Text, o.limits.Count) > o.limits.Max {
		return "", outlet.ErrTooLong
	}
	id, err := o.far.store(strings.TrimPrefix(string(parent), "fake:"))
	if err != nil {
		return "", err
	}
	return outlet.Ref("fake:" + id), nil
}

func TestSuitePassesAWellBehavedOutlet(t *testing.T) {
	for _, l := range []engine.Limits{
		{Max: 140, Count: engine.CodePoints},
		{Max: 300, Count: engine.Graphemes},
		{},
	} {
		t.Run(fmt.Sprintf("max %d counting %d", l.Max, l.Count), func(t *testing.T) {
			outlettest.Run(t, func(t *testing.T) outlettest.Fixture {
				far := &farEnd{parents: map[string]string{}}
				return outlettest.Fixture{
					Open: func() outlet.Outlet { return fake{far: far, limits: l} },
					Parent: func(r outlet.Ref) (outlet.Ref, bool) {
						far.mu.Lock()
						defer far.mu.Unlock()
						p, ok := far.parents[strings.TrimPrefix(string(r), "fake:")]
						if !ok || p == "" {
							return "", ok
						}
						return outlet.Ref("fake:" + p), true
					},
					Sent: func() int {
						far.mu.Lock()
						defer far.mu.Unlock()
						return len(far.parents)
					},
					Fail: func() {
						far.mu.Lock()
						defer far.mu.Unlock()
						far.failing = true
					},
				}
			})
		})
	}
}

func TestCount(t *testing.T) {
	tests := []struct {
		name  string
		s     string
		count engine.Counting
		want  int
	}{
		{"ASCII by code point", "abc", engine.CodePoints, 3},
		{"ASCII by grapheme", "abc", engine.Graphemes, 3},
		{"a ZWJ emoji is three code points", outlettest.Coder, engine.CodePoints, 3},
		{"a ZWJ emoji is one grapheme", outlettest.Coder, engine.Graphemes, 1},
		{"a flag is two code points", "🇬🇧", engine.CodePoints, 2},
		{"a flag is one grapheme", "🇬🇧", engine.Graphemes, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := outlettest.Count(tt.s, tt.count); got != tt.want {
				t.Errorf("Count(%q) = %d, want %d", tt.s, got, tt.want)
			}
		})
	}
}

func TestFill(t *testing.T) {
	tests := []struct {
		name   string
		limits engine.Limits
		want   string
	}{
		{"code points top up with a", engine.Limits{Max: 7, Count: engine.CodePoints}, strings.Repeat(outlettest.Coder, 2) + "a"},
		{"graphemes are all emoji", engine.Limits{Max: 3, Count: engine.Graphemes}, strings.Repeat(outlettest.Coder, 3)},
		{"unlimited is empty", engine.Limits{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := outlettest.Fill(tt.limits, outlettest.Coder); got != tt.want {
				t.Errorf("Fill = %q, want %q", got, tt.want)
			}
		})
	}
}
