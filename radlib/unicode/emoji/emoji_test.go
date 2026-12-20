package emoji

import (
	"bufio"
	"compress/gzip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// emojiTestLine is one data line of emoji-test.txt.
type emojiTestLine struct {
	seq, status, version, name string
	group, subgroup            string
}

func emojiOpenTestdata(t testing.TB, name string) *bufio.Scanner {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	return bufio.NewScanner(zr)
}

func emojiParseCodePoints(t testing.TB, s string) string {
	t.Helper()
	var b strings.Builder
	for _, h := range strings.Fields(s) {
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteRune(rune(v))
	}
	return b.String()
}

// emojiTestFile reads testdata/emoji-test.txt.gz, Unicode's emoji-test.txt
// for UnicodeVersion, and its status counts.
func emojiTestFile(t testing.TB) ([]emojiTestLine, map[string]int) {
	sc := emojiOpenTestdata(t, "emoji-test.txt.gz")
	var out []emojiTestLine
	counts := map[string]int{}
	var group, subgroup string
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "# Version: "); ok && !strings.HasPrefix(UnicodeVersion, v+".") {
			t.Fatalf("testdata is emoji %s, tables are %s", v, UnicodeVersion)
		}
		if g, ok := strings.CutPrefix(line, "# group: "); ok {
			group = g
			continue
		}
		if s, ok := strings.CutPrefix(line, "# subgroup: "); ok {
			subgroup = s
			continue
		}
		if c, ok := strings.CutPrefix(line, "# "); ok {
			if k, v, ok := strings.Cut(c, " : "); ok {
				n, err := strconv.Atoi(v)
				if err == nil {
					counts[k] = n
				}
			}
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		cps, rest, _ := strings.Cut(line, ";")
		status, comment, _ := strings.Cut(rest, "#")
		fs := strings.SplitN(strings.TrimSpace(comment), " ", 3)
		out = append(out, emojiTestLine{
			seq: emojiParseCodePoints(t, cps), status: strings.TrimSpace(status),
			version: strings.TrimPrefix(fs[1], "E"), name: fs[2], group: group, subgroup: subgroup,
		})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out, counts
}

func TestEmojiAgainstEmojiTest(t *testing.T) {
	lines, counts := emojiTestFile(t)
	got := map[string]int{}
	var want []string
	for _, l := range lines {
		got[l.status]++
		e := Lookup(l.seq)
		if e == nil {
			t.Errorf("Lookup(%q) (%s, %s) = nil", l.seq, l.name, l.status)
			continue
		}
		if !IsPossible(l.seq) {
			t.Errorf("IsPossible(%q) (%s) = false", l.seq, l.name)
		}
		if l.status == "fully-qualified" || l.status == "component" {
			want = append(want, l.seq)
			if e.String() != l.seq || e.Name() != l.name || e.Version() != l.version ||
				e.Group().Name() != l.group || e.Subgroup().Name() != l.subgroup {
				t.Errorf("Lookup(%q) = %q %q %q %q/%q, want %q %q %q %q/%q", l.seq,
					e, e.Name(), e.Version(), e.Group().Name(), e.Subgroup().Name(),
					l.seq, l.name, l.version, l.group, l.subgroup)
			}
		} else if strings.ReplaceAll(e.String(), "\uFE0F", "") != strings.ReplaceAll(l.seq, "\uFE0F", "") {
			t.Errorf("Lookup(%q) = %q, not its fully-qualified form", l.seq, e)
		}
	}
	for k, n := range counts {
		if got[k] != n {
			t.Errorf("%s: %d lines, file says %d", k, got[k], n)
		}
	}
	if len(counts) != 4 {
		t.Errorf("status counts %v", counts)
	}
	var all []string
	for i, e := range All() {
		all = append(all, e.String())
		if e.Index() != i {
			t.Fatalf("All()[%d].Index() = %d", i, e.Index())
		}
	}
	if !slices.Equal(all, want) {
		t.Errorf("All() has %d emoji, emoji-test.txt %d, or the order differs", len(all), len(want))
	}
	// Groups and subgroups list every base exactly once, in order.
	var bases []*Emoji
	for _, g := range Groups() {
		for _, s := range g.Subgroups() {
			if s.Group() != g {
				t.Errorf("subgroup %s: wrong group", s.Name())
			}
			bases = append(bases, s.Emoji()...)
		}
	}
	var wantBases []*Emoji
	for _, e := range All() {
		if e.Base() == e {
			wantBases = append(wantBases, e)
		}
	}
	if !slices.Equal(bases, wantBases) {
		t.Errorf("groups list %d bases, want %d", len(bases), len(wantBases))
	}
	for _, s := range []string{"", "a", "😀😀", "\uFE0F", "😀\u200d"} {
		if Lookup(s) != nil {
			t.Errorf("Lookup(%q) != nil", s)
		}
	}
}

func TestEmojiVariants(t *testing.T) {
	nv := 0
	for _, e := range All() {
		b := e.Base()
		if b == e {
			if e.Tones() != nil {
				t.Errorf("%s: base with tones", e.Name())
			}
			for _, v := range e.Variants() {
				if v.Base() != e {
					t.Errorf("%s: variant %s has another base", e.Name(), v.Name())
				}
			}
			continue
		}
		nv++
		if !strings.HasPrefix(e.Name(), strings.SplitN(b.Name(), ":", 2)[0]) || len(e.Tones()) == 0 {
			t.Errorf("variant %s (%v) of %s", e.Name(), e.Tones(), b.Name())
		}
		if !slices.Contains(b.Variants(), e) {
			t.Errorf("%s not in its base's variants", e.Name())
		}
		if got := b.WithTone(e.Tones()...); got != e {
			t.Errorf("%s.WithTone(%v) = %s, want %s", b.Name(), e.Tones(), got.Name(), e.Name())
		}
		for _, tone := range e.Tones() {
			if !strings.Contains(e.Name(), tone.String()) {
				t.Errorf("%s: tone %v not in name", e.Name(), tone)
			}
		}
	}
	if nv < 2000 {
		t.Errorf("only %d variants", nv)
	}
	// Every base with variants has all five uniform tones.
	for _, e := range All() {
		if e.Base() != e || e.Variants() == nil {
			continue
		}
		for tone := Light; tone <= Dark; tone++ {
			v := e.WithTone(tone)
			if v == e || slices.ContainsFunc(v.Tones(), func(u Tone) bool { return u != tone }) {
				t.Errorf("%s.WithTone(%v) = %s", e.Name(), tone, v.Name())
			}
		}
	}
}

func TestEmojiWithTone(t *testing.T) {
	for _, c := range []struct {
		base  string
		tones []Tone
		want  string
	}{
		{"👍", []Tone{Medium}, "👍🏽"},
		{"👍🏻", []Tone{Dark}, "👍🏿"},
		{"👍🏻", nil, "👍"},
		{"🤝", []Tone{Dark}, "🤝🏿"},
		{"🤝", []Tone{Dark, Dark}, "🤝🏿"},
		{"🤝", []Tone{Light, Dark}, "🫱🏻‍🫲🏿"},
		{"🧑‍🤝‍🧑", []Tone{Dark}, "🧑🏿‍🤝‍🧑🏿"},
		{"🧑‍🤝‍🧑", []Tone{Light, Dark}, "🧑🏻‍🤝‍🧑🏿"},
		{"💏", []Tone{Medium}, "💏🏽"},
		{"💏", []Tone{Light, Dark}, "🧑🏻‍❤️‍💋‍🧑🏿"},
		{"🧔‍♀️", []Tone{Light}, "🧔🏻‍♀️"},
		{"😀", []Tone{Dark}, "😀"},
		{"👍", []Tone{0}, "👍"},
		{"👍", []Tone{Light, Dark}, "👍"},
	} {
		e := Lookup(c.base)
		if got := e.WithTone(c.tones...); got.String() != c.want {
			t.Errorf("%s.WithTone(%v) = %s, want %s", c.base, c.tones, got, c.want)
		}
	}
	if Lookup("🧔🏻‍♀️").Base().String() != "🧔‍♀️" {
		t.Error("woman with beard: wrong base")
	}
	for tone := Light; tone <= Dark; tone++ {
		if ToneOf(tone.Rune()) != tone || Lookup(string(tone.Rune())).Name() != tone.String() {
			t.Errorf("tone %d", tone)
		}
	}
	if ToneOf('a') != 0 || Tone(0).Rune() != 0 || Tone(9).String() != "" || Tone(9).Rune() != 0 {
		t.Error("zero tone")
	}
}

func TestEmojiProperties(t *testing.T) {
	want := map[rune]uint8{}
	bits := map[string]uint8{
		"Emoji": bitEmoji, "Emoji_Presentation": bitPresentation, "Emoji_Modifier": bitModifier,
		"Emoji_Modifier_Base": bitModifierBase, "Emoji_Component": bitComponent, "Extended_Pictographic": bitPictographic,
	}
	sc := emojiOpenTestdata(t, "emoji-data.txt.gz")
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		rng, prop, ok := strings.Cut(line, ";")
		if !ok {
			continue
		}
		lo, hi, _ := strings.Cut(strings.TrimSpace(rng), "..")
		if hi == "" {
			hi = lo
		}
		l, _ := strconv.ParseUint(lo, 16, 32)
		h, _ := strconv.ParseUint(hi, 16, 32)
		bit := bits[strings.TrimSpace(prop)]
		if bit == 0 {
			t.Fatalf("unknown property in %q", line)
		}
		for r := rune(l); r <= rune(h); r++ {
			want[r] |= bit
		}
	}
	fns := []struct {
		bit uint8
		f   func(rune) bool
	}{
		{bitEmoji, IsEmoji}, {bitPresentation, IsEmojiPresentation}, {bitModifier, IsModifier},
		{bitModifierBase, IsModifierBase}, {bitComponent, IsComponent}, {bitPictographic, IsExtendedPictographic},
	}
	for r := rune(0); r <= utf8.MaxRune+1; r++ {
		for _, f := range fns {
			if f.f(r) != (want[r]&f.bit != 0) {
				t.Fatalf("U+%04X property bit %d: got %v", r, f.bit, f.f(r))
			}
		}
	}
	if !IsEmoji('😀') || !IsEmoji('#') || IsEmoji('a') || IsEmoji(-1) {
		t.Error("spot checks")
	}
}

func TestEmojiIsPossible(t *testing.T) {
	for _, c := range []struct {
		s    string
		want bool
	}{
		{"", false},
		{"a", false},
		{"1", true}, // \p{Emoji}, as UTS #51 says
		{"1\uFE0F\u20E3", true},
		{"1\u20E3", true},
		{"a\u20E3", false},
		{"😀\u20E3", false},
		{"😀\uFE0F\u20E3", true}, // possible, not RGI
		{"😀🏻", true},
		{"😀\u200d", false},
		{"\u200d😀", false},
		{"😀\u200d\u200d😀", false},
		{"🇩🇪", true},
		{"🇩", true}, // a lone RI is \p{Emoji}
		{"🇩\u200d🇩🇪", true},
		{"🇩🇪🇩", false},
		{"🇩🇪\u200d🇩🇪", true},
		{"🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", true},
		{"🏴\U000E0067\U000E0062", false},
		{"🏴\U000E007F", false},
		{"🏴\U000E0067a\U000E007F", false},
		{"\xff", false},
		{"😀\xff", false},
		{strings.Repeat("😀\u200d", 64) + "😀", false},
	} {
		if got := IsPossible(c.s); got != c.want {
			t.Errorf("IsPossible(%+q) = %v, want %v", c.s, got, c.want)
		}
	}
}

func TestEmojiShortcodes(t *testing.T) {
	for code, want := range map[string]string{
		"smile": "😄", ":smile:": "😄", "+1": "👍", "thumbsup": "👍", "-1": "👎",
		"heart": "❤️", "rocket": "🚀", "de": "🇩🇪", "100": "💯",
	} {
		if e := Shortcode(code); e == nil || e.String() != want {
			t.Errorf("Shortcode(%q) = %v, want %s", code, e, want)
		}
	}
	for _, code := range []string{"", ":", "::", "Smile", "nope", ":smile", "smile:"} {
		if e := Shortcode(code); e != nil {
			t.Errorf("Shortcode(%q) = %s", code, e)
		}
	}
	var got []string
	for c, e := range ShortcodesWithPrefix(":thumbs") {
		got = append(got, c+"="+e.String())
	}
	if !slices.Equal(got, []string{"thumbsdown=👎", "thumbsup=👍"}) {
		t.Errorf("ShortcodesWithPrefix(thumbs) = %v", got)
	}
	n := 0
	for range ShortcodesWithPrefix("") {
		n++
		if n == 3 {
			break
		}
	}
	if n != 3 {
		t.Error("early break")
	}
	total := 0
	for _, e := range All() {
		for _, c := range e.Shortcodes() {
			total++
			if Shortcode(c) != e {
				t.Errorf("Shortcode(%q) != %s", c, e.Name())
			}
		}
		if e.Base() != e && e.Shortcodes() != nil {
			t.Errorf("variant %s has shortcodes", e.Name())
		}
	}
	if total < 1800 {
		t.Errorf("%d shortcodes", total)
	}
}

func TestEmojiReplaceShortcodes(t *testing.T) {
	for in, want := range map[string]string{
		"":                  "",
		"no colons":         "no colons",
		":smile:":           "😄",
		"ship it :rocket:!": "ship it 🚀!",
		":+1::-1:":          "👍👎",
		"10:30 :smile:":     "10:30 😄",
		":x:smile:":         "❌smile:",
		":nope:smile:":      ":nope😄",
		":Smile:":           ":Smile:",
		"a:b":               "a:b",
		":::":               ":::",
		":smile":            ":smile",
		"é:smile:é":         "é😄é",
		":" + strings.Repeat("a", 100) + ":smile:": ":" + strings.Repeat("a", 100) + "😄",
	} {
		if got := ReplaceShortcodes(in); got != want {
			t.Errorf("ReplaceShortcodes(%q) = %q, want %q", in, got, want)
		}
	}
}

func FuzzEmojiReplaceShortcodes(f *testing.F) {
	for _, s := range []string{":smile:", ":x:smile:", "a:b:c", ":+1::-1:", "::"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := ReplaceShortcodes(s)
		if !strings.Contains(s, ":") && got != s {
			t.Fatalf("changed text without colons: %q", got)
		}
		if strings.Count(got, ":") > strings.Count(s, ":") {
			t.Fatalf("added colons: %q -> %q", s, got)
		}
	})
}

func FuzzEmojiIsPossible(f *testing.F) {
	for _, s := range []string{"😀", "1\uFE0F\u20E3", "🇩🇪", "🧑🏻\u200d🤝\u200d🧑🏿", "🏴\U000E0067\U000E007F"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if Lookup(s) != nil && !IsPossible(s) {
			t.Fatalf("RGI %q is not possible", s)
		}
	})
}
