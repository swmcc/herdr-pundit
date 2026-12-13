package engine

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// MaxEmojis is how many emojis a reply can have, not counting the pundit's icon.
const MaxEmojis = 2

// The rules a reply can break. A Violation's Rule is one of these.
const (
	RuleEmpty     = "empty"
	RuleLength    = "length"
	RuleEmojis    = "emojis"
	RuleHashtag   = "hashtag"
	RuleMention   = "mention"
	RulePlainText = "plain-text"
	RuleCopied    = "copied"
)

// CopyRun is how many words in a row a reply may share with the pundit's own
// prompt before it counts as copied. Small models given little to go on lift the
// persona's example lines whole, facts and all, so a reply about a score change
// ends up announcing a build pipeline. Four words in a row can be an ordinary
// phrase. Five is a lifted line.
const CopyRun = 5

// Violation is one reply rule a reply broke. Detail is written as an instruction,
// so the app can hand it straight back to the model on its one retry.
type Violation struct {
	Rule   string
	Detail string
}

// Error returns the instruction for the model.
func (v Violation) Error() string { return v.Detail }

// String returns the instruction for the model.
func (v Violation) String() string { return v.Detail }

// Explain joins violations into one instruction for the model's retry.
func Explain(vs []Violation) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = v.Detail
	}
	return strings.Join(parts, " ")
}

// Length is how long s is when counted the way c says. 🧑‍💻 is three code points
// and one grapheme.
func Length(s string, c Counting) int {
	if c == Graphemes {
		return uniseg.GraphemeClusterCount(s)
	}
	return utf8.RuneCountInString(s)
}

// String describes the limit in plain words, for logs and the prompt.
func (l Limits) String() string {
	if l.Unlimited() {
		return "no limit"
	}
	if l.Count == Graphemes {
		return fmt.Sprintf("%d characters, counting each emoji as one", l.Max)
	}
	return fmt.Sprintf("%d characters, counting each part of an emoji separately", l.Max)
}

// Fits reports whether s fits the limit, counted the limit's way.
func (l Limits) Fits(s string) bool {
	return l.Unlimited() || Length(s, l.Count) <= l.Max
}

// Strictest is the tightest limit across outlets, for telling the model how long
// it can go. ok is false when no outlet has a limit.
//
// Outlets count differently, so this is only a guide for the prompt: a draft must
// still fit every outlet, each counted its own way, and CheckReply checks them
// all. Code points are never fewer than graphemes, so on a tie the code point
// limit wins: a reply that fits it fits the grapheme one too.
func Strictest(limits []Limits) (strictest Limits, ok bool) {
	for _, l := range limits {
		if l.Unlimited() {
			continue
		}
		if !ok || l.Max < strictest.Max || (l.Max == strictest.Max && l.Count == CodePoints) {
			strictest, ok = l, true
		}
	}
	return strictest, ok
}

// distinctLimits drops unlimited and repeated limits, tightest first, so a reply
// over two identical outlets gets told once.
func distinctLimits(limits []Limits) []Limits {
	seen := map[Limits]bool{}
	var out []Limits
	for _, l := range limits {
		if l.Unlimited() || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Max != out[j].Max {
			return out[i].Max < out[j].Max
		}
		return out[i].Count < out[j].Count
	})
	return out
}

// CheckReply tidies what's harmless in a model's reply, then checks it against the
// reply rules. It returns the tidied reply and every rule it breaks. A reply with
// no violations is ready to draft. It never truncates: the punchline is always at
// the end. See docs/adr/0009-reply-rules-in-code.md.
func CheckReply(text string, p Pundit, limits []Limits) (string, []Violation) {
	reply, body := normalise(text, p.Icon)

	var vs []Violation
	if !hasContent(body) {
		vs = append(vs, Violation{RuleEmpty, "The reply is empty. Write a reply."})
		return reply, vs
	}

	for _, l := range distinctLimits(limits) {
		if n := Length(reply, l.Count); n > l.Max {
			// Models are poor at counting, so the target leaves them a margin.
			shorter := fmt.Sprintf("Cut at least %d characters, so aim for %d or fewer.", n-l.Max, l.Max*4/5)
			detail := fmt.Sprintf("The reply is %d characters and the limit is %d. %s", n, l.Max, shorter)
			if l.Count == CodePoints {
				detail = fmt.Sprintf("The reply is %d characters and the limit is %d, counting each part of an emoji separately. %s", n, l.Max, shorter)
			}
			vs = append(vs, Violation{RuleLength, detail})
		}
	}

	if n := CountEmojis(body); n > MaxEmojis {
		vs = append(vs, Violation{RuleEmojis, fmt.Sprintf("The reply has %d emojis and the most is %d. Use fewer emojis.", n, MaxEmojis)})
	}
	if tags := Hashtags(body); len(tags) > 0 {
		vs = append(vs, Violation{RuleHashtag, fmt.Sprintf("The reply has hashtags (%s). Don't use hashtags.", strings.Join(tags, " "))})
	}
	if ms := Mentions(body); len(ms) > 0 {
		vs = append(vs, Violation{RuleMention, fmt.Sprintf("The reply mentions people (%s). Don't use @-mentions.", strings.Join(ms, " "))})
	}
	if bad := unplain(reply); bad != "" {
		vs = append(vs, Violation{RulePlainText, fmt.Sprintf("The reply has %s in it. Write plain text only.", bad)})
	}
	if run := Copied(body, p.Prompt); run != "" {
		vs = append(vs, Violation{RuleCopied, fmt.Sprintf("The reply copies %q from your voice notes. Those are about style only. Write about these commits in your own words, and only mention what's in the brief, the commits or the files.", run)})
	}
	return reply, vs
}

// Copied returns the first run of CopyRun or more words the reply shares with the
// pundit's prompt, or "" if there's none. Words are compared ignoring case and
// punctuation, so "Nobody asked for a build pipeline!" matches however it's
// punctuated. The run is returned as the reply wrote it.
func Copied(reply, prompt string) string {
	rw, pw := words(reply), words(prompt)
	if len(rw) < CopyRun || len(pw) < CopyRun {
		return ""
	}
	whole := " " + joinFolded(pw) + " "
	seen := make(map[string]bool, len(pw))
	for i := 0; i+CopyRun <= len(pw); i++ {
		seen[joinFolded(pw[i:i+CopyRun])] = true
	}
	for i := 0; i+CopyRun <= len(rw); i++ {
		if !seen[joinFolded(rw[i:i+CopyRun])] {
			continue
		}
		// Grow the run while it keeps matching, so the model is told the whole line.
		end := i + CopyRun
		for end < len(rw) && strings.Contains(whole, " "+joinFolded(rw[i:end+1])+" ") {
			end++
		}
		return strings.Join(rw[i:end], " ")
	}
	return ""
}

// words splits s into words: runs of letters, digits and apostrophes. Curly
// apostrophes count, so "They’ve" and "They've" are the same word.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’'
	})
}

// joinFolded joins words lower cased, with curly apostrophes made straight.
func joinFolded(ws []string) string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = strings.ToLower(strings.ReplaceAll(w, "’", "'"))
	}
	return strings.Join(out, " ")
}

// normalise trims the reply, collapses line breaks, strips one layer of wrapping
// quotes and puts the pundit's icon at the front, once. It returns the reply and
// the body: the reply without the icon and its space.
func normalise(text, icon string) (reply, body string) {
	body = collapseBreaks(strings.TrimSpace(text))

	strippedIcon := false
	if rest, ok := cutIcon(body, icon); ok {
		body, strippedIcon = rest, true
	}
	body = strings.TrimSpace(unquote(body))
	if !strippedIcon {
		if rest, ok := cutIcon(body, icon); ok {
			body = rest
		}
	}

	if icon == "" {
		return body, body
	}
	return icon + " " + body, body
}

// hasContent reports whether s says anything: a letter, a number or a symbol
// (emojis are symbols). Quotes, punctuation and spaces on their own say nothing,
// so `"”"` is as empty as "".
func hasContent(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSymbol(r) {
			return true
		}
	}
	return false
}

// collapseBreaks turns any run of whitespace with something other than a plain
// space in it (a newline, a tab, a line separator) into one space.
func collapseBreaks(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !(unicode.IsSpace(r) && (r != utf8.RuneError || size > 1)) {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}
		j, plain := i, true
		for j < len(s) {
			r, size := utf8.DecodeRuneInString(s[j:])
			if !unicode.IsSpace(r) {
				break
			}
			if r != ' ' {
				plain = false
			}
			j += size
		}
		if plain {
			b.WriteString(s[i:j])
		} else {
			b.WriteByte(' ')
		}
		i = j
	}
	return b.String()
}

// cutIcon removes the pundit's icon from the front of s, if it's there, however
// the model wrote its variation selectors (🎙️ or 🎙).
func cutIcon(s, icon string) (string, bool) {
	if icon == "" || s == "" {
		return s, false
	}
	first, rest, _, _ := uniseg.FirstGraphemeClusterInString(s, -1)
	if stripSelectors(first) != stripSelectors(icon) {
		return s, false
	}
	return strings.TrimSpace(rest), true
}

func stripSelectors(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0xFE0E || r == 0xFE0F {
			return -1
		}
		return r
	}, s)
}

// quotePairs are the wrapping quotes a model likes to add.
var quotePairs = []struct{ open, close rune }{
	{'"', '"'},
	{'\'', '\''},
	{'“', '”'},
	{'‘', '’'},
	{'«', '»'},
}

// unquote strips one layer of wrapping quotes, but only when they wrap the whole
// reply: `"Yes" he said, "no"` keeps its quotes.
func unquote(s string) string {
	first, fsize := utf8.DecodeRuneInString(s)
	last, lsize := utf8.DecodeLastRuneInString(s)
	if fsize+lsize > len(s) {
		return s
	}
	inner := s[fsize : len(s)-lsize]
	for _, q := range quotePairs {
		if first != q.open || last != q.close {
			continue
		}
		switch q.open {
		case '"':
			if strings.ContainsRune(inner, '"') {
				return s
			}
		case '\'':
			// Apostrophes are fine inside. A quote opening a word isn't.
			if strings.Contains(inner, " '") {
				return s
			}
		default:
			if strings.ContainsRune(inner, q.open) {
				return s
			}
		}
		return inner
	}
	return s
}

// CountEmojis counts the emojis in s as a reader sees them: 🧑‍💻, 👨‍👩‍👧‍👦, 🇬🇧, 1️⃣
// and ✍🏽 are one each. Text that can be an emoji but isn't shown as one, like
// "1", "#" or ☺ without a variation selector, doesn't count.
func CountEmojis(s string) int {
	n := 0
	state := -1
	for len(s) > 0 {
		var cluster string
		cluster, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		if isEmoji(cluster) {
			n++
		}
	}
	return n
}

// isEmoji reports whether a grapheme cluster shows as an emoji.
func isEmoji(cluster string) bool {
	vs16 := strings.ContainsRune(cluster, 0xFE0F)
	for _, r := range cluster {
		switch {
		case isRegionalIndicator(r), r == 0x20E3, isSkinTone(r):
			return true
		case isPictograph(r):
			// Platforms show nearly all of these as emojis even without U+FE0F
			// (🎙 included), so they always count.
			return true
		case isSymbol(r):
			if vs16 || uniseg.StringWidth(string(r)) == 2 {
				return true
			}
		}
	}
	return false
}

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }
func isSkinTone(r rune) bool          { return r >= 0x1F3FB && r <= 0x1F3FF }
func isTag(r rune) bool               { return r >= 0xE0020 && r <= 0xE007F }
func isKeycapBase(r rune) bool        { return r == '#' || r == '*' || (r >= '0' && r <= '9') }

// isSymbol reports whether r is in the blocks where emojis live. Within them, a
// rune uniseg says is two cells wide is shown as an emoji by default, and any of
// them is shown as one with U+FE0F after it.
func isSymbol(r rune) bool {
	switch {
	case r == 0xA9, r == 0xAE, r == 0x203C, r == 0x2049, r == 0x3030, r == 0x303D, r == 0x3297, r == 0x3299:
		return true
	case r == 0x2329, r == 0x232A: // angle brackets, wide but never emojis
		return false
	case r >= 0x2100 && r <= 0x2BFF:
		return true
	case isPictograph(r):
		return true
	}
	return false
}

// isPictograph reports whether r is in the supplementary blocks where most emojis
// live.
func isPictograph(r rune) bool { return r >= 0x1F000 && r <= 0x1FAFF }

// Hashtags returns the hashtags in s: a # (or ＃) that starts a word, followed by
// a word with at least one letter in it. "C#", "#1" and "#️⃣" aren't hashtags.
func Hashtags(s string) []string {
	return tokens(s, func(r rune) bool { return r == '#' || r == '＃' }, func(prev rune) bool {
		return isWordRune(prev) || prev == '&'
	}, true)
}

// Mentions returns the @-mentions in s: an @ (or ＠) that starts a word, followed
// by a name. Email addresses like me@swm.cc aren't mentions.
func Mentions(s string) []string {
	return tokens(s, func(r rune) bool { return r == '@' || r == '＠' }, func(prev rune) bool {
		return isWordRune(prev) || strings.ContainsRune(".+-%", prev)
	}, false)
}

// tokens finds a sigil that starts a word, followed by word runes. inWord says
// whether the rune before the sigil means it's part of something else, like an
// email address. needLetter requires a letter in the word, as hashtags do.
func tokens(s string, sigil, inWord func(rune) bool, needLetter bool) []string {
	var found []string
	prev := ' '
	for i, r := range s {
		if !sigil(r) || inWord(prev) {
			prev = r
			continue
		}
		prev = r
		rest := s[i+utf8.RuneLen(r):]
		end, letter := 0, false
		for j, w := range rest {
			if !isWordRune(w) && !unicode.Is(unicode.Mn, w) {
				break
			}
			if unicode.IsLetter(w) {
				letter = true
			}
			end = j + utf8.RuneLen(w)
		}
		if end == 0 || (needLetter && !letter) {
			continue
		}
		found = append(found, s[i:i+utf8.RuneLen(r)+end])
	}
	return found
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// invisible are the default ignorable runes that aren't format characters, so
// unicode.Cf doesn't catch them. They're used to hide text.
var invisible = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x034F, Hi: 0x034F, Stride: 1},
		{Lo: 0x115F, Hi: 0x1160, Stride: 1},
		{Lo: 0x17B4, Hi: 0x17B5, Stride: 1},
		{Lo: 0x180B, Hi: 0x180F, Stride: 1},
		{Lo: 0x2800, Hi: 0x2800, Stride: 1},
		{Lo: 0x3164, Hi: 0x3164, Stride: 1},
		{Lo: 0xFE00, Hi: 0xFE0D, Stride: 1},
		{Lo: 0xFFA0, Hi: 0xFFA0, Stride: 1},
		{Lo: 0xFFF0, Hi: 0xFFFF, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0x1BCA0, Hi: 0x1BCA3, Stride: 1},
		{Lo: 0x1D173, Hi: 0x1D17A, Stride: 1},
		{Lo: 0xE0000, Hi: 0xE0FFF, Stride: 1},
	},
}

// unplain describes the first thing in s that isn't plain text, or returns "" if
// it's all plain. Control characters, ANSI escapes, bidi overrides, private use
// and invisible characters aren't plain. Zero width joiners, variation selectors
// and tags are, but only where they build an emoji.
func unplain(s string) string {
	if !utf8.ValidString(s) {
		return "bytes that aren't valid text"
	}
	state := -1
	for len(s) > 0 {
		var cluster string
		cluster, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		if bad := unplainCluster(cluster); bad != "" {
			return bad
		}
	}
	return ""
}

func unplainCluster(cluster string) string {
	runes := []rune(cluster)
	base := runes[0]
	emoji := isEmoji(cluster)
	for i, r := range runes {
		switch {
		case r == 0x1B:
			return "an escape code"
		case r == 0x200D:
			// A joiner must sit between two parts of an emoji.
			if !emoji || i == 0 || i == len(runes)-1 {
				return "a zero width joiner outside an emoji"
			}
		case r == 0xFE0E || r == 0xFE0F:
			if i == 0 || !(isSymbol(base) || isKeycapBase(base)) {
				return "a variation selector outside an emoji"
			}
		case isTag(r):
			// Tags spell out a subdivision flag after 🏴, like 🏴󠁧󠁢󠁳󠁣󠁴󠁿.
			if base != 0x1F3F4 || i == 0 {
				return "an invisible tag character"
			}
		case r == 0x20E3:
			if i == 0 || !(isKeycapBase(base) || isSymbol(base)) {
				return "a stray keycap mark"
			}
		case unicode.Is(unicode.Bidi_Control, r):
			return fmt.Sprintf("a text direction control (U+%04X)", r)
		case unicode.Is(unicode.Cc, r):
			return fmt.Sprintf("a control character (U+%04X)", r)
		case unicode.Is(unicode.Cf, r):
			return fmt.Sprintf("an invisible formatting character (U+%04X)", r)
		case unicode.Is(unicode.Co, r):
			return fmt.Sprintf("a private use character (U+%04X)", r)
		case unicode.Is(invisible, r):
			return fmt.Sprintf("an invisible character (U+%04X)", r)
		}
	}
	return ""
}
