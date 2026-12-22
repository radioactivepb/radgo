package columns

import (
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"text/tabwriter"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

const (
	red   = "\x1b[31m"
	reset = "\x1b[0m"
	link  = "\x1b]8;;https://example.com\x1b\\"
	unl   = "\x1b]8;;\x1b\\"
)

func table(t *testing.T, text string, opt *Options) string {
	t.Helper()
	var b strings.Builder
	w := NewWriter(&b, opt)
	if n, err := io.WriteString(w, text); err != nil || n != len(text) {
		t.Fatalf("Write(%q) = %d, %v", text, n, err)
	}
	if b.Len() != 0 {
		t.Fatalf("Write(%q) reached the output before Flush", text)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush of %q: %v", text, err)
	}
	return b.String()
}

func TestLayout(t *testing.T) {
	right := []bool{false, true}
	tests := []struct {
		name, in string
		opt      *Options
		want     string
	}{
		{"empty", "", nil, ""},
		{"plain", "a\tbbb\tc\nlong\tb\tc\n", nil, "a     bbb  c\nlong  b    c\n"},
		{"no final newline", "a\tb\ncc\td", nil, "a   b\ncc  d"},
		{"crlf", "a\tb\r\ncc\td\r\n", nil, "a   b\ncc  d\n"},
		{"blank rows", "\na\tb\n\n\ncc\td\n\n", nil, "\na   b\n\n\ncc  d\n\n"},
		{"heading does not widen", "A long heading\na\tb\n", nil, "A long heading\na  b\n"},
		{"heading with a tab widens", "Heading\t\na\tb\n", nil, "Heading\na        b\n"},
		{"empty cells", "\t\tx\na\tb\tc\n", nil, "      x\na  b  c\n"},
		{"wide", "日本\tx\nab\ty\ne\u0301\tz\n", nil, "日本  x\nab    y\ne\u0301     z\n"},
		{"padding", "a\tb\n", &Options{Padding: 1}, "a b\n"},
		{"min width", "a\tb\n", &Options{MinWidth: 4}, "a     b\n"},
		{"right last", "a\t5\nb\t1234\n", &Options{AlignRight: right}, "a     5\nb  1234\n"},
		{"right middle", "a\t5\tx\nb\t1234\ty\n", &Options{AlignRight: right}, "a     5  x\nb  1234  y\n"},
		{"clusters", "\U0001F44D\U0001F3FD\tx\nabc\ty\n", &Options{Model: ansi.Clusters}, "\U0001F44D\U0001F3FD   x\nabc  y\n"},
		{"colour", red + "a" + reset + "\tb\nccc\td\n", nil, red + "a" + reset + "    b\nccc  d\n"},
		{"coloured row", red + "a\tb" + reset + "\nccc\td\n", nil,
			red + "a" + reset + "    " + red + "b" + reset + "\nccc  d\n"},
		{"colour over rows", red + "a\nb" + reset + "\n", nil, red + "a" + reset + "\n" + red + "b" + reset + "\n"},
		{"colour left on", red + "a\n", nil, red + "a" + reset + "\n"},
		{"link", link + "a\tb" + unl + "\n", nil, link + "a" + unl + "  " + link + "b" + unl + "\n"},
		{"plain option", red + "a" + reset + "\t" + link + "b" + unl + "\n", &Options{Plain: true}, "a  b\n"},
		{"unfinished sequence stays in its cell", "\x1b]0;x\ty\n\x07z\tw\n", nil, "]0;x  y\n\x07z     w\n"},
		{"unfinished sequence, plain option", "\x1bX\n\x07z\n", &Options{Plain: true}, "X\n\x07z\n"},

		{"wrap", "k\tone two three\nkey\tfour\n", &Options{MaxWidth: 15}, "k    one two\n     three\nkey  four\n"},
		{"wrap one column", "one two\n", &Options{MaxWidth: 3}, "one\ntwo\n"},
		{"wrap colour", "k\t" + red + "one two three" + reset + "\n", &Options{MaxWidth: 13},
			"k  " + red + "one two" + reset + "\n   " + red + "three" + reset + "\n"},
		{"wrap leaves 10 cells", "abcdefgh\tone two three\n", &Options{MaxWidth: 12}, "abcdefgh  one two\n          three\n"},
		{"wrap right", "k\tone two three\n", &Options{MaxWidth: 13, AlignRight: right}, "k     one two\n        three\n"},
		{"fits", "k\tone two\n", &Options{MaxWidth: 10}, "k  one two\n"},

		{"truncate", "k\tone two three\nkey\tfour\n", &Options{MaxWidth: 10, Truncate: true}, "k    one …\nkey  four\n"},
		{"truncate colour", red + "k\tone two three" + reset + "\nx\ty\n", &Options{MaxWidth: 7, Truncate: true},
			red + "k" + reset + "  " + red + "one" + reset + "…\nx  y\n"},
		{"truncate right", "k\t1234567\nx\t5\n", &Options{MaxWidth: 8, Truncate: true, AlignRight: right}, "k  1234…\nx      5\n"},
		{"truncate without room", "abcdefgh\txyz\nab\tcd\n", &Options{MaxWidth: 6, Truncate: true}, "abcde…\nab   …\n"},
		{"truncate, empty last cell", "abcdefgh\t\nab\tcd\n", &Options{MaxWidth: 8, Truncate: true}, "abcdefgh\nab     …\n"},
	}
	for _, tt := range tests {
		if got := table(t, tt.in, tt.opt); got != tt.want {
			t.Errorf("%s: %q\n got %q\nwant %q", tt.name, tt.in, got, tt.want)
		}
	}
}

// TestTabwriter compares plain tables with text/tabwriter, which lays out
// ASCII rows of equal length the same way.
func TestTabwriter(t *testing.T) {
	r := rand.New(rand.NewPCG(62, 0))
	for range 500 {
		cols, minw, pad := 1+r.IntN(6), r.IntN(8), 1+r.IntN(4)
		var in strings.Builder
		for range 1 + r.IntN(8) {
			for c := range cols {
				n := r.IntN(12)
				if c == cols-1 {
					n++ // tabwriter pads before an empty last cell
				}
				if c > 0 {
					in.WriteByte('\t')
				}
				in.WriteString(strings.Repeat("x", n))
			}
			in.WriteByte('\n')
		}
		var want strings.Builder
		// tabwriter's least width includes the padding.
		tw := tabwriter.NewWriter(&want, minw+pad, 0, pad, ' ', 0)
		io.WriteString(tw, in.String())
		tw.Flush()
		if got := table(t, in.String(), &Options{MinWidth: minw, Padding: pad}); got != want.String() {
			t.Fatalf("%q:\n got %q\nwant %q", in.String(), got, want.String())
		}
	}
}

func TestWritePieces(t *testing.T) {
	const text = "a\t日本\tc\n" + red + "long\tb" + reset + "\tc\n"
	want := table(t, text, nil)
	var b strings.Builder
	w := NewWriter(&b, nil)
	for i := range len(text) {
		if n, err := w.Write([]byte{text[i]}); n != 1 || err != nil {
			t.Fatalf("Write of byte %d: %d, %v", i, n, err)
		}
	}
	if err := w.Flush(); err != nil || b.String() != want {
		t.Errorf("byte by byte: %q, %v, want %q", b.String(), err, want)
	}
	// The next table has its own widths, and an empty Flush writes nothing.
	b.Reset()
	w.Flush()
	io.WriteString(w, "a\tb\n")
	if err := w.Flush(); err != nil || b.String() != "a  b\n" {
		t.Errorf("second table: %q, %v", b.String(), err)
	}
}

func TestOptionsCopied(t *testing.T) {
	opt := &Options{AlignRight: []bool{true}}
	var b strings.Builder
	w := NewWriter(&b, opt)
	opt.AlignRight[0], opt.Padding = false, 9
	io.WriteString(w, "a\tx\nbb\ty\n")
	w.Flush()
	if want := " a  x\nbb  y\n"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}

func TestLimits(t *testing.T) {
	var b strings.Builder
	w := NewWriter(&b, &Options{MaxRows: 2, MaxSize: 100})
	io.WriteString(w, "a\nb\n")
	if n, err := io.WriteString(w, "c"); n != 0 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("third row: %d, %v", n, err)
	}
	if err := w.Flush(); err != nil || b.String() != "a\nb\n" {
		t.Errorf("after a refused Write: %q, %v", b.String(), err)
	}
	if n, err := io.WriteString(w, strings.Repeat("x", 101)); n != 0 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxSize: %d, %v", n, err)
	}
	if n, err := io.WriteString(w, strings.Repeat("\t", MaxColumns)); n != 0 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("size over: %d, %v", n, err)
	}
	w = NewWriter(&b, nil)
	if _, err := io.WriteString(w, strings.Repeat("\t", MaxColumns-1)); err != nil {
		t.Errorf("MaxColumns cells: %v", err)
	}
	if n, err := io.WriteString(w, "\t"); n != 0 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxColumns+1 cells: %d, %v", n, err)
	}
}

// TestFlushLimit has small inputs whose tables would be huge.
func TestFlushLimit(t *testing.T) {
	longLink := "\x1b]8;;" + strings.Repeat("u", 4000) + "\x1b\\"
	tests := []struct {
		name, in string
		opt      Options
	}{
		{"one wide cell pads every row", strings.Repeat("w", 50000) + "\tx\n" + strings.Repeat("a\tb\n", 10000), Options{}},
		{"many cells past the cut", strings.Repeat(strings.Repeat("a\t", 500)+"b\n", 1000), Options{MaxWidth: 60, Truncate: true, MinWidth: 50}},
		{"wrapped far right", strings.Repeat("w", 50000) + "\t" + strings.Repeat("a ", 50000) + "\n", Options{MaxWidth: 20}},
		{"a link repeated in every cell", longLink + strings.Repeat("a\t", 900) + "\n" + strings.Repeat("a\n", 9000), Options{}},
		{"a link repeated in every line", longLink + strings.Repeat("a ", 50000) + "\n", Options{MaxWidth: 1}},
		{"line breaks Wrap knows", longLink + strings.Repeat("\v", 50000) + "ab\n", Options{MaxWidth: 1}},
	}
	for _, tt := range tests {
		tt.opt.MaxSize = 1 << 20
		var b strings.Builder
		w := NewWriter(&b, &tt.opt)
		if _, err := io.WriteString(w, tt.in); err != nil {
			t.Fatalf("%s: Write: %v", tt.name, err)
		}
		if err := w.Flush(); !errors.Is(err, ErrTooLarge) || b.Len() != 0 {
			t.Errorf("%s: Flush = %v with %d bytes written, want ErrTooLarge and none", tt.name, err, b.Len())
		}
		io.WriteString(w, "a\tb\n")
		if err := w.Flush(); err != nil || !strings.Contains(b.String(), "b\n") {
			t.Errorf("%s: the Writer does not work after ErrTooLarge: %q, %v", tt.name, b.String(), err)
		}
	}
}

// TestFlushWithinLimit has tables that look costly but are not.
func TestFlushWithinLimit(t *testing.T) {
	longLink := "\x1b]8;;" + strings.Repeat("u", 4000) + "\x1b\\"
	word := red + "word" + reset + " "
	tests := []struct {
		name, in string
		opt      Options
	}{
		{"no limit", "a\tb\n", Options{MaxSize: math.MaxInt}},
		{"long coloured text", "k\t" + strings.Repeat(word, 10000) + "\n", Options{MaxWidth: 80, MaxSize: 1 << 18}},
		{"long text, narrow", strings.Repeat("ab ", 50000) + "\n", Options{MaxWidth: 10, MaxSize: 1 << 18}},
		{"one coloured word", red + "ERR" + reset + " " + strings.Repeat("ab ", 50000) + "\n", Options{MaxWidth: 10, MaxSize: 1 << 18}},
		{"one long link", longLink + "here" + unl + " " + strings.Repeat("ab ", 30000) + "\n", Options{MaxWidth: 80, MaxSize: 1 << 17}},
		{"small limit", strings.Repeat("a", 90) + "\n", Options{MaxWidth: 1, MaxSize: 100}},
		// Styling that is only removed again costs nothing. This would
		// copy 32 GB if each of the cells repeated the link.
		{"plain", longLink + strings.Repeat(strings.Repeat("\t", 1000)+"\n", 4000), Options{Plain: true}},
	}
	for _, tt := range tests {
		w := NewWriter(io.Discard, &tt.opt)
		if _, err := io.WriteString(w, tt.in); err != nil {
			t.Fatalf("%s: Write: %v", tt.name, err)
		}
		if err := w.Flush(); err != nil {
			t.Errorf("%s: Flush: %v", tt.name, err)
		}
	}
}

type failWriter struct {
	n   int
	err error
}

func (f failWriter) Write(p []byte) (int, error) { return min(f.n, len(p)), f.err }

func TestFlushErrors(t *testing.T) {
	bad := errors.New("bad")
	for _, tt := range []struct {
		w    failWriter
		want error
	}{{failWriter{0, bad}, bad}, {failWriter{1, nil}, io.ErrShortWrite}} {
		w := NewWriter(tt.w, nil)
		io.WriteString(w, "a\tb\n")
		if err := w.Flush(); !errors.Is(err, tt.want) {
			t.Errorf("Flush = %v, want %v", err, tt.want)
		}
		if err := w.Flush(); err != nil {
			t.Errorf("Flush after an error = %v, want nothing left", err)
		}
	}
}

func FuzzWriter(f *testing.F) {
	for _, s := range []string{"a\tb\nccc\td\n", red + "a\t日本 x y" + reset + "\n\nz", link + "a\tb c d e f g h\t" + unl,
		"\x1b]0;\t\n\a", "\u0600\t\ufe0f\u200d\tb", "a\r\n\t\t\r\n\vb"} {
		f.Add(s, uint8(20), uint8(0))
		f.Add(s, uint8(5), uint8(7))
	}
	f.Fuzz(func(t *testing.T, s string, width, flags uint8) {
		opt := &Options{MaxWidth: int(width % 40), Truncate: flags&1 != 0, Plain: flags&2 != 0, MaxSize: 1 << 16}
		if flags&4 != 0 {
			opt.Model = ansi.Clusters
		}
		if flags&8 != 0 {
			opt.AlignRight = []bool{true, false, true}
		}
		var b strings.Builder
		w := NewWriter(&b, opt)
		if _, err := io.WriteString(w, s); err != nil {
			return
		}
		if err := w.Flush(); err != nil {
			if !errors.Is(err, ErrTooLarge) {
				t.Fatalf("Flush: %v", err)
			}
			return
		}
		out := b.String()
		if len(out) > len(s)+opt.MaxSize+16*(1+strings.Count(s, "\n")) {
			t.Fatalf("%d bytes from %d", len(out), len(s))
		}
		if opt.Plain && strings.Contains(out, "\x1b") {
			t.Fatalf("Plain output has escapes: %q", out)
		}
		for line := range strings.SplitSeq(out, "\n") {
			if opt.Truncate && opt.MaxWidth > 0 && ansi.Width(line, opt.Model) > opt.MaxWidth {
				t.Fatalf("line %q is wider than %d", line, opt.MaxWidth)
			}
		}
		if opt.MaxWidth == 0 {
			// Only spaces are added, and only tabs and CRs dropped.
			drop := strings.NewReplacer(" ", "", "\t", "", "\r", "")
			plain := func(s string) string {
				var b strings.Builder
				for line := range strings.SplitSeq(s, "\n") {
					for c := range strings.SplitSeq(line, "\t") {
						b.WriteString(ansi.Strip(c))
					}
					b.WriteByte('\n')
				}
				return drop.Replace(b.String())
			}
			if got, want := plain(out), plain(s); got != want {
				t.Fatalf("text changed: %q, want %q", got, want)
			}
		}
	})
}
