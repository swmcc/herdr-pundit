package gitlog

import (
	"regexp"
	"slices"
	"strings"
)

// gitSquash is the heading git merge --squash puts over its list of commits.
const gitSquash = "Squashed commit of the following:"

var (
	// prTitle is a subject GitHub made by squashing a pull request: it ends in
	// the pull request's number.
	prTitle = regexp.MustCompile(`\(#[0-9]+\)$`)
	// gitCommit starts each commit in git's list.
	gitCommit = regexp.MustCompile(`^commit [0-9a-f]{40,64}$`)
	// mergeSubject is a merge in GitHub's list, in the words git and GitHub use.
	// The commits it brought in are there in their own right. It wants the quote or
	// the number too, so "Merge branch handling into the parser" is still work.
	mergeSubject = regexp.MustCompile(`^Merge ((remote-tracking )?branch(es)? '|tag '|commit '|pull request #[0-9])`)
)

// squashed returns the subjects of the commits a squash was made from, oldest
// first, or nil if its body doesn't list them.
//
// A body can hold anything, and the pundit only sees subjects. So a body is only
// read as a list if it's in one of the two formats a tool writes, GitHub's or
// git's, and only the subjects are taken out of it. Anything else is prose, and
// the squash keeps its own subject. See docs/adr/0016-unpack-merges-and-squashes.md.
func squashed(subject, body string) []string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	if subject == gitSquash {
		return gitList(lines)
	}
	if i := slices.Index(lines, gitSquash); i >= 0 {
		return gitList(lines[i+1:])
	}
	if prTitle.MatchString(subject) {
		return githubList(lines)
	}
	return nil
}

// gitList reads git log's format, newest first: a commit line, headers, a blank
// line and the message indented by four spaces. The subject is the message's
// first paragraph, as it is for %s.
func gitList(lines []string) []string {
	var subjects []string
	for i := 0; i < len(lines); i++ {
		if !gitCommit.MatchString(lines[i]) {
			continue
		}
		merge := false
		for i++; i < len(lines) && lines[i] != ""; i++ {
			merge = merge || strings.HasPrefix(lines[i], "Merge: ")
		}
		var words []string
		for i++; i < len(lines) && strings.HasPrefix(lines[i], "    ") && strings.TrimSpace(lines[i]) != ""; i++ {
			words = append(words, strings.TrimSpace(lines[i]))
		}
		// An empty message goes straight on to the next commit line, so give back
		// the line that ended this one.
		i--
		if len(words) > 0 && !merge {
			subjects = append(subjects, strings.Join(words, " "))
		}
	}
	slices.Reverse(subjects)
	return subjects
}

// githubList reads the list GitHub writes for a pull request with more than one
// commit, oldest first: each subject on a line of its own after "* ", with a
// blank line either side and the commit's body below it. The list has to come
// first in the body and have at least two commits, because GitHub doesn't write
// one for a single commit. A person can still write bullets just like it, and
// those are taken for subjects.
func githubList(lines []string) []string {
	blank := func(i int) bool { return i < 0 || i >= len(lines) || strings.TrimSpace(lines[i]) == "" }
	first := 0
	for first < len(lines) && blank(first) {
		first++
	}
	listed := 0
	var subjects []string
	for i := first; i < len(lines); i++ {
		s, ok := strings.CutPrefix(lines[i], "* ")
		ok = ok && blank(i-1) && blank(i+1) && strings.TrimSpace(s) != ""
		if i == first && !ok {
			return nil
		}
		if !ok {
			continue
		}
		listed++
		if !mergeSubject.MatchString(s) {
			subjects = append(subjects, strings.TrimSpace(s))
		}
	}
	if listed < 2 {
		return nil
	}
	return subjects
}
