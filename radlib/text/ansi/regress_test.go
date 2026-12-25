package ansi

import (
	"reflect"
	"testing"
)

// BEL ends an OSC only. In a DCS, APC, PM or SOS string it is part of
// the string, as xterm and tmux read it: it was taken for the end, and
// the rest of the string counted as text.
func TestBELEndsOSCOnly(t *testing.T) {
	for _, start := range []string{"\x1bP", "\x1b_", "\x1b^", "\x1bX"} {
		s := "A" + start + "ab\acd\x1b\\B"
		if got := Strip(s); got != "AB" {
			t.Errorf("Strip(%q) = %q, want AB", s, got)
		}
		if w := Width(s, Runes); w != 2 {
			t.Errorf("Width(%q) = %d, want 2", s, w)
		}
	}
	if got := Strip("A\x1b]0;t\aB"); got != "AB" {
		t.Errorf("OSC ended by BEL: %q", got)
	}
}

// A string of sequences alone gives one line, which must be closed like
// any other and hold no stray ESC.
func TestWrapSequencesOnly(t *testing.T) {
	for _, tt := range []struct {
		s    string
		want []string
	}{
		{red, []string{red + reset}},
		{red + reset, []string{red + reset}},
		{link, []string{link + linkEnd}},
		{"\x1b7\x1b8", []string{"\x1b7\x1b8"}},
		{"\x1b", []string{""}},
		{red + "\x1b", []string{red + reset}},
	} {
		if got := Wrap(tt.s, 5, Runes); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Wrap(%q) = %q, want %q", tt.s, got, tt.want)
		}
	}
}
