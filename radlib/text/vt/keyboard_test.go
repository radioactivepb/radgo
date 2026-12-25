package vt

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// TestKittyKeyboardFlags follows the kitty keyboard protocol's rules for
// its flag stack: push, pop, set with the three modes, and the query.
func TestKittyKeyboardFlags(t *testing.T) {
	const q = "\x1b[?u"
	tests := []struct {
		name, in, want string
		flags          keys.KittyFlags
	}{
		{"default", q, "\x1b[?0u", 0},
		{"push", "\x1b[>1u" + q, "\x1b[?1u", 1},
		{"push without flags is zero", "\x1b[>5u\x1b[>u" + q, "\x1b[?0u", 0},
		{"pop restores", "\x1b[>1u\x1b[>31u" + q + "\x1b[<u" + q + "\x1b[<u" + q, "\x1b[?31u\x1b[?1u\x1b[?0u", 0},
		{"pop several", "\x1b[>1u\x1b[>3u\x1b[>7u\x1b[<2u" + q, "\x1b[?1u", 1},
		{"pop past the bottom resets", "\x1b[=9u\x1b[>3u\x1b[<5u" + q, "\x1b[?0u", 0},
		{"set replaces", "\x1b[>3u\x1b[=8u" + q, "\x1b[?8u", 8},
		{"set mode 1 explicit", "\x1b[=3;1u" + q, "\x1b[?3u", 3},
		{"set mode 2 adds", "\x1b[=1u\x1b[=10;2u" + q, "\x1b[?11u", 11},
		{"set mode 3 removes", "\x1b[=15u\x1b[=5;3u" + q, "\x1b[?10u", 10},
		{"set with an unknown mode", "\x1b[=1u\x1b[=2;7u" + q, "\x1b[?1u", 1},
		{"set does not push", "\x1b[=1u\x1b[=2u\x1b[<u" + q, "\x1b[?0u", 0},
		{"unknown bits are dropped", "\x1b[>255u" + q, "\x1b[?31u", 31},
		{"RIS resets", "\x1b[>1u\x1b[>3u\x1bc" + q + "\x1b[<u" + q, "\x1b[?0u\x1b[?0u", 0},
		{"DECSTR resets", "\x1b[>1u\x1b[>3u\x1b[!p" + q + "\x1b[<u" + q, "\x1b[?0u\x1b[?0u", 0},
		// SCORC (CSI u without a prefix) is not a keyboard request.
		{"restore cursor", "\x1b[>1u\x1b[u" + q, "\x1b[?1u", 1},
	}
	for _, tt := range tests {
		s, rep := newTest(20, 5)
		feed(s, tt.in)
		if got := string(*rep); got != tt.want {
			t.Errorf("%s: reply %q, want %q", tt.name, got, tt.want)
		}
		if got := s.Modes().KittyFlags; got != tt.flags {
			t.Errorf("%s: Modes().KittyFlags = %d, want %d", tt.name, got, tt.flags)
		}
	}
}

// The main and the alternate screen keep separate stacks.
func TestKittyKeyboardPerScreen(t *testing.T) {
	s, rep := newTest(20, 5)
	feed(s, "\x1b[>1u\x1b[?1049h")
	if f := s.Modes().KittyFlags; f != 0 {
		t.Fatalf("alternate screen starts with flags %d", f)
	}
	feed(s, "\x1b[>15u\x1b[>3u\x1b[?u")
	if f := s.Modes().KittyFlags; f != 3 {
		t.Fatalf("alternate screen flags %d, want 3", f)
	}
	feed(s, "\x1b[?1049l\x1b[?u")
	if f := s.Modes().KittyFlags; f != 1 {
		t.Fatalf("main screen flags %d after leaving the alternate screen, want 1", f)
	}
	// The alternate screen's stack is still there.
	feed(s, "\x1b[?1049h\x1b[<u\x1b[?u\x1b[?1049l\x1b[<u\x1b[?u")
	if got, want := string(*rep), "\x1b[?3u\x1b[?1u\x1b[?15u\x1b[?0u"; got != want {
		t.Errorf("replies %q, want %q", got, want)
	}
}

// A push onto a full stack drops the oldest entry.
func TestKittyKeyboardStackLimit(t *testing.T) {
	s, _ := newTest(20, 5)
	feed(s, "\x1b[=16u")
	for i := 0; i < keyStackSize+3; i++ {
		feed(s, "\x1b[>1u")
	}
	feed(s, "\x1b[>2u")
	for i := 0; i < keyStackSize; i++ {
		if f := s.Modes().KittyFlags; f == 0 || f == 16 {
			t.Fatalf("after %d pops: flags %d", i, f)
		}
		feed(s, "\x1b[<u")
	}
	// The stack is empty now: the original 16 was evicted long ago.
	if f := s.Modes().KittyFlags; f != 1 {
		t.Errorf("flags %d at the bottom of the stack, want 1", f)
	}
	feed(s, "\x1b[<u")
	if f := s.Modes().KittyFlags; f != 0 {
		t.Errorf("flags %d after emptying the stack", f)
	}
}

func TestModifyOtherKeys(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want uint8
	}{
		{"\x1b[>4;2m", 2},
		{"\x1b[>4;1m", 1},
		{"\x1b[>4;2m\x1b[>4;0m", 0},
		{"\x1b[>4;2m\x1b[>4m", 0},
		{"\x1b[>4;2m\x1b[>4n", 0},
		{"\x1b[>4;2m\x1b[>4;9m", 2}, // no such level
		{"\x1b[>1;2m", 0},           // modifyCursorKeys: not ours
		{"\x1b[>4;2m\x1bc", 0},
		{"\x1b[>4;2m\x1b[!p", 0},
	} {
		s, _ := newTest(20, 5)
		feed(s, tt.in+"x")
		if got := s.Modes().ModifyOtherKeys; got != tt.want {
			t.Errorf("%q: level %d, want %d", tt.in, got, tt.want)
		}
		// None of this may be taken for SGR.
		if c := s.Cell(0, 0); c.Style != (Style{}) {
			t.Errorf("%q changed the text style", tt.in)
		}
	}
}
