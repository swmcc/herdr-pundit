// Package gitlog reads what's been committed since the pundit last spoke: commit
// subjects and the diff stats, and nothing else.
//
// It never reads a diff, and nothing it returns is from a commit body except the
// subjects a squash lists. The pundit sees subjects and file names only, because
// those were already written for other people to read. See
// docs/adr/0007-subjects-and-stat-only.md and
// docs/adr/0016-unpack-merges-and-squashes.md.
package gitlog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/swmcc/herdr-pundit/internal/engine"
)

// ErrNotRepo is returned when the directory isn't inside a git repository.
var ErrNotRepo = errors.New("not a git repository")

// ErrNoWorkTree is returned inside a bare repository or a .git directory.
var ErrNoWorkTree = errors.New("in a git repository, but not in its files")

// ErrNoCommits is returned for a repository with nothing committed yet.
var ErrNoCommits = errors.New("the repository has no commits yet")

// UnreachableError means the commit a batch should start from is no longer in
// HEAD's history. Usually the history was rewritten (a rebase, an amend or a
// reset) after the pundit last spoke.
type UnreachableError struct {
	// From is the commit the batch was asked to start from.
	From string
	// Head is where HEAD is now.
	Head string
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("commit %s is no longer in the history of HEAD (%s), so the history was probably rewritten",
		short(e.From), short(e.Head))
}

// Head returns the full hash of the commit HEAD points at.
func Head(ctx context.Context, dir string) (string, error) {
	if err := checkRepo(ctx, dir); err != nil {
		return "", err
	}
	out, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", ErrNoCommits
		}
		return "", fmt.Errorf("reading HEAD in %s: %w", dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Top is the top directory of the repository dir is in.
func Top(ctx context.Context, dir string) (string, error) {
	if err := checkRepo(ctx, dir); err != nil {
		return "", err
	}
	out, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && ctx.Err() == nil {
			return "", fmt.Errorf("%s: %w", dir, ErrNoWorkTree)
		}
		return "", fmt.Errorf("finding the top of the repository around %s: %w", dir, err)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// Branch is the name of the branch checked out in dir, or "" if HEAD isn't on one.
func Branch(ctx context.Context, dir string) (string, error) {
	if err := checkRepo(ctx, dir); err != nil {
		return "", err
	}
	out, err := git(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "", nil
		}
		return "", fmt.Errorf("reading the branch in %s: %w", dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Since returns the commits after from up to HEAD, oldest first, and the combined
// diff stat between them. from is exclusive. An empty from means everything since
// the first commit.
//
// A merge shows up as the commits it brought in and never as itself, so its work
// isn't counted twice. A squash shows up as the commits it lists, or as itself if
// it doesn't list any. A squash and the commits it was made from do both show up
// if both are in the range, because nothing in git ties them together. If all that's new is a merge of commits from already has,
// the batch is empty. The stat is tree to tree, so it's the same either way. Files is
// what each commit changed by itself.
func Since(ctx context.Context, dir, from string) (engine.Batch, error) {
	batch, rangeArg, err := since(ctx, dir, from)
	if err != nil || len(batch.Commits) == 0 {
		return batch, err
	}
	base := from
	if from == "" {
		if base, err = emptyTree(ctx, dir); err != nil {
			return engine.Batch{}, err
		}
	}
	if batch.Stat, err = numstat(ctx, dir, base, batch.To); err != nil {
		return engine.Batch{}, err
	}
	if batch.Files, err = perCommit(ctx, dir, rangeArg); err != nil {
		return engine.Batch{}, err
	}
	return batch, nil
}

// Commits is the commits Since would return, without reading what they changed. It's
// for a git hook, which can't keep you waiting while a big range is compared.
func Commits(ctx context.Context, dir, from string) ([]engine.Commit, error) {
	batch, _, err := since(ctx, dir, from)
	return batch.Commits, err
}

// since is the batch without its files, and the range it covers.
func since(ctx context.Context, dir, from string) (engine.Batch, string, error) {
	head, err := Head(ctx, dir)
	if err != nil {
		return engine.Batch{}, "", err
	}
	rangeArg := "HEAD"
	if from != "" {
		if err := checkReachable(ctx, dir, from, head); err != nil {
			return engine.Batch{}, "", err
		}
		rangeArg = from + "..HEAD"
	}
	list, err := commits(ctx, dir, rangeArg)
	if err != nil {
		return engine.Batch{}, "", err
	}
	return engine.Batch{From: from, To: head, Commits: list}, rangeArg, nil
}

// Root returns the full hash of the first commit on HEAD's first parent line.
func Root(ctx context.Context, dir string) (string, error) {
	if _, err := Head(ctx, dir); err != nil {
		return "", err
	}
	out, err := git(ctx, dir, "rev-list", "--first-parent", "--max-parents=0", "HEAD")
	if err != nil {
		return "", fmt.Errorf("finding the first commit in %s: %w", dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func checkRepo(ctx context.Context, dir string) error {
	if _, err := git(ctx, dir, "rev-parse", "--git-dir"); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("%s: %w", dir, ErrNotRepo)
		}
		return fmt.Errorf("running git in %s: %w", dir, err)
	}
	return nil
}

// checkReachable makes sure from still exists and is an ancestor of HEAD.
func checkReachable(ctx context.Context, dir, from, head string) error {
	if strings.HasPrefix(from, "-") {
		return fmt.Errorf("%q is not a commit", from)
	}
	unreachable := &UnreachableError{From: from, Head: head}
	if _, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", from+"^{commit}"); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			// The commit is gone altogether, garbage collected after a rewrite.
			return unreachable
		}
		return fmt.Errorf("checking %s in %s: %w", short(from), dir, err)
	}
	_, err := git(ctx, dir, "merge-base", "--is-ancestor", from, head)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return unreachable
	default:
		return fmt.Errorf("checking %s is in the history of HEAD in %s: %w", short(from), dir, err)
	}
}

// commits lists the commits in rangeArg, oldest first and a branch at a time,
// with merges left out and squashes unpacked. Fields and records are NUL separated
// so no subject or body can break the parsing.
//
// The commits out of a squash aren't in the history, so they have no hash of their
// own there. Each gets the squash's with its place in the list, like a41c9e2.1,
// because every commit in a batch needs a different one.
func commits(ctx context.Context, dir, rangeArg string) ([]engine.Commit, error) {
	out, err := git(ctx, dir, "log", "--no-show-signature", "--no-merges", "--topo-order", "--reverse", "-z",
		"--format=%h%x00%s%x00%b%x00%ct", "--end-of-options", rangeArg)
	if err != nil {
		return nil, fmt.Errorf("listing commits %s in %s: %w", rangeArg, dir, err)
	}
	fields := splitNUL(out)
	if len(fields)%4 != 0 {
		return nil, fmt.Errorf("listing commits %s in %s: unexpected git log output", rangeArg, dir)
	}
	list := make([]engine.Commit, 0, len(fields)/4)
	for i := 0; i < len(fields); i += 4 {
		hash, subject, body := fields[i], fields[i+1], fields[i+2]
		secs, err := strconv.ParseInt(fields[i+3], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("reading the commit time of %s: %w", hash, err)
		}
		when := time.Unix(secs, 0).UTC()
		inside := squashed(subject, body)
		if len(inside) == 0 {
			list = append(list, engine.Commit{Hash: hash, Subject: subject, When: when})
			continue
		}
		for n, s := range inside {
			list = append(list, engine.Commit{Hash: fmt.Sprintf("%s.%d", hash, n+1), Subject: s, When: when})
		}
	}
	return list, nil
}

// numstat is git diff --numstat between two trees.
func numstat(ctx context.Context, dir, from, to string) ([]engine.FileStat, error) {
	out, err := git(ctx, dir, "diff", "--numstat", "-z", "--find-renames",
		"--no-ext-diff", "--no-textconv", "--end-of-options", from, to)
	if err != nil {
		return nil, fmt.Errorf("reading the diff stat in %s: %w", dir, err)
	}
	stats, _, err := parseStat(splitNUL(out))
	if err != nil {
		return nil, fmt.Errorf("reading the diff stat in %s: %w", dir, err)
	}
	return stats, nil
}

// commitMark starts each commit's record in the output perCommit reads. A file's
// record starts with its counts, so nothing in one can be taken for it.
const commitMark = "\x01"

// perCommit is what each commit in rangeArg changed by itself, by its short hash,
// leaving out merges.
func perCommit(ctx context.Context, dir, rangeArg string) (map[string][]engine.FileStat, error) {
	out, err := git(ctx, dir, "log", "--no-show-signature", "--root", "--no-merges", "-z", "--format=%x01%h", "--numstat", "--find-renames",
		"--no-ext-diff", "--no-textconv", "--end-of-options", rangeArg)
	if err != nil {
		return nil, fmt.Errorf("reading what each commit changed in %s: %w", dir, err)
	}
	files := map[string][]engine.FileStat{}
	for fields := splitNUL(out); len(fields) > 0; {
		hash, ok := strings.CutPrefix(fields[0], commitMark)
		if !ok {
			return nil, fmt.Errorf("reading what each commit changed in %s: unexpected record %q", dir, fields[0])
		}
		if fields = fields[1:]; len(fields) > 0 {
			// git puts a newline between a commit and its files.
			fields[0] = strings.TrimPrefix(fields[0], "\n")
		}
		if files[hash], fields, err = parseStat(fields); err != nil {
			return nil, fmt.Errorf("reading what %s changed in %s: %w", hash, dir, err)
		}
	}
	return files, nil
}

// parseStat reads files from --numstat -z output, up to the end or the next commit,
// and returns what's left. Each file is "added\tdeleted\tpath\0", or
// "added\tdeleted\t\0old\0new\0" for a rename. Binary files have "-" for both
// counts.
func parseStat(fields []string) ([]engine.FileStat, []string, error) {
	var stats []engine.FileStat
	for len(fields) > 0 && !strings.HasPrefix(fields[0], commitMark) {
		parts := strings.SplitN(fields[0], "\t", 3)
		if len(parts) != 3 {
			return nil, nil, fmt.Errorf("unexpected line %q", fields[0])
		}
		fields = fields[1:]
		fs := engine.FileStat{Path: parts[2]}
		if fs.Path == "" {
			// A rename: the old and new paths follow. Keep the new one.
			if len(fields) < 2 {
				return nil, nil, errors.New("truncated rename")
			}
			fs.Path = fields[1]
			fields = fields[2:]
		}
		if parts[0] == "-" && parts[1] == "-" {
			fs.Binary = true
		} else {
			var err error
			if fs.Added, err = strconv.Atoi(parts[0]); err != nil {
				return nil, nil, fmt.Errorf("the count for %s: %w", fs.Path, err)
			}
			if fs.Deleted, err = strconv.Atoi(parts[1]); err != nil {
				return nil, nil, fmt.Errorf("the count for %s: %w", fs.Path, err)
			}
		}
		stats = append(stats, fs)
	}
	return stats, fields, nil
}

// emptyTree is the hash of the empty tree in this repository's object format, so
// the first commit's stat can be taken against nothing.
func emptyTree(ctx context.Context, dir string) (string, error) {
	cmd := gitCommand(ctx, dir, "hash-object", "-t", "tree", "--stdin")
	cmd.Stdin = strings.NewReader("")
	out, err := run(cmd)
	if err != nil {
		return "", fmt.Errorf("hashing the empty tree in %s: %w", dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// waitDelay is how long git's own children, like a fetch in a partial clone, get to
// let go of its output once git is done or cancelled. Without it they could hold up
// a popup or a git hook for as long as they liked.
const waitDelay = time.Second

func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return run(gitCommand(ctx, dir, args...))
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	base := []string{
		"-C", dir,
		"-c", "core.quotepath=off",
		"-c", "core.fsmonitor=false",
		"-c", "color.ui=never",
		"--no-pager",
	}
	if len(args) > 0 && (args[0] == "log" || args[0] == "diff") {
		args = append([]string{args[0], "--no-color"}, args[1:]...)
	}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = append(Env(os.Environ()), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = waitDelay
	return cmd
}

// repoLocation are the variables that tell git which repository to use. They beat
// -C, and git sets them for hooks, so one left over from a hook would point every
// command here at the wrong repository.
var repoLocation = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_COMMON_DIR":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_NAMESPACE":                    true,
	"GIT_PREFIX":                       true,
}

// Env returns environ without the variables that would send git to a repository
// other than the one named with -C.
func Env(environ []string) []string {
	clean := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !repoLocation[name] {
			clean = append(clean, kv)
		}
	}
	return clean
}

// run returns stdout. On failure the error carries git's own message, which is
// about refs and paths, never file contents.
func run(cmd *exec.Cmd) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

func splitNUL(out []byte) []string {
	s := strings.TrimSuffix(string(out), "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

func short(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}
