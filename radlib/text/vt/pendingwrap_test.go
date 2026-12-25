package vt

import (
	"strings"
	"testing"
)

// What a character printed right after these does, with a wrap pending on
// the row before them. The wanted rows are what xterm 390 shows (#474).
func TestPendingWrapEnds(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"IL", "abcdefghij\x1b[Lx", "x|abcdefghij||"},
		{"DL", "\x1b[3;1Habcdefghij\x1b[Mx", "||x|"},
		{"IND", "abcdefghij\x1bDx", "abcdefghij|         x||"},
		{"RI", "\x1b[3;1Habcdefghij\x1bMx", "|         x|abcdefghij|"},
		{"SU keeps it", "\x1b[2;1Habcdefghij\x1b[Sx", "abcdefghij||x|"},
		{"IL outside the region keeps it", "\x1b[1;2r\x1b[3;1Habcdefghij\x1b[Lx", "||abcdefghij|x"},
		{"EL 9", "n\x1b[9K", "n|||"},
		{"EL 3", "n\x1b[3K", "n|||"},
		{"EL 9 keeps it", "abcdefghij\x1b[9Kx", "abcdefghij|x||"},
	} {
		s := NewScreen(10, 4, nil)
		s.Write([]byte(tt.in))
		var rows []string
		for y := range 4 {
			rows = append(rows, strings.TrimRight(rowText(s, y), " "))
		}
		if got := strings.Join(rows, "|"); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
