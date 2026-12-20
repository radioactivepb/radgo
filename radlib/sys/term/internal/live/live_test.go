package live

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/ansi"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

func screenText(s *vt.Screen, rows int) []string {
	var out []string
	for y := range rows {
		var b strings.Builder
		for _, c := range s.Line(y) {
			b.WriteString(s.CellText(c))
		}
		out = append(out, strings.TrimRight(b.String(), " \x00"))
	}
	return out
}

func check(t *testing.T, s *vt.Screen, want []string, cx, cy int) {
	t.Helper()
	got := screenText(s, len(want))
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("screen:\n%q\nwant:\n%q", got, want)
			break
		}
	}
	if x, y := s.Cursor(); x != cx || y != cy {
		t.Errorf("cursor at %d,%d, want %d,%d", x, y, cx, cy)
	}
}

func TestRegion(t *testing.T) {
	s := vt.NewScreen(10, 6, nil)
	s.Write([]byte("before\r\n"))
	r := New(s, 10, ansi.Runes)
	r.Draw([]string{"> abc"}, 0, 5)
	check(t, s, []string{"before", "> abc", ""}, 5, 1)
	// Grow to two rows (a full first row), cursor on the second.
	r.Draw(ansi.Cut("> abcdefghijk", 10, ansi.Runes), 1, 3)
	check(t, s, []string{"before", "> abcdefgh", "ijk", ""}, 3, 2)
	// Shrink back: the old second row is cleared.
	r.Draw([]string{"> a"}, 0, 2)
	check(t, s, []string{"before", "> a", "", ""}, 2, 1)
	// Output above the region.
	r.WriteAbove([]byte("log 1\nlog 2"))
	check(t, s, []string{"before", "log 1", "log 2", "> a", ""}, 2, 3)
	// Two-row region with the cursor on the first row, then output.
	r.Draw([]string{"bar 1", "bar 2"}, 0, 0)
	r.WriteAbove([]byte("x\n"))
	check(t, s, []string{"before", "log 1", "log 2", "x", "bar 1", "bar 2"}, 0, 4)
	r.Done()
	check(t, s, []string{"log 1", "log 2", "x", "bar 1", "bar 2", ""}, 0, 5)
}

func TestRegionScroll(t *testing.T) {
	s := vt.NewScreen(10, 3, nil)
	r := New(s, 10, ansi.Runes)
	for i := range 5 {
		r.Draw([]string{"p" + strings.Repeat("x", i)}, 0, 1+i)
		r.WriteAbove([]byte{byte('a' + i)})
	}
	check(t, s, []string{"d", "e", "pxxxx"}, 5, 2)
}

func TestRegionResizeReflow(t *testing.T) {
	s := vt.NewScreen(10, 6, nil)
	s.Write([]byte("keep\r\n"))
	r := New(s, 10, ansi.Runes)
	r.Draw([]string{"0123456789", "abc"}, 1, 3)
	s.Resize(5, 6) // vt reflows like Konsole
	r.Resize(5)
	r.Draw(ansi.Cut("0123456789abc", 5, ansi.Runes), 2, 3)
	got := screenText(s, 5)
	want := []string{"keep", "01234", "56789", "abc", ""}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("after resize:\n%q\nwant\n%q", got, want)
		}
	}
}

func TestSafeCut(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"abc", 3},
		{"abc\xc3", 3},
		{"abc\xe6\x97", 3},
		{"ab\x1b[3", 2},
		{"ab\x1b[31mcd", 9},
		{"ab\x1b", 2},
		{"ab\x1b]8;;https://example.com/" + strings.Repeat("p", 100), 2},
		{"ab\x1b]8;;u\x1b\\cd", 12},
		{"ab\x1b]0;t\x1b", 2},
		{"ab\x1b]0;t\x07cd", 10},
		{"\x1b[", 2}, // nothing safe: cut anyway
	} {
		if got := SafeCut([]byte(tc.in)); got != tc.want {
			t.Errorf("SafeCut(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
