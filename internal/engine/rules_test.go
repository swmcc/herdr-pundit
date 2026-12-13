package engine

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

var (
	thoughts  = Limits{Max: 140, Count: CodePoints}
	bluesky   = Limits{Max: 300, Count: Graphemes}
	markdown  = Limits{}
	sport     = Pundit{Name: "sport", Icon: "🎙️"}
	noIcon    = Pundit{Name: "plain"}
	developer = Pundit{Name: "dev", Icon: "🧑‍💻"}
)

func TestLength(t *testing.T) {
	tests := []struct {
		name       string
		in         string
		codePoints int
		graphemes  int
	}{
		{"plain ASCII is the same either way", "hello", 5, 5},
		{"a ZWJ emoji is three code points and one grapheme", "🧑‍💻", 3, 1},
		{"a family is seven code points and one grapheme", "👨‍👩‍👧‍👦", 7, 1},
		{"a flag is two regional indicators and one grapheme", "🇬🇧", 2, 1},
		{"a keycap is three code points and one grapheme", "1️⃣", 3, 1},
		{"a skin tone is two code points and one grapheme", "✍🏽", 2, 1},
		{"Scotland's flag is seven code points and one grapheme", "🏴󠁧󠁢󠁳󠁣󠁴󠁿", 7, 1},
		{"a decomposed accent is two code points and one grapheme", "e\u0301", 2, 1},
		{"the empty string is nothing", "", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Length(tt.in, CodePoints); got != tt.codePoints {
				t.Errorf("code points = %d, want %d", got, tt.codePoints)
			}
			if got := Length(tt.in, Graphemes); got != tt.graphemes {
				t.Errorf("graphemes = %d, want %d", got, tt.graphemes)
			}
		})
	}
}

func TestStrictest(t *testing.T) {
	tests := []struct {
		name   string
		limits []Limits
		want   Limits
		wantOK bool
	}{
		{"no outlets means no limit", nil, Limits{}, false},
		{"only unlimited outlets means no limit", []Limits{markdown}, Limits{}, false},
		{"the smaller limit wins across countings", []Limits{bluesky, thoughts, markdown}, thoughts, true},
		{"a smaller grapheme limit beats a code point one", []Limits{thoughts, {Max: 100, Count: Graphemes}}, Limits{Max: 100, Count: Graphemes}, true},
		{"on a tie code points win because they're stricter", []Limits{{Max: 140, Count: Graphemes}, thoughts}, thoughts, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Strictest(tt.limits)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Strictest = %v, %v; want %v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestCountEmojis(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{"plain text has none", "Nothing to see here, 1 # *", 0},
		{"a simple emoji is one", "goal ⚽", 1},
		{"a ZWJ sequence is one", "🧑‍💻", 1},
		{"a family is one", "👨‍👩‍👧‍👦", 1},
		{"a flag is one", "🇬🇧", 1},
		{"a subdivision flag is one", "🏴󠁧󠁢󠁳󠁣󠁴󠁿", 1},
		{"a keycap is one", "1️⃣", 1},
		{"a skin tone is one", "✍🏽", 1},
		{"a text symbol without a selector isn't one", "☺ ™ © ↔", 0},
		{"a text symbol with VS16 is one", "☺️", 1},
		{"the icon with and without its selector are both one", "🎙️🎙", 2},
		{"a digit with VS16 but no keycap isn't one", "1️", 0},
		{"angle brackets are wide but not emojis", "〈x〉", 0},
		{"three in a row are three", "🔥🔥🔥", 3},
		{"two flags side by side are two", "🇬🇧🇮🇪", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CountEmojis(tt.in); got != tt.want {
				t.Errorf("CountEmojis(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

func TestHashtagsAndMentions(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		tags     []string
		mentions []string
	}{
		{"plain text has neither", "Back of the net", nil, nil},
		{"a hashtag is found", "what a goal #COYGIG", []string{"#COYGIG"}, nil},
		{"a hashtag at the start is found", "#drift again", []string{"#drift"}, nil},
		{"a hashtag after punctuation is found", "(#drift)", []string{"#drift"}, nil},
		{"a fullwidth hashtag is found", "＃drift", []string{"＃drift"}, nil},
		{"a number isn't a hashtag", "they're #1 again", nil, nil},
		{"C# isn't a hashtag", "rewritten in C#", nil, nil},
		{"a keycap isn't a hashtag", "#️⃣ done", nil, nil},
		{"an HTML entity isn't a hashtag", "&#x27;", nil, nil},
		{"a mention is found", "nice one @swmcc", nil, []string{"@swmcc"}},
		{"a mention in brackets is found", "(@swmcc)", nil, []string{"@swmcc"}},
		{"a fullwidth mention is found", "＠swmcc", nil, []string{"＠swmcc"}},
		{"an email address isn't a mention", "mail me@swm.cc", nil, nil},
		{"an email with a dotted name isn't a mention", "first.last@swm.cc", nil, nil},
		{"a bare @ isn't a mention", "meet @ noon", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Hashtags(tt.in); !equal(got, tt.tags) {
				t.Errorf("Hashtags(%q) = %q, want %q", tt.in, got, tt.tags)
			}
			if got := Mentions(tt.in); !equal(got, tt.mentions) {
				t.Errorf("Mentions(%q) = %q, want %q", tt.in, got, tt.mentions)
			}
		})
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCheckReplyNormalises(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		pundit Pundit
		want   string
	}{
		{"the icon is added", "Back of the net", sport, "🎙️ Back of the net"},
		{"whitespace is trimmed", "  \n Back of the net \t ", sport, "🎙️ Back of the net"},
		{"newlines become spaces", "Back of\n\nthe net", sport, "🎙️ Back of the net"},
		{"a tab becomes a space", "Back of\tthe net", sport, "🎙️ Back of the net"},
		{"double spaces are left alone", "Back  of the net", sport, "🎙️ Back  of the net"},
		{"an icon already there isn't doubled", "🎙️ Back of the net", sport, "🎙️ Back of the net"},
		{"an icon without its selector isn't doubled", "🎙 Back of the net", sport, "🎙️ Back of the net"},
		{"an icon with no space after isn't doubled", "🎙️Back of the net", sport, "🎙️ Back of the net"},
		{"a ZWJ icon isn't doubled", "🧑‍💻 Shipped it", developer, "🧑‍💻 Shipped it"},
		{"double quotes are stripped", `"Back of the net"`, sport, "🎙️ Back of the net"},
		{"single quotes are stripped", "'Back of the net'", sport, "🎙️ Back of the net"},
		{"curly quotes are stripped", "“Back of the net”", sport, "🎙️ Back of the net"},
		{"curly single quotes are stripped", "‘Back of the net’", sport, "🎙️ Back of the net"},
		{"guillemets are stripped", "«Back of the net»", sport, "🎙️ Back of the net"},
		{"only one layer of quotes is stripped", `"'Back of the net'"`, sport, "🎙️ 'Back of the net'"},
		{"quotes around the icon are stripped", `"🎙️ Back of the net"`, sport, "🎙️ Back of the net"},
		{"quotes after the icon are stripped", `🎙️ "Back of the net"`, sport, "🎙️ Back of the net"},
		{"apostrophes inside single quotes are fine", "'It's grand'", sport, "🎙️ It's grand"},
		{"two quoted phrases keep their quotes", `"Yes" he said, "no"`, sport, `🎙️ "Yes" he said, "no"`},
		{"unmatched quotes are left alone", `"Back of the net'`, sport, `🎙️ "Back of the net'`},
		{"a lone quote is left alone", `"`, sport, `🎙️ "`},
		{"a pundit with no icon gets no prefix", "Back of the net", noIcon, "Back of the net"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := CheckReply(tt.in, tt.pundit, nil)
			if got != tt.want {
				t.Errorf("CheckReply(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCheckReplyValidates(t *testing.T) {
	long := strings.Repeat("a", 138)
	tests := []struct {
		name   string
		in     string
		limits []Limits
		rules  []string
	}{
		{"a good reply breaks nothing", "Back of the net ⚽🔥", []Limits{thoughts, bluesky}, nil},
		{"an empty reply is empty", "   ", nil, []string{RuleEmpty}},
		{"a reply that's only the icon is empty", "🎙️", nil, []string{RuleEmpty}},
		{"a reply that's only quotes is empty", `""`, nil, []string{RuleEmpty}},
		{"quotes inside quotes are still empty", `"''"`, nil, []string{RuleEmpty}},
		{"punctuation on its own is empty", "?! ...", nil, []string{RuleEmpty}},
		{"an emoji on its own says something", "🔥", nil, nil},
		{"the icon counts towards the length", long, []Limits{thoughts}, []string{RuleLength}},
		{"exactly at the limit fits", long[:137], []Limits{thoughts}, nil},
		{"an emoji counts as three code points on Thoughts", long[:135] + "🧑‍💻", []Limits{thoughts}, []string{RuleLength}},
		{"the same emoji fits Bluesky's graphemes", long[:135] + "🧑‍💻", []Limits{{Max: 140, Count: Graphemes}}, nil},
		{"a reply over two outlets is told about each", strings.Repeat("🇬🇧", 120), []Limits{thoughts, {Max: 100, Count: Graphemes}}, []string{RuleLength, RuleLength, RuleEmojis}},
		{"identical outlets are only reported once", long, []Limits{thoughts, thoughts}, []string{RuleLength}},
		{"unlimited outlets never complain", strings.Repeat("a", 10000), []Limits{markdown}, nil},
		{"two emojis are fine", "🧑‍💻 and 🇬🇧", nil, nil},
		{"three emojis are too many", "🧑‍💻 👨‍👩‍👧‍👦 🏴󠁧󠁢󠁳󠁣󠁴󠁿", nil, []string{RuleEmojis}},
		{"keycaps and skin tones count", "1️⃣ ✍🏽 ⚽", nil, []string{RuleEmojis}},
		{"the icon doesn't count as an emoji", "🎙️ ⚽🔥", nil, nil},
		{"the icon in the text does count", "⚽🔥🎙", nil, []string{RuleEmojis}},
		{"a hashtag is refused", "great #goal", nil, []string{RuleHashtag}},
		{"a mention is refused", "ask @swmcc", nil, []string{RuleMention}},
		{"an email address is fine", "mail me@swm.cc", nil, nil},
		{"an ANSI escape is refused", "\x1b[31mred\x1b[0m", nil, []string{RulePlainText}},
		{"a NUL is refused", "a\x00b", nil, []string{RulePlainText}},
		{"a bidi override is refused", "abc\u202Edef", nil, []string{RulePlainText}},
		{"a bidi isolate is refused", "abc\u2066def", nil, []string{RulePlainText}},
		{"a zero width space is refused", "ab\u200Bc", nil, []string{RulePlainText}},
		{"a zero width joiner between letters is refused", "a\u200Db", nil, []string{RulePlainText}},
		{"a trailing joiner on an emoji is refused", "🧑‍ yes", nil, []string{RulePlainText}},
		{"a stray variation selector is refused", "a️", nil, []string{RulePlainText}},
		{"a tag character outside a flag is refused", "a\U000E0067", nil, []string{RulePlainText}},
		{"a byte order mark is refused", "\uFEFFhello", nil, []string{RulePlainText}},
		{"a Hangul filler is refused", "a\u3164b", nil, []string{RulePlainText}},
		{"private use is refused", "a\uE000b", nil, []string{RulePlainText}},
		{"invalid UTF-8 is refused", "a\xffb", nil, []string{RulePlainText}},
		{"accents are plain text", "Café, naïve, é ", nil, nil},
		{"every broken rule is reported", "#a @b 🔥🔥🔥\x07", nil, []string{RuleEmojis, RuleHashtag, RuleMention, RulePlainText}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, vs := CheckReply(tt.in, sport, tt.limits)
			var rules []string
			for _, v := range vs {
				rules = append(rules, v.Rule)
				if v.Detail == "" || v.Error() != v.Detail || v.String() != v.Detail {
					t.Errorf("violation %q has no instruction", v.Rule)
				}
			}
			if !equal(rules, tt.rules) {
				t.Errorf("CheckReply(%q) = %q broke %q, want %q (%s)", tt.in, got, rules, tt.rules, Explain(vs))
			}
		})
	}
}

// voice is the sport persona as it was when a local model copied its example
// line into a reply about something else entirely. See issue #49.
const voice = `Drift is the story of the match. "They've brought on a build pipeline! In the
85th minute! Nobody asked for a build pipeline!" Say what the brief was.`

func TestCopied(t *testing.T) {
	tests := []struct {
		name  string
		reply string
		want  string
	}{
		{"the lifted line is caught", "🎙️ They've brought on a build pipeline! In the 25th minute! Nobody asked for a build pipeline!", "They've brought on a build pipeline In the"},
		{"punctuation and case don't hide it", "THEY'VE BROUGHT ON A BUILD, pipeline.", "THEY'VE BROUGHT ON A BUILD pipeline"},
		{"curly apostrophes don't hide it", "They’ve brought on a build pipeline", "They’ve brought on a build pipeline"},
		{"the whole run is reported", "and then nobody asked for a build pipeline in the 85th minute", "nobody asked for a build pipeline"},
		{"four words in a row is a phrase, not a copy", "Say what the brief wants and get on with it", ""},
		{"the same words in another order are fine", "a build pipeline nobody asked for", ""},
		{"a reply in its own words is fine", "Three commits on the score line and the brief still stands. Lovely stuff.", ""},
		{"an empty reply copies nothing", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Copied(tt.reply, voice); got != tt.want {
				t.Errorf("Copied(%q) = %q, want %q", tt.reply, got, tt.want)
			}
		})
	}
}

func TestCheckReplyRefusesACopiedLine(t *testing.T) {
	p := Pundit{Name: "sport", Icon: "🎙️", Prompt: voice}
	_, vs := CheckReply("🎙️ They've brought on a build pipeline! In the 25th minute!", p, []Limits{thoughts})
	if len(vs) != 1 || vs[0].Rule != RuleCopied {
		t.Fatalf("got %q, want one %q violation", Explain(vs), RuleCopied)
	}
	if !strings.Contains(vs[0].Detail, "brought on a build pipeline") || !strings.Contains(vs[0].Detail, "own words") {
		t.Errorf("the instruction doesn't say what was copied or what to do: %q", vs[0].Detail)
	}
	if _, vs := CheckReply("🎙️ The score line's moved on and nothing else has. Lovely.", p, []Limits{thoughts}); len(vs) != 0 {
		t.Errorf("a reply in its own words was refused: %s", Explain(vs))
	}
}

func TestCheckReplyNeverTruncates(t *testing.T) {
	in := strings.Repeat("the punchline is at the end ", 20) + "PUNCHLINE"
	got, vs := CheckReply(in, sport, []Limits{thoughts})
	if !strings.HasSuffix(got, "PUNCHLINE") {
		t.Errorf("the reply was cut: %q", got)
	}
	if len(vs) == 0 {
		t.Error("an overlong reply passed")
	}
}

func TestViolationReadsAsAnInstruction(t *testing.T) {
	_, vs := CheckReply(strings.Repeat("a", 150), sport, []Limits{{Max: 140, Count: Graphemes}})
	want := "The reply is 152 characters and the limit is 140. Cut at least 12 characters, so aim for 112 or fewer."
	if len(vs) != 1 || vs[0].Error() != want {
		t.Errorf("got %q, want %q", Explain(vs), want)
	}
}

// fuzzIcons are real icons, including the awkward ones.
var fuzzIcons = []string{"🎙️", "🎙", "🧑‍💻", "🏴󠁧󠁢󠁳󠁣󠁴󠁿", "⚽", ""}

// fuzzLimits are the limits a thread can have, drawn from by a bitmask.
var fuzzLimits = []Limits{thoughts, bluesky, markdown}

// FuzzReplyRules checks that whatever a model returns, a reply CheckReply passes
// is one every outlet can post. See docs/adr/0009-reply-rules-in-code.md.
func FuzzReplyRules(f *testing.F) {
	seeds := []string{
		"Back of the net ⚽🔥",
		"🧑‍💻 👨‍👩‍👧‍👦 🏴󠁧󠁢󠁳󠁣󠁴󠁿",
		"1️⃣ 🇬🇧 ✍🏽",
		`"Back of the net"`,
		"“Back of the net”",
		"'It's grand'",
		"«🎙️ quoted icon»",
		"🎙 no selector",
		"🎙️🎙️ twice",
		"#hashtag @mention me@swm.cc",
		"\x1b[31mred\x1b[0m",
		"abc\u202Edef",
		"a\u200Db",
		strings.Repeat("🧑‍💻", 50),
		strings.Repeat("a", 139),
		"\n\n\t",
		"They've brought on a build pipeline! In the 85th minute!",
		"They’ve BROUGHT on a build, pipeline",
	}
	for _, s := range seeds {
		for i := range fuzzIcons {
			f.Add(s, uint8(i), uint8(7))
		}
	}
	f.Fuzz(func(t *testing.T, text string, iconPick, limitMask uint8) {
		icon := fuzzIcons[int(iconPick)%len(fuzzIcons)]
		var limits []Limits
		for i, l := range fuzzLimits {
			if limitMask&(1<<i) != 0 {
				limits = append(limits, l)
			}
		}
		reply, vs := CheckReply(text, Pundit{Icon: icon, Prompt: voice}, limits)
		if len(vs) > 0 {
			for _, v := range vs {
				if v.Detail == "" {
					t.Fatalf("violation %q has no instruction", v.Rule)
				}
			}
			return
		}

		for _, l := range limits {
			if l.Unlimited() {
				continue
			}
			n := utf8.RuneCountInString(reply)
			if l.Count == Graphemes {
				n = uniseg.GraphemeClusterCount(reply)
			}
			if n > l.Max {
				t.Fatalf("%q is %d long, over %v", reply, n, l)
			}
		}
		if icon != "" && !strings.HasPrefix(reply, icon+" ") {
			t.Fatalf("%q doesn't start with %q", reply, icon)
		}
		emojis := CountEmojis(reply)
		if icon != "" && isEmoji(icon) {
			emojis--
		}
		if emojis > MaxEmojis {
			t.Fatalf("%q has %d emojis besides the icon", reply, emojis)
		}
		if strings.TrimSpace(strings.TrimPrefix(reply, icon)) == "" {
			t.Fatalf("%q is empty", reply)
		}
		if len(Hashtags(reply)) > 0 || len(Mentions(reply)) > 0 {
			t.Fatalf("%q has a hashtag or mention", reply)
		}
		if !utf8.ValidString(reply) {
			t.Fatalf("%q isn't valid UTF-8", reply)
		}
		if run := Copied(reply, voice); run != "" {
			t.Fatalf("%q copies %q from the voice notes", reply, run)
		}
		for _, r := range reply {
			if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == 0x200B || r == 0xFEFF {
				t.Fatalf("%q has U+%04X in it", reply, r)
			}
		}
		// A passed reply passes again: the app may check a draft twice.
		if again, vs := CheckReply(reply, Pundit{Icon: icon}, limits); len(vs) > 0 {
			t.Fatalf("%q passed but %q didn't: %s", reply, again, Explain(vs))
		}
	})
}
