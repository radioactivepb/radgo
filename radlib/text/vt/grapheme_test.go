package vt

import (
	"math/rand"
	"strings"
	"testing"

	uw "git.radon.win/radon/radgo/radlib/unicode/width"
)

const (
	zwj    = "\u200d"
	vs15   = "︎"
	vs16   = "️"
	family = "👨" + zwj + "👩" + zwj + "👧"
	flagDE = "🇩🇪"
	thumb  = "👍🏽"
	heart  = "❤" + vs16
	on2027 = "\x1b[?2027h"
)

// row returns the cells of line y up to the last one that holds
// something: each cell's text, "" for the second half of a wide one.
func row(s *Screen, y int) []string {
	var out []string
	for x := 0; x < s.cols; x++ {
		c := s.Cell(x, y)
		switch {
		case c.Width == 0:
			out = append(out, "")
		default:
			out = append(out, s.CellText(c))
		}
	}
	for len(out) > 0 && out[len(out)-1] == " " {
		out = out[:len(out)-1]
	}
	return out
}

func checkRow(t *testing.T, name string, s *Screen, y int, want []string, cursor int) {
	t.Helper()
	got := row(s, y)
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%s: cells %+q, want %+q", name, got, want)
	}
	for x, w := range want {
		c := s.Cell(x, y)
		if next := x+1 < len(want) && want[x+1] == ""; w != "" && (c.Width == 2) != next {
			t.Errorf("%s: cell %d has width %d", name, x, c.Width)
		}
	}
	if x, cy := s.Cursor(); x != cursor || cy != y {
		t.Errorf("%s: cursor at %d,%d, want %d,%d", name, x, cy, cursor, y)
	}
}

// wcswidth is where a program that adds up the width of every character
// expects the cursor to be after printing text at column 0.
func wcswidth(text string) int {
	n := 0
	for _, r := range text {
		n += uw.Rune(r)
	}
	return n
}

// With mode 2027 on, a grapheme cluster is one cell group as wide as the
// cluster.
func TestGraphemeClusterMode(t *testing.T) {
	tests := []struct {
		name, in string
		cells    []string
		cursor   int
	}{
		{"family", family + "x", []string{family, "", "x"}, 3},
		{"flag", flagDE + "x", []string{flagDE, "", "x"}, 3},
		{"two flags and half of one", "🇩🇪🇫🇷🇯", []string{"🇩🇪", "", "🇫🇷", "", "🇯"}, 5},
		{"skin tone", thumb + "x", []string{thumb, "", "x"}, 3},
		{"skin tone on a narrow emoji", "☝🏽x", []string{"☝🏽", "", "x"}, 3},
		{"VS16 widens", heart + "x", []string{heart, "", "x"}, 3},
		{"VS16 means nothing on a letter", "a" + vs16 + "x", []string{"a" + vs16, "x"}, 2},
		{"VS15 narrows", "☔" + vs15 + "x", []string{"☔" + vs15, "x"}, 2},
		{"VS15 means nothing on an ideograph", "世" + vs15 + "x", []string{"世" + vs15, "", "x"}, 3},
		{"keycap", "1" + vs16 + "⃣x", []string{"1" + vs16 + "⃣", "", "x"}, 3},
		{"rainbow flag", "🏳" + vs16 + zwj + "🌈x", []string{"🏳" + vs16 + zwj + "🌈", "", "x"}, 3},
		{"joiner sequence without VS16", "🏳" + zwj + "🌈x", []string{"🏳" + zwj + "🌈", "", "x"}, 3},
		{"couple with skin tones", "👩🏽" + zwj + "❤" + vs16 + zwj + "💋" + zwj + "👨🏿x",
			[]string{"👩🏽" + zwj + "❤" + vs16 + zwj + "💋" + zwj + "👨🏿", "", "x"}, 3},
		{"joiner after a letter joins nothing", "a" + zwj + "👧", []string{"a" + zwj, "👧", ""}, 3},
		{"emoji then emoji", "👨👩", []string{"👨", "", "👩", ""}, 4},
		{"Devanagari conjunct", "क्षa", []string{"क्ष", "a"}, 2},
		{"spacing mark", "काa", []string{"का", "a"}, 2},
		{"prepend", "؀١a", []string{"؀١", "a"}, 2},
		{"Hangul jamo", "한x", []string{"한", "", "x"}, 3},
		{"accents still compose", "éx", []string{"é", "x"}, 2},
		{"a control ends the cluster", "👨" + zwj + "\r\x1b[2C👩", []string{"👨" + zwj, "", "👩", ""}, 4},
		{"colours do not", "👨" + zwj + "\x1b[31m👩", []string{"👨" + zwj + "👩", ""}, 2},
		{"moving the cursor does", "👨" + zwj + "ab\x1b[2D👩", []string{"👨" + zwj, "", "👩", ""}, 4},
		{"erasing does", "👨" + zwj + "\x1b[1K👩", []string{" ", " ", "👩", ""}, 4},
	}
	for _, tt := range tests {
		s, _ := newTest(20, 2)
		feed(s, on2027+tt.in)
		checkRow(t, tt.name, s, 0, tt.cells, tt.cursor)
	}
}

// With mode 2027 off the cursor ends where wcwidth says, whatever the
// clusters are.
func TestGraphemeClusterLegacy(t *testing.T) {
	tests := []struct {
		name, in string
		cells    []string
	}{
		{"family", family, []string{"👨" + zwj, "", "👩" + zwj, "", "👧", ""}},
		{"flag", flagDE, []string{"🇩", "🇪"}},
		{"skin tone", thumb, []string{"👍", "", "🏽", ""}},
		{"VS16", heart + "x", []string{heart, "x"}},
		{"VS15", "☔" + vs15 + "x", []string{"☔" + vs15, "", "x"}},
		{"keycap", "1" + vs16 + "⃣", []string{"1" + vs16 + "⃣"}},
		{"Devanagari conjunct", "क्ष", []string{"क्", "ष"}},
		{"spacing mark", "का", []string{"क", "ा"}},
		{"prepend", "؀١", []string{"؀", "١"}},
	}
	for _, tt := range tests {
		s, _ := newTest(20, 2)
		feed(s, tt.in)
		checkRow(t, tt.name, s, 0, tt.cells, wcswidth(tt.in))
		// Nothing is lost: the cells give the text back.
		if got := strings.Join(row(s, 0), ""); got != tt.in {
			t.Errorf("%s: cells hold %+q", tt.name, got)
		}
	}
}

func TestGraphemeModeReport(t *testing.T) {
	s, replies := newTest(20, 2)
	feed(s, "\x1b[?2027$p")
	feed(s, on2027+"\x1b[?2027$p")
	if !s.Modes().GraphemeCluster {
		t.Error("mode 2027 not set")
	}
	feed(s, "\x1b[?2027l\x1b[?2027$p")
	feed(s, on2027+"\x1bc\x1b[?2027$p") // a full reset turns it off
	if want := "\x1b[?2027;2$y\x1b[?2027;1$y\x1b[?2027;2$y\x1b[?2027;2$y"; string(*replies) != want {
		t.Errorf("replies %q, want %q", *replies, want)
	}
}

// A character that grows to two cells at the right edge moves to the next
// line, like a wide character printed there.
func TestGraphemeWidenAtEdge(t *testing.T) {
	s, _ := newTest(4, 3)
	feed(s, on2027+"abc"+heart+"x")
	checkRow(t, "wrapped", s, 1, []string{heart, "", "x"}, 3)
	if got := row(s, 0); strings.Join(got, "|") != "a|b|c" || !s.Cell(3, 0).Wrapped {
		t.Errorf("first line %+q, wrapped %v", got, s.Cell(3, 0).Wrapped)
	}

	s, _ = newTest(4, 3)
	feed(s, on2027+"\x1b[?7labc"+heart) // no autowrap: it stays where it is
	checkRow(t, "no autowrap", s, 0, []string{"a", "b", "c", heart}, 3)

	s, _ = newTest(4, 3)
	feed(s, "\x1b[?7labcd\u0301") // nor does a mark there go to the cell before
	checkRow(t, "mark without autowrap", s, 0, []string{"a", "b", "c", "d\u0301"}, 3)
	feed(s, "\rab\u0301")
	checkRow(t, "mark before the cursor", s, 0, []string{"a", "b\u0301", "c", "d\u0301"}, 2)

	s, _ = newTest(4, 3)
	feed(s, on2027+"ab"+heart+"x") // exactly fits
	checkRow(t, "fits", s, 1, []string{"x"}, 1)
	if got := row(s, 0); strings.Join(got, "|") != "a|b|"+heart+"|" {
		t.Errorf("first line %+q", got)
	}

	s, _ = newTest(4, 3)
	feed(s, on2027+"ab🇩🇪🇫") // a flag at the edge, then half of one
	if got := row(s, 0); strings.Join(got, "|") != "a|b|🇩🇪|" {
		t.Errorf("flag line %+q", got)
	}
	checkRow(t, "half flag", s, 1, []string{"🇫"}, 1)

	s, _ = newTest(4, 3)
	feed(s, on2027+"abc🇩🇪") // the second indicator arrives at the edge
	checkRow(t, "flag wraps", s, 1, []string{"🇩🇪", ""}, 2)
}

func TestGraphemeWidenOverwritesAndInserts(t *testing.T) {
	s, _ := newTest(8, 1)
	feed(s, on2027+"abcdef\r"+heart)
	checkRow(t, "overwrite", s, 0, []string{heart, "", "c", "d", "e", "f"}, 2)

	s, _ = newTest(8, 1)
	feed(s, on2027+"a世c\r"+heart) // growing over half of a wide character clears it
	checkRow(t, "over wide", s, 0, []string{heart, "", " ", "c"}, 2)

	s, _ = newTest(8, 1)
	feed(s, on2027+"abcd\r\x1b[4h"+heart)
	checkRow(t, "insert", s, 0, []string{heart, "", "a", "b", "c", "d"}, 2)

	s, _ = newTest(8, 1)
	feed(s, on2027+"abcd\r☔"+vs15)
	checkRow(t, "narrow", s, 0, []string{"☔" + vs15, " ", "c", "d"}, 1)

	s, _ = newTest(4, 2)
	feed(s, on2027+"ab☔"+vs15+"x") // narrowing at the edge takes back the pending wrap
	checkRow(t, "narrow at edge", s, 0, []string{"a", "b", "☔" + vs15, "x"}, 3)
}

// Wide characters printed over wide characters, and in insert mode.
func TestWideOverWide(t *testing.T) {
	tests := []struct {
		name, in string
		cells    []string
		cursor   int
	}{
		{"in place", "世x\r界", []string{"界", "", "x"}, 2},
		{"over the second half", "世世\x1b[2G界", []string{" ", "界", ""}, 3},
		{"narrow over the first half", "世\ra", []string{"a"}, 1},
		{"narrow over the second half", "世\ba", []string{" ", "a"}, 2},
		{"insert narrow before wide", "世界\r\x1b[4ha", []string{"a", "世", "", "界", ""}, 1},
		{"insert wide before wide", "世界\r\x1b[4h語", []string{"語", "", "世", "", "界", ""}, 2},
		{"insert inside a wide character", "世界\x1b[2G\x1b[4ha", []string{" ", "a", " ", "界", ""}, 2},
		{"insert pushes half a wide character off", "ab世界\r\x1b[4hx", []string{"x", "a", "b", "世", ""}, 1},
	}
	for _, tt := range tests {
		s, _ := newTest(6, 1)
		feed(s, tt.in)
		checkRow(t, tt.name, s, 0, tt.cells, tt.cursor)
	}
}

// A cluster holds a bounded number of characters; the rest are dropped
// and the cursor stays put.
func TestGraphemeClusterIsBounded(t *testing.T) {
	s, _ := newTest(20, 1)
	feed(s, on2027+"👨"+strings.Repeat(zwj+"👨", 40)+"x")
	if n := len([]rune(s.CellText(s.Cell(0, 0)))); n != maxRunes {
		t.Errorf("cluster of %d characters, want %d", n, maxRunes)
	}
	checkRow(t, "bounded", s, 0, []string{s.CellText(s.Cell(0, 0)), "", "x"}, 3)
}

// REP, resize and the alternate screen must not confuse the cluster state.
func TestGraphemeStateSurvivesScreenChanges(t *testing.T) {
	s, _ := newTest(10, 2)
	feed(s, on2027+"👨"+zwj+"\x1b[?1049h👩")
	checkRow(t, "alternate screen", s, 0, []string{" ", " ", "👩", ""}, 4)
	feed(s, "\x1b[?1049l")
	if got := row(s, 0); strings.Join(got, "|") != "👨"+zwj+"|" {
		t.Errorf("primary screen %+q", got)
	}

	s, _ = newTest(10, 2)
	feed(s, on2027+"a\x1b[3b"+"́")
	checkRow(t, "REP", s, 0, []string{"a", "a", "a", "á"}, 4)
}

func BenchmarkWriteEmoji(b *testing.B) {
	var d []byte
	for len(d) < 1<<20 {
		d = append(d, family+" "+flagDE+" "+thumb+" "+heart+" plain text क्ष\r\n"...)
	}
	b.Run("legacy", func(b *testing.B) { benchWrite(b, d) })
	b.Run("mode2027", func(b *testing.B) { benchWrite(b, append([]byte(on2027), d...)) })
}

// Random emoji, joiners, selectors and cursor movement on a small screen,
// in both modes: nothing may panic, the cursor stays inside, and wide
// characters keep both their halves.
func TestGraphemeStorm(t *testing.T) {
	pieces := []string{
		"👨", "👧", zwj, vs15, vs16, "🇩", "🇪", "🏽", "❤", "☔", "a", "世", "́", "क", "्", "؀", "1", "⃣",
		"\r", "\n", "\b", "\x1b[C", "\x1b[D", "\x1b[A", "\x1b[K", "\x1b[1K", "\x1b[P", "\x1b[@", "\x1b[3b",
		"\x1b[4h", "\x1b[4l", "\x1b[?7h", "\x1b[?7l", "\x1b[?2027h", "\x1b[?2027l", "\x1b[?1049h", "\x1b[?1049l",
	}
	for seed := int64(1); seed <= 40; seed++ {
		r := rand.New(rand.NewSource(seed))
		cols, rows := 1+r.Intn(9), 1+r.Intn(4)
		s, _ := newTest(cols, rows)
		for i := 0; i < 5000; i++ {
			p := pieces[r.Intn(len(pieces))]
			feed(s, p)
			x, y := s.Cursor()
			if x < 0 || x >= cols || y < 0 || y >= rows {
				t.Fatalf("seed %d step %d: cursor %d,%d outside %dx%d", seed, i, x, y, cols, rows)
			}
			for yy := 0; yy < rows; yy++ {
				line := s.Line(yy)
				for xx, c := range line {
					switch {
					case c.Width > 2,
						c.Width == 2 && (xx+1 >= cols || line[xx+1].Width != 0),
						c.Width == 0 && (xx == 0 || line[xx-1].Width != 2):
						t.Fatalf("seed %d step %d after %q: line %d cell %d has width %d: %+q", seed, i, p, yy, xx, c.Width, row(s, yy))
					}
				}
			}
		}
	}
}

// TestGraphemeDefault: [shell] grapheme_width = "unicode" turns mode 2027
// on from the start and after a reset, a program can still turn it off,
// and setting the same default again leaves the program's choice alone.
func TestGraphemeDefault(t *testing.T) {
	s := NewScreen(20, 3, nil)
	if s.Modes().GraphemeCluster {
		t.Fatal("mode 2027 on before any default")
	}
	s.SetGraphemeDefault(true)
	if !s.Modes().GraphemeCluster {
		t.Fatal("SetGraphemeDefault(true) left mode 2027 off")
	}
	s.Write([]byte("\x1b[?2027l"))
	s.SetGraphemeDefault(true) // a config reload with nothing changed
	if s.Modes().GraphemeCluster {
		t.Error("reapplying the default overrode the program's choice")
	}
	s.Write([]byte("\x1bc")) // RIS
	if !s.Modes().GraphemeCluster {
		t.Error("mode 2027 off after RIS with a unicode default")
	}
	s.SetGraphemeDefault(false)
	if s.Modes().GraphemeCluster {
		t.Error("SetGraphemeDefault(false) left mode 2027 on")
	}
	s.Write([]byte("\x1bc"))
	if s.Modes().GraphemeCluster {
		t.Error("mode 2027 on after RIS with a legacy default")
	}
}

// TestGraphemeEmojiLines prints the lines used to compare RadTerm with
// Ghostty and checks where the cursor ends in each mode: in unicode mode
// every emoji sequence takes exactly 2 cells, in legacy mode the cursor
// is where wcswidth puts it.
func TestGraphemeEmojiLines(t *testing.T) {
	for _, c := range []struct {
		text            string
		unicode, legacy int
	}{
		{"😀😃😄😁😆😅😂🤣🥲☺️😊|", 23, 22},
		{"中文字符テスト한국어|", 21, 21},
		{"❤️ ☀️ ✔️ ☺️ ⚠️ ✈️|", 18, 12},
		{"❤ ☀ ✔ ☺ ⚠ ✈|", 12, 12},
		{"👍🏻👍🏽👍🏿👋🏼|", 9, 17},
		{"👨‍👩‍👧‍👦 👩‍💻 🏳️‍🌈 🧑‍🚀 🐻‍❄️|", 15, 27},
		{"🇺🇸🇯🇵🇩🇪🇧🇷🇨🇦|", 11, 11},
		{"1️⃣2️⃣#️⃣*️⃣|", 9, 5},
		{"a😀b中c❤️d👨‍👩‍👧e🇺🇸f|", 17, 20},
		{"☢ ☣ ⚛ ✓ ★ ♥ ⌘ ⏎|", 16, 16},
	} {
		for _, mode := range []struct {
			on   bool
			want int
		}{{true, c.unicode}, {false, c.legacy}} {
			s := NewScreen(40, 3, nil)
			s.SetGraphemeDefault(mode.on)
			s.Write([]byte(c.text + "\r\n"))
			s.Write([]byte(c.text))
			if x, y := s.Cursor(); x != mode.want || y != 1 {
				t.Errorf("%q (2027 %v): cursor at %d,%d, want %d,1", c.text, mode.on, x, y, mode.want)
			}
			if !mode.on && mode.want != wcswidth(c.text) {
				t.Errorf("%q: legacy width %d, wcswidth %d", c.text, mode.want, wcswidth(c.text))
			}
			// The | lands in the column before the cursor, on both rows.
			for y := range 2 {
				if got := s.CellText(s.Cell(mode.want-1, y)); got != "|" {
					t.Errorf("%q (2027 %v) row %d: %q where | should be", c.text, mode.on, y, got)
				}
			}
		}
	}
}

// U+05C8 is a combining mark new in Unicode 18: width 0, Grapheme_Cluster_Break
// Other in the Unicode 17 tables. It must stay with the cell before it.
func TestUnicode18MarkAttaches(t *testing.T) {
	const in = "א׈x"
	for _, mode := range []string{"", on2027} {
		s := NewScreen(20, 3, nil)
		feed(s, mode+in)
		checkRow(t, "mode"+mode, s, 0, []string{"א׈", "x"}, 2)
		if got := s.Text(Pos{0, 0}, Pos{0, 19}); got != in {
			t.Errorf("mode %q: copy %+q, want %+q", mode, got, in)
		}
	}
}

// The right half of a wide character has no text of its own.
func TestCellTextRightHalf(t *testing.T) {
	s := NewScreen(10, 2, nil)
	feed(s, "日")
	for x, want := range []string{"日", "", " "} {
		if got := s.CellText(s.Cell(x, 0)); got != want {
			t.Errorf("cell %d: %q, want %q", x, got, want)
		}
	}
}
