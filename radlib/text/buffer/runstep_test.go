package buffer

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/internal/undojoin"
)

// TestRunStep types and deletes at several places with undojoin.Run: a run
// is one undo step with one change for each place, whose changes, made on
// the text before it, give the text after it.
func TestRunStep(t *testing.T) {
	for seed := range uint64(200) {
		rng := rand.New(rand.NewPCG(seed, 35))
		b := NewString(strings.Repeat("abc\ndef\n", 20))
		b.MergeTyping = true
		start := b.String()
		kind := []undojoin.Kind{undojoin.Typing, undojoin.Delete}[seed%2]
		forward := seed%4 == 1
		places := []int{20, 50, 90, 130}[:1+rng.IntN(4)]
		at := slices.Clone(places)
		type tag struct{ n int }
		first := &tag{1}
		for i := range 6 {
			var es []Edit
			for _, p := range at {
				switch {
				case kind == undojoin.Typing:
					es = append(es, Edit{Off: p, Text: []byte("héx"[:1+i%3])})
				case forward:
					es = append(es, Edit{Off: p, Len: 1 + i%2})
				default:
					es = append(es, Edit{Off: p - 1 - i%2, Len: 1 + i%2})
				}
			}
			mine := any(&tag{i})
			if i == 0 {
				mine = first
			}
			got := undojoin.Run(b, kind, mine, func() { b.Apply(es) })
			if got != any(first) {
				t.Fatalf("seed %d: edit %d did not join the first", seed, i)
			}
			shift := 0
			for k, e := range es {
				at[k] = e.Off + shift + len(e.Text)
				shift += len(e.Text) - e.Len
			}
		}
		end := b.String()
		if undojoin.Tag(b, false) != any(first) || undojoin.Tag(b, true) != nil {
			t.Fatal("wrong tags")
		}
		cs := b.Undo()
		if b.String() != start || b.CanUndo() {
			t.Fatalf("seed %d: undo gave %q", seed, b.String())
		}
		if len(cs) != len(places) {
			t.Fatalf("seed %d: %d changes for %d places", seed, len(cs), len(places))
		}
		if undojoin.Tag(b, true) != any(first) {
			t.Fatal("the undone step lost its tag")
		}
		// The changes describe the edit: replayed on the old text with the
		// new text's bytes, they give the new text.
		text := []byte(start)
		for _, c := range b.Redo() {
			if line := strings.Count(string(text[:c.Off]), "\n"); line != c.Line {
				t.Fatalf("seed %d: change on line %d, want %d", seed, c.Line, line)
			}
			if n := strings.Count(string(text[c.Off:c.Off+c.Removed]), "\n"); n != c.RemovedLines {
				t.Fatalf("seed %d: %d line breaks removed, want %d", seed, c.RemovedLines, n)
			}
			text = slices.Replace(text, c.Off, c.Off+c.Removed, []byte(end[c.Off:c.Off+c.Inserted])...)
		}
		if string(text) != end || b.String() != end {
			t.Fatalf("seed %d: the changes give %q, want %q", seed, text, end)
		}
	}
}

func TestRunStepEnds(t *testing.T) {
	b := NewString("abcdef")
	b.MergeTyping = true
	typing := func(tag any) any {
		return undojoin.Run(b, undojoin.Typing, tag, func() {
			b.Apply([]Edit{{Off: 0, Text: []byte("x")}, {Off: 3, Text: []byte("y")}})
		})
	}
	typing(1)
	b.Seal()
	if got := typing(2); got != 2 {
		t.Errorf("joined the step before Seal: %v", got)
	}
	b.InsertString(0, "z") // typing at one place is not the same run
	if got := typing(3); got != 3 {
		t.Errorf("joined an edit made by itself: %v", got)
	}
	if got := undojoin.Run(b, undojoin.Other, 4, func() { b.InsertString(0, "a") }); got != 4 {
		t.Errorf("Other joined: %v", got)
	}
	if got := typing(5); got != 5 {
		t.Errorf("joined an Other step: %v", got)
	}
	if got := undojoin.Run(b, undojoin.Typing, 6, func() {}); got != nil {
		t.Errorf("a run without an edit has the tag %v", got)
	}
	b.InsertString(0, "b")
	if n := len(b.undo); n != 7 {
		t.Errorf("%d undo steps, want 7", n)
	}
	b.UndoLimit = 1
	typing(7)
	typing(8)
	if got := undojoin.Tag(b, false); got != 7 || len(b.undo) != 1 {
		t.Errorf("with one step kept: tag %v, %d steps", got, len(b.undo))
	}
}

// TestTypeOver types over text at several places: one undo step with one
// change for each place, which gives the text when made on the one before.
func TestTypeOver(t *testing.T) {
	b := NewString("red 1\nred 2\n")
	b.MergeTyping = true
	undojoin.Run(b, undojoin.Typing, nil, func() {
		b.Apply([]Edit{{Off: 0, Len: 3, Text: []byte("b")}, {Off: 6, Len: 3, Text: []byte("b")}})
	})
	undojoin.Run(b, undojoin.Typing, nil, func() {
		b.Apply([]Edit{{Off: 1, Text: []byte("lue")}, {Off: 5, Text: []byte("lue")}})
	})
	if got := b.String(); got != "blue 1\nblue 2\n" {
		t.Fatalf("typed: %q", got)
	}
	b.Undo()
	if got := b.String(); got != "red 1\nred 2\n" || b.CanUndo() {
		t.Fatalf("undo: %q", got)
	}
	cs := b.Redo()
	if len(cs) != 2 || cs[0].Removed != 3 || cs[0].Inserted != 4 || cs[1].Off != 7 || cs[1].Inserted != 4 {
		t.Errorf("changes: %+v", cs)
	}

	// A line break ends the run, as in other typing.
	b = NewString("red")
	b.MergeTyping = true
	undojoin.Type(b, 0, 3, "a\n")
	b.InsertString(2, "b")
	b.Undo()
	if got := b.String(); got != "a\n" {
		t.Errorf("undo after a line break: %q", got)
	}
}
