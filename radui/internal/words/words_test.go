//go:build !radui_nodict

package words

import (
	"strings"
	"testing"
)

const line = "(a) ภาษาไทย ok\n x"

func TestWords(t *testing.T) {
	w1 := strings.Index(line, "ภาษา")
	w2 := strings.Index(line, "ไทย")
	end := w2 + len("ไทย")
	ok := strings.Index(line, "ok")
	for _, c := range []struct{ i, a, b, next, prev int }{
		{0, 0, 1, 2, 0},
		{w1, w1, w2, w2, 1},
		{w1 + 3, w1, w2, w2, w1},
		{w2, w2, end, end, w1},
		{w2 + 6, w2, end, end, w2},
		{end, end, end + 1, ok + 2, w2},
		{ok + 1, ok, ok + 2, ok + 2, ok},
		{ok + 2, ok + 2, ok + 3, len(line), ok},
		{ok + 3, ok + 3, ok + 4, len(line), ok + 2}, // a line's start
		{len(line), ok + 4, len(line), len(line), ok + 4},
	} {
		if a, b := At(line, c.i); a != c.a || b != c.b {
			t.Errorf("At(%d) = %d, %d, want %d, %d", c.i, a, b, c.a, c.b)
		}
		if got := Next(line, c.i); got != c.next {
			t.Errorf("Next(%d) = %d, want %d", c.i, got, c.next)
		}
		if got := Prev(line, c.i); got != c.prev {
			t.Errorf("Prev(%d) = %d, want %d", c.i, got, c.prev)
		}
	}
	if a, b := At("", 0); a != 0 || b != 0 {
		t.Errorf("At of empty text = %d, %d", a, b)
	}
}

func TestAround(t *testing.T) {
	w2 := strings.Index(line, "ไทย")
	end := w2 + len("ไทย")
	ok := strings.Index(line, "ok")
	for _, c := range []struct{ i, a, b int }{
		{end, w2, end},              // after a word, before a space
		{ok + 2, ok, ok + 2},        // before the line break
		{ok + 3, ok + 3, ok + 4},    // a line's start
		{w2, w2, end},               // between two words
		{3, 3, 4},                   // no word on either side
		{len(line), ok + 4, ok + 5}, // the end
	} {
		if a, b := Around(line, c.i); a != c.a || b != c.b {
			t.Errorf("Around(%d) = %d, %d, want %d, %d", c.i, a, b, c.a, c.b)
		}
	}
}
