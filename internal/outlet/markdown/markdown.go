// Package markdown is the outlet that writes each thread to a Markdown file:
//
//	<root>/<space-slug>/<YYYY-MM-DD>-<brief-slug>.md
//
// The brief is the heading. Every entry after it is one line with its time and
// text, so a thread reads top to bottom like a match report. Files are linear: a
// reply is always added to the end of its thread's file.
//
// Refs look like "markdown:<path>#<n>", where n counts entries from 1 (the brief).
package markdown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/swmcc/herdr-pundit/internal/engine"
	"github.com/swmcc/herdr-pundit/internal/outlet"
)

// DefaultRoot is where threads go unless config says otherwise. Config expands
// the ~. The outlet itself is always given its root.
const DefaultRoot = "~/pundit"

const (
	refPrefix = "markdown:"
	// maxSlug keeps file names well inside every filesystem's limits.
	maxSlug = 60
	// entryPrefix starts every entry line after the heading, and nothing else.
	entryPrefix = "- "
)

// Markdown writes threads under one root directory.
type Markdown struct {
	root string
	// checked, if set, runs in Remove between the check and the delete, so a test
	// can swap a link in there.
	checked func()
}

// New returns an outlet writing under root.
func New(root string) *Markdown {
	return &Markdown{root: filepath.Clean(root)}
}

// Name is the key used in config.
func (m *Markdown) Name() string { return "markdown" }

// Limits says a Markdown file takes a post of any length.
func (m *Markdown) Limits() engine.Limits { return engine.Limits{} }

// Post starts a new thread file with p as its heading.
func (m *Markdown) Post(ctx context.Context, p outlet.Post) (outlet.Ref, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	day := p.Thread.Started
	if day.IsZero() {
		day = p.At
	}
	dir := filepath.Join(m.root, slug(p.Thread.Space, "space"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("making %s: %w", dir, err)
	}
	base := day.Format("2006-01-02") + "-" + slug(p.Thread.Brief, slug(p.Text, "thread"))
	path, err := create(dir, base, heading(p))
	if err != nil {
		return "", err
	}
	return ref(path, 1), nil
}

// Reply adds p to the end of the thread file parent points into.
func (m *Markdown) Reply(ctx context.Context, parent outlet.Ref, p outlet.Post) (outlet.Ref, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, n, err := m.parse(parent)
	if err != nil {
		return "", err
	}
	count, err := entries(path)
	if err != nil {
		return "", err
	}
	if n > count {
		return "", fmt.Errorf("replying to %s: the thread has %d entries", parent, count)
	}
	if err := appendLine(path, entry(p)); err != nil {
		return "", err
	}
	return ref(path, count+1), nil
}

// create writes a new thread file whole, then links it into place, so a crash
// never leaves half a file and an existing thread is never overwritten. Two
// threads with the same day and brief get -2, -3 and so on.
func create(dir, base string, content []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".pundit-*.tmp")
	if err != nil {
		return "", fmt.Errorf("creating a thread in %s: %w", dir, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return "", fmt.Errorf("writing %s: %w", tmp.Name(), err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("writing %s: %w", tmp.Name(), err)
	}
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name += "-" + strconv.Itoa(i)
		}
		path := filepath.Join(dir, name+".md")
		err := os.Link(tmp.Name(), path)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("creating %s: %w", path, err)
		}
	}
}

// appendLine adds line to path in a single O_APPEND write, so a crash never
// leaves half an entry behind.
func appendLine(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return fmt.Errorf("appending to %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("appending to %s: %w", path, err)
	}
	return nil
}

// entries counts the entries in a thread file: the heading and every entry line.
func entries(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("reading %s: %w", path, err)
	}
	n := 1
	for _, line := range bytes.Split(b, []byte("\n")) {
		if bytes.HasPrefix(line, []byte(entryPrefix)) {
			n++
		}
	}
	return n, nil
}

func ref(path string, n int) outlet.Ref {
	return outlet.Ref(refPrefix + path + "#" + strconv.Itoa(n))
}

// parse splits a ref into its file and entry number, and refuses any ref that
// points outside the root.
func (m *Markdown) parse(r outlet.Ref) (string, int, error) {
	s, ok := strings.CutPrefix(string(r), refPrefix)
	i := strings.LastIndexByte(s, '#')
	if !ok || i < 0 {
		return "", 0, fmt.Errorf("not a markdown ref: %q", r)
	}
	n, err := strconv.Atoi(s[i+1:])
	if err != nil || n < 1 {
		return "", 0, fmt.Errorf("not a markdown ref: %q", r)
	}
	path := filepath.Clean(s[:i])
	if !inside(m.root, path) || filepath.Ext(path) != ".md" {
		return "", 0, fmt.Errorf("markdown ref %q is outside %s", r, m.root)
	}
	return path, n, nil
}

// File is the thread file a ref points into. A ref outside the root is refused.
func (m *Markdown) File(r outlet.Ref) (string, error) {
	path, _, err := m.parse(r)
	return path, err
}

// Remove deletes the thread file a ref points into, for a thread you've
// discarded. It only ever deletes a regular file that is still inside the root
// once every symlink is resolved, so a link can't send it anywhere else. A file
// that's already gone is fine.
//
// The check and the delete go through an os.Root, which won't follow a link out of
// the root, so swapping a link in between them doesn't work either.
func (m *Markdown) Remove(ctx context.Context, r outlet.Ref) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, _, err := m.parse(r)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(m.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deleting %s: resolving %s: %w", path, m.root, err)
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deleting %s: %w", path, err)
	}
	target := filepath.Join(dir, filepath.Base(path))
	if !inside(resolved, target) {
		return fmt.Errorf("deleting %s: it resolves to somewhere outside %s, so it's left alone", path, m.root)
	}
	rel, err := filepath.Rel(resolved, target)
	if err != nil {
		return fmt.Errorf("deleting %s: %w", path, err)
	}

	root, err := os.OpenRoot(resolved)
	if err != nil {
		return fmt.Errorf("deleting %s: %w", path, err)
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deleting %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("deleting %s: it isn't a plain file, so it's left alone", path)
	}
	if m.checked != nil {
		m.checked()
	}
	if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting %s: %w", path, err)
	}
	return nil
}

// inside reports whether path is strictly under root. Both must be clean.
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// heading is a new thread file: the brief with its date, then where and when.
func heading(p outlet.Post) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s %s\n\n", p.At.Format("2006-01-02"), escape(p.Text))
	if p.Thread.Space != "" {
		fmt.Fprintf(&b, "Started at %s in %s.\n\n", p.At.Format("15:04"), escape(p.Thread.Space))
	} else {
		fmt.Fprintf(&b, "Started at %s.\n\n", p.At.Format("15:04"))
	}
	return b.Bytes()
}

// entry is one line: the time, a marker for your own words, the text and, for a
// reply or a final whistle, the score beside it. The pundit's replies already start with its icon.
func entry(p outlet.Post) []byte {
	var b bytes.Buffer
	b.WriteString(entryPrefix)
	fmt.Fprintf(&b, "**%s** ", stamp(p))
	// The pundit posts checkpoints and rebriefs with their marker already on, so
	// it's only added when the text doesn't start with it.
	marker := map[engine.Kind]string{engine.KindCheckpoint: "🙋 ", engine.KindRebrief: "🔄 "}[p.Kind]
	if marker != "" && !strings.HasPrefix(p.Text, strings.TrimSpace(marker)) {
		b.WriteString(marker)
	}
	b.WriteString(escape(p.Text))
	if (p.Kind == engine.KindReply || p.Kind == engine.KindWhistle) && p.Score != "" {
		fmt.Fprintf(&b, " *(%s)*", escape(p.Score))
	}
	b.WriteString("\n")
	return b.Bytes()
}

// stamp is the entry's time, with the date too once the thread has run past
// the day it started.
func stamp(p outlet.Post) string {
	start := p.Thread.Started
	if !start.IsZero() && !sameDay(start, p.At) {
		return p.At.Format("2006-01-02 15:04")
	}
	return p.At.Format("15:04")
}

func sameDay(a, b time.Time) bool {
	b = b.In(a.Location())
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

// escape makes s plain text in Markdown: one line, with every character that
// could start emphasis, code, a link, an image, a heading, a strikethrough or
// raw HTML escaped. A bare URL stays readable as text.
func escape(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		switch r {
		case '\\', '`', '*', '_', '[', ']', '<', '>', '&', '~', '#', '|', '!':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return strings.TrimRight(b.String(), " ")
}

// slug makes s safe as a file name on any filesystem: lower case ASCII letters
// and digits joined by single hyphens, never empty, never a path.
func slug(s, fallback string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if hyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			hyphen = false
			b.WriteRune(r)
			continue
		}
		hyphen = true
	}
	out := b.String()
	if len(out) > maxSlug {
		out = strings.TrimRight(out[:maxSlug], "-")
	}
	if out == "" {
		return fallback
	}
	return out
}
