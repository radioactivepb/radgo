package ansi

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

const (
	family  = "\U0001F468\u200D\U0001F469\u200D\U0001F467" // ZWJ sequence
	flagUS  = "\U0001F1FA\U0001F1F8"
	thumbs  = "\U0001F44D\U0001F3FD" // with a skin tone
	red     = "\x1b[31m"
	reset   = "\x1b[0m"
	link    = "\x1b]8;;https://example.com\x1b\\"
	linkBel = "\x1b]8;id=1;https://example.com\a"
)

func TestWidth(t *testing.T) {
	tests := []struct {
		s        string
		runes    int
		clusters int
	}{
		{"", 0, 0},
		{"abc", 3, 3},
		{red + "abc" + reset, 3, 3},
		{"\x1b[38;2;10;20;30mx\x1b[m", 1, 1},
		{link + "site" + linkEnd, 4, 4},
		{linkBel + "site" + "\x1b]8;;\a", 4, 4},
		{"日本", 4, 4},
		{"e\u0301", 1, 1},
		{family, 6, 2},
		{flagUS, 2, 2},
		{thumbs, 4, 2},
		{"\x1b(Bx\x1b7y\x1b8", 2, 2},
		{"\x1bPq#0;1;2\x1b\\z", 1, 1}, // DCS
		{"\x1b[?25lx\x1b[?25h", 1, 1},
		{"a\tb\n", 2, 2},
		// Not sequences: the ESC counts 0, the rest counts.
		{"\x1b]0;t\x1b[1m", 4, 4},
		{"\x1b[31", 3, 3},
		{"\x1b]8;;x", 5, 5},
		{"\x1b", 0, 0},
		{"\x1b\x01z", 1, 1},
	}
	for _, tt := range tests {
		if got := Width(tt.s, Runes); got != tt.runes {
			t.Errorf("Width(%q, Runes) = %d, want %d", tt.s, got, tt.runes)
		}
		if got := Width(tt.s, Clusters); got != tt.clusters {
			t.Errorf("Width(%q, Clusters) = %d, want %d", tt.s, got, tt.clusters)
		}
	}
}

func TestStrip(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", "plain"},
		{red + "a" + reset + "b", "ab"},
		{link + "x" + linkEnd, "x"},
		{"\x1b]0;title\x1b[1mb", "]0;titleb"}, // OSC not ended: text
		{"\x1b[31", "[31"},
	}
	for _, tt := range tests {
		if got := Strip(tt.in); got != tt.want {
			t.Errorf("Strip(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestMaxSequence(t *testing.T) {
	long := "\x1b]0;" + strings.Repeat("a", MaxSequence) + "\a"
	if got, want := Width(long, Runes), MaxSequence+3; got != want {
		t.Errorf("over-long OSC: Width = %d, want %d (counted as text)", got, want)
	}
	ok := "\x1b]0;" + strings.Repeat("a", MaxSequence-6) + "\x1b\\"
	if len(ok) != MaxSequence {
		t.Fatal(len(ok))
	}
	if got := Width(ok, Runes); got != 0 {
		t.Errorf("OSC of MaxSequence bytes: Width = %d, want 0", got)
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		s     string
		cells int
		tail  string
		m     Model
		want  string
	}{
		{"hello", 5, "…", Runes, "hello"},
		{"hello world", 8, "…", Runes, "hello w…"},
		{"hello world", 8, "", Runes, "hello wo"},
		{red + "hello world" + reset, 6, "…", Runes, red + "hello" + reset + "…"},
		{red + "he" + reset + "llo world", 4, ".", Runes, red + "he" + reset + "l."},
		{"ab" + red + "cd", 2, "", Runes, "ab"},
		{link + "hello world" + linkEnd, 5, "…", Runes, link + "hell" + linkEnd + "…"},
		{"日本語", 5, "…", Runes, "日本…"},
		{"日本語", 4, "", Runes, "日本"},
		{"日本語", 3, "", Runes, "日"},
		{"a" + family + "b", 3, "", Clusters, "a" + family},
		{"a" + family + "b", 3, "", Runes, "a"},
		{"a" + flagUS + "b", 2, "", Clusters, "a"},
		{"hello", 0, "…", Runes, ""},
		{"hello", 2, "...", Runes, ".."},
		{"\x1b[1m\x1b[4mabc", 2, "", Runes, "\x1b[1m\x1b[4mab" + reset},
		{"\x1b[51mframed", 3, "", Runes, "\x1b[51mfra" + reset},
		{"\x1b[77mx y", 1, "", Runes, "\x1b[77mx" + reset},
		{"\u263a\u263axyz", 2, "\uFE0F.", Clusters, "\uFE0F."}, // the tail joins the last kept cluster
	}
	for _, tt := range tests {
		got := Truncate(tt.s, tt.cells, tt.tail, tt.m)
		if got != tt.want {
			t.Errorf("Truncate(%q, %d, %q, %d) = %q, want %q", tt.s, tt.cells, tt.tail, tt.m, got, tt.want)
		}
		if w := Width(got, tt.m); w > max(tt.cells, 0) {
			t.Errorf("Truncate(%q, %d): width %d", tt.s, tt.cells, w)
		}
	}
}

func TestWrap(t *testing.T) {
	tests := []struct {
		s     string
		cells int
		m     Model
		want  []string
	}{
		{"", 10, Runes, nil},
		{"hello world foo bar", 6, Runes, []string{"hello", "world", "foo", "bar"}},
		{"hello world foo bar", 11, Runes, []string{"hello world", "foo bar"}},
		{"a\n\nb\n", 10, Runes, []string{"a", "", "b"}},
		{"a\r\nb", 10, Runes, []string{"a", "b"}},
		{"\n", 10, Runes, []string{""}},
		{"abc   \ndef", 10, Runes, []string{"abc", "def"}},
		{"   abcdefghij", 6, Runes, []string{"   abc", "defghi", "j"}},
		{"日本語のテキスト", 6, Runes, []string{"日本語", "のテキ", "スト"}},
		{"no limit at all here", 0, Runes, []string{"no limit at all here"}},
		{"x" + family + family, 3, Clusters, []string{"x" + family, family}},
		{red + "red text" + reset + " end", 4, Runes,
			[]string{red + "red" + reset, red + "text" + reset, "end"}},
		{link + "a b" + linkEnd, 1, Runes, []string{link + "a" + linkEnd, link + "b" + linkEnd}},
		{"\x1b[1;38;5;9mab cd", 2, Runes, []string{"\x1b[1;38;5;9mab" + reset, "\x1b[1;38;5;9mcd" + reset}},
		{red, 5, Runes, []string{red + reset}},
		{"日", 1, Runes, []string{"日"}},
	}
	for _, tt := range tests {
		got := Wrap(tt.s, tt.cells, tt.m)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Wrap(%q, %d) = %q, want %q", tt.s, tt.cells, got, tt.want)
		}
	}
}

func TestWrapSeqStops(t *testing.T) {
	s := red + "a b\n\nc d" + reset
	all := Wrap(s, 1, Runes)
	for n := 1; n <= len(all); n++ {
		var got []string
		for l := range WrapSeq(s, 1, Runes) {
			if got = append(got, l); len(got) == n {
				break // yield must not be called again: that would panic
			}
		}
		if !reflect.DeepEqual(got, all[:n]) {
			t.Errorf("first %d lines = %q, want %q", n, got, all[:n])
		}
	}
}

func TestSGRState(t *testing.T) {
	tests := []struct{ seqs, open string }{
		{"\x1b[1m\x1b[22m", ""},
		{"\x1b[1;3m\x1b[23m", "\x1b[1m"},
		{"\x1b[4:3m", "\x1b[4:3m"},
		{"\x1b[4:3m\x1b[4:0m", ""},
		{"\x1b[21m", "\x1b[21m"},
		{"\x1b[38:2::1:2:3m\x1b[48;5;7m", "\x1b[38:2::1:2:3;48;5;7m"},
		{"\x1b[31m\x1b[39m", ""},
		{"\x1b[7;53m\x1b[0m", ""},
		{"\x1b[38;5m", ""},                 // incomplete: ignored
		{"\x1b[38;5m\x1b[44m", "\x1b[44m"}, // and does not take the next code
		{"\x1b[38;2;1;2m", ""},
		{"\x1b[51;12m", "\x1b[51;12m"},
		{"\x1b[51;12m\x1b[54m", "\x1b[12m"},
		{"\x1b[51;12;10;54m", ""},
		{"\x1b[11m\x1b[12m\x1b[11m", "\x1b[11m"},
		{"\x1b[73;74;73m", "\x1b[73m"},
		{"\x1b[20m\x1b[23m", ""},
		{"\x1b[3;20;11m\x1b[10m", "\x1b[3;20m"},
		{"\x1b[>4;2m", ""}, // modifyOtherKeys, not SGR
		{"\x1b[99999m", ""},
	}
	for _, tt := range tests {
		var st state
		split(tt.seqs, func(string, int) {}, func(q string, _ int) { st.apply(q) })
		if got := st.open(); got != tt.open {
			t.Errorf("after %q: open() = %q, want %q", tt.seqs, got, tt.open)
		}
	}
}

func checkWrapped(t *testing.T, s string, cells int, m Model) {
	lines := Wrap(s, cells, m)
	var all strings.Builder
	for _, l := range lines {
		if !utf8.ValidString(l) && utf8.ValidString(s) {
			t.Fatalf("Wrap(%q, %d): invalid UTF-8 line %q", s, cells, l)
		}
		if p := Strip(l); cells >= 1 && Width(l, m) > cells && segment.FirstGrapheme(p) != len(p) {
			t.Fatalf("Wrap(%q, %d): line %q is %d cells", s, cells, l, Width(l, m))
		}
		all.WriteString(Strip(l))
	}
	if !utf8.ValidString(s) {
		return // joined lines can make other runes of invalid bytes
	}
	// Wrapping drops only spaces and line breaks.
	keep := func(r rune) rune {
		if r == ' ' || isHardBreak(r) {
			return -1
		}
		return r
	}
	if got, want := strings.Map(keep, all.String()), strings.Map(keep, Strip(s)); got != want {
		t.Fatalf("Wrap(%q, %d) lost text: %q, want %q", s, cells, got, want)
	}
}

func FuzzAnsi(f *testing.F) {
	for _, s := range []string{"", "hello world", red + "日本 " + family + reset, link + "x y" + linkEnd,
		"a\n\nb", "\x1b]0;\x1b[31m", "\x1b[31", "e\u0301 " + flagUS} {
		f.Add(s, 5, "…")
	}
	f.Add("\u263a\u263axyz", 2, "\uFE0F.")
	f.Fuzz(func(t *testing.T, s string, cells int, tail string) {
		cells %= 40
		for _, m := range []Model{Runes, Clusters} {
			p := Strip(s)
			if Strip(p) != p {
				t.Fatalf("Strip not idempotent on %q", s)
			}
			if Width(s, m) != Width(p, m) {
				t.Fatalf("Width differs after Strip on %q", s)
			}
			tr := Truncate(s, cells, tail, m)
			if w := Width(tr, m); w > max(cells, 0) {
				t.Fatalf("Truncate(%q, %d) = %q, width %d", s, cells, tr, w)
			}
			if Width(s, m) <= cells && tr != s {
				t.Fatalf("Truncate changed fitting text %q", s)
			}
			checkWrapped(t, s, cells, m)
		}
	})
}

// TestWrapMalformedColor: terminals differ in where they read on after a
// colour that is not whole or of a kind they do not know, so what follows
// may be in force and the line must end with a reset (#140).
func TestWrapMalformedColor(t *testing.T) {
	for _, seq := range []string{
		"\x1b[38;1;31m", "\x1b[38;7;4m", "\x1b[48;5m", "\x1b[38;2;1;31m",
		"\x1b[1;38;05;0m", "\x1b[38;02;1;2;3m", // whole: "05" is 5
	} {
		for i, l := range Wrap(seq+"ab cd", 2, Runes) {
			if !strings.HasSuffix(l, reset) {
				t.Errorf("Wrap of %q: line %d is %q, which leaves styling on", seq, i, l)
			}
		}
	}
	if got := Wrap("\x1b[38;05;196mab cd", 2, Runes); len(got) != 2 || got[1] != "\x1b[38;05;196mcd"+reset {
		t.Errorf("a colour of kind 05 is not opened again: %q", got)
	}
}

func TestCut(t *testing.T) {
	tests := []struct {
		s     string
		cells int
		want  []string
	}{
		{"", 3, []string{""}},
		{"abcdefg", 3, []string{"abc", "def", "g"}},
		{"abc", 3, []string{"abc"}},
		{red + "ab" + reset + "cd", 2, []string{red + "ab" + reset, "cd"}},
		{"a日本", 2, []string{"a", "日", "本"}},
		{"hello world", 0, []string{"hello world"}},
	}
	for _, tt := range tests {
		if got := Rows(tt.s, tt.cells, Runes); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Rows(%q, %d) = %q, want %q", tt.s, tt.cells, got, tt.want)
		}
	}
}

func TestIsolate(t *testing.T) {
	tests := []struct {
		s    string
		want []string
	}{
		{"", []string{""}},
		{"a,b,", []string{"a", "b", ""}},
		{red + "a,b" + reset + ",c", []string{red + "a" + reset, red + "b" + reset, "c"}},
		{link + "a,b" + linkEnd, []string{link + "a" + linkEnd, link + "b" + linkEnd}},
		{red + ",," + reset + "x", []string{red + reset, red + reset, red + reset + "x"}},
		{"\x1b[3,1mx", []string{"[3", "1mx"}}, // the split cut the sequence
	}
	for _, tt := range tests {
		if got := slices.Collect(Isolate(strings.SplitSeq(tt.s, ","))); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Isolate(%q) = %q, want %q", tt.s, got, tt.want)
		}
	}
	for range Isolate(slices.Values([]string{"a", red, "b"})) {
		break // stopping early must not panic
	}
	for p := range Isolate(slices.Values([]string{red, "b", "c"})) {
		if strings.Contains(p, "b") {
			break
		}
	}
}

// TestReopenLong: codes that came in sequences of their own must not be
// reopened as one that is too long to be read as a sequence.
func TestReopenLong(t *testing.T) {
	fg := "\x1b[38:2:" + strings.Repeat("0", 3000) + "m"
	bg := "\x1b[48:2:" + strings.Repeat("0", 3000) + "m"
	for _, l := range Wrap(fg+bg+"ab cd", 2, Runes) {
		if w := Width(l, Runes); w != 2 {
			t.Errorf("line is %d cells, want 2", w)
		}
	}
	for p := range Isolate(slices.Values([]string{fg + bg + "ab", "cd"})) {
		if w := Width(p, Runes); w != 2 {
			t.Errorf("piece is %d cells, want 2", w)
		}
	}
}
