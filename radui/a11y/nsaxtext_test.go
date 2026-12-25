package a11y

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

func TestAXString(t *testing.T) {
	tx := &Text{Value: "héllo 😀!"} // 😀 is two UTF-16 units, 6 and 7
	for _, c := range []struct {
		r    axRange
		want string
		ok   bool
	}{
		{axRange{0, 1}, "h", true},
		{axRange{1, 1}, "é", true},
		{axRange{2, 3}, "llo", true},
		{axRange{6, 2}, "😀", true},
		{axRange{6, 1}, "😀", true}, // half a pair gives the character
		{axRange{8, 1}, "!", true},
		{axRange{0, 9}, "héllo 😀!", true},
		{axRange{9, 0}, "", true},
		{axRange{3, 0}, "", true},
		{axRange{9, 1}, "", false},
		{axRange{10, 0}, "", false},
		{axRange{0, 10}, "", false},
		{axRange{math.MaxInt, 0}, "", false}, // NSNotFound
		{axRange{1, math.MaxInt}, "", false},
		{axRange{-1, 1}, "", false},
		{axRange{0, -1}, "", false},
	} {
		if got, ok := axString(tx, c.r); got != c.want || ok != c.ok {
			t.Errorf("axString(%v) = %q, %v, want %q, %v", c.r, got, ok, c.want, c.ok)
		}
	}
	if got, ok := axString(&Text{}, axRange{}); got != "" || !ok {
		t.Errorf("empty text: %q, %v", got, ok)
	}
}

func TestAXLineRange(t *testing.T) {
	const s = "one\ntwo é\n"
	laid := &Text{Value: s, Lines: []TextLine{{Start: 0, End: 3}, {Start: 4, End: 8}, {Start: 8, End: 10}, {Start: 11, End: 11}}}
	for i, want := range []axRange{{0, 4}, {4, 4}, {8, 2}, {10, 0}} { // the second line wraps
		if got, ok := axLineRange(laid, i); !ok || got != want {
			t.Errorf("laid out line %d = %v, %v, want %v", i, got, ok, want)
		}
	}
	plain := &Text{Value: s}
	for i, want := range []axRange{{0, 4}, {4, 6}, {10, 0}} {
		if got, ok := axLineRange(plain, i); !ok || got != want {
			t.Errorf("plain line %d = %v, %v, want %v", i, got, ok, want)
		}
	}
	for _, i := range []int{-1, 4, math.MaxInt} {
		if _, ok := axLineRange(laid, i); ok {
			t.Errorf("laid out line %d exists", i)
		}
		if _, ok := axLineRange(plain, i); ok {
			t.Errorf("plain line %d exists", i)
		}
	}
	// The caret's line and the line's range agree, at a soft wrap too.
	for b, want := range map[int]int{0: 0, 3: 0, 4: 1, 7: 1, 8: 2, 10: 2, 11: 3} {
		if got := lineIndex(laid, b); got != want {
			t.Errorf("line of byte %d = %d, want %d", b, got, want)
		}
	}
	if got := lineIndex(plain, 99); got != 2 {
		t.Errorf("line past the end = %d, want 2", got)
	}
}

func TestAXCharRange(t *testing.T) {
	tx := &Text{Value: "a\ne\u0301👨‍👩‍👧z"} // e + accent, a family of 8 units
	for u, want := range map[int]axRange{0: {0, 1}, 1: {1, 1}, 2: {2, 2}, 3: {2, 2}, 4: {4, 8}, 9: {4, 8}, 12: {12, 1}} {
		if got, ok := axCharRange(tx, u); !ok || got != want {
			t.Errorf("character at %d = %v, %v, want %v", u, got, ok, want)
		}
	}
	for _, u := range []int{-1, 13, math.MaxInt} {
		if r, ok := axCharRange(tx, u); ok {
			t.Errorf("character at %d = %v", u, r)
		}
	}
}

func TestAXBounds(t *testing.T) {
	tx := &Text{Value: "abc\nde", Lines: []TextLine{
		{Start: 0, End: 3, Bounds: gfx.Rect{X: 10, Y: 20, W: 30, H: 16}, X: []float64{10, 20, 30, 40}},
		{Start: 4, End: 6, Bounds: gfx.Rect{X: 10, Y: 36, W: 20, H: 16}, X: []float64{10, 20, 30}},
	}}
	for _, c := range []struct {
		r    axRange
		want gfx.Rect
	}{
		{axRange{1, 1}, gfx.Rect{X: 20, Y: 20, W: 10, H: 16}},
		{axRange{1, 0}, gfx.Rect{X: 20, Y: 20, H: 16}},
		{axRange{4, 2}, gfx.Rect{X: 10, Y: 36, W: 20, H: 16}},
		{axRange{2, 3}, gfx.Rect{X: 10, Y: 20, W: 30, H: 32}},
	} {
		if got, ok := axBounds(tx, c.r); !ok || got != c.want {
			t.Errorf("axBounds(%v) = %v, %v, want %v", c.r, got, ok, c.want)
		}
	}
	if _, ok := axBounds(tx, axRange{5, 5}); ok {
		t.Error("a range past the end has bounds")
	}
	if _, ok := axBounds(&Text{Value: "abc"}, axRange{0, 1}); ok {
		t.Error("text that is not laid out has bounds")
	}
}

// Which text an assistive technology may select and replace on macOS,
// and what setting the selected range asks for. A password field takes
// neither, nor has it the methods that read its text.
func TestAXSettable(t *testing.T) {
	text := &Text{Value: "aé😀b"}
	for _, c := range []struct {
		name          string
		n             *Node
		selects, sets bool
	}{
		{"field", &Node{Role: RoleTextField, States: Editable, Text: text}, true, true},
		{"read-only", &Node{Role: RoleTextArea, States: ReadOnly, Text: text}, true, false},
		{"disabled", &Node{Role: RoleTextField, States: Editable | Disabled, Text: text}, false, false},
		{"spin button", &Node{Role: RoleSpinButton, States: Editable, Text: text, Value: &Value{}}, true, false},
		{"terminal", &Node{Role: RoleTerminal, States: Editable, Text: text}, true, false},
		{"terminal that shows a log", &Node{Role: RoleTerminal, States: ReadOnly, Text: text, Refuses: KindsOf(SetSelection)}, false, false},
		{"password", &Node{Role: RolePassword, States: Editable, Text: text}, false, false},
		{"button", &Node{Role: RoleButton}, false, false},
		{"refuses edits", &Node{Role: RoleTextField, States: Editable, Text: text, Refuses: KindsOf(SetText)}, true, false},
		{"refuses selections", &Node{Role: RoleTextField, States: Editable, Text: text, Refuses: KindsOf(SetSelection)}, false, true},
	} {
		if s, v := canSelectText(c.n), canSetText(c.n); s != c.selects || v != c.sets {
			t.Errorf("%s: select %v set %v, want %v %v", c.name, s, v, c.selects, c.sets)
		}
		_, ok := selectRequest(c.n, nil, axRange{1, 1})
		if ok != c.selects {
			t.Errorf("%s: selectRequest %v, want %v", c.name, ok, c.selects)
		}
	}
	// A terminal that refuses selections says that it can have one, or
	// VoiceOver reads no letter at its cursor, and drops the request
	// (radgo #545).
	term := &Node{Role: RoleTerminal, States: Editable, Text: text, Refuses: KindsOf(SetText, InsertText, DeleteText, SetSelection)}
	if s := settableOf(term); !s.selection || s.text {
		t.Errorf("terminal: %+v, want its selection settable and its text not", s)
	}
	if r, ok := selectRequest(term, nil, axRange{1, 1}); ok {
		t.Errorf("a terminal that refuses selections took %+v", r)
	}
	term.States |= Disabled
	if canSelectText(term) {
		t.Error("a disabled terminal's selection is settable")
	}
	f := &Node{ID: 7, Role: RoleTextField, Text: text}
	if r, ok := selectRequest(f, nil, axRange{2, 2}); !ok || r != (Request{Node: 7, Kind: SetSelection, Start: 3, End: 7}) {
		t.Errorf("select the emoji: %+v %v", r, ok)
	}
	if _, ok := selectRequest(f, nil, axRange{4, 9}); ok {
		t.Error("a range past the end was taken")
	}
	asked := "aé" // set, but not in the tree yet
	if r, ok := selectRequest(f, &asked, axRange{2, 0}); !ok || r.Start != 3 || r.End != 3 {
		t.Errorf("select in the text just set: %+v %v", r, ok)
	}
	if _, ok := selectRequest(f, &asked, axRange{2, 2}); ok {
		t.Error("a range of the old text was taken")
	}
	if got := askedText(f, "a\u2028b\r\nc\nd"); got != "a b c d" {
		t.Errorf("a field of one line takes %q", got)
	}
	if got := askedText(&Node{States: Multiline}, "a\r\nb"); got != "a\r\nb" {
		t.Errorf("a text area takes %q", got)
	}
	if _, ok := selectRequest(nil, nil, axRange{}); ok {
		t.Error("a node that is gone took a selection")
	}
	if m := actionMask(&Node{Role: RolePassword, Text: text}); m&axText != 0 {
		t.Error("a password field has the text methods")
	}
}

// Lines may hold only the lines on screen, as a code editor's do: the
// lines are still counted from the start of the text, and a range
// scrolled out of view has no box.
func TestAXPartialLines(t *testing.T) {
	const s = "a\nbb\nccc\ndd\ne\n"
	line := func(start, end int, y float64) TextLine {
		l := TextLine{Start: start, End: end, Bounds: gfx.Rect{Y: y, W: float64(end-start) * 8, H: 10}}
		for i := range end - start + 1 {
			l.X = append(l.X, float64(i*8))
		}
		return l
	}
	view := &Text{Value: s, Lines: []TextLine{line(5, 8, 0), line(9, 11, 10)}}
	// All but the empty line after the last break.
	nearEnd := &Text{Value: s, Lines: []TextLine{line(9, 11, 0), line(12, 13, 10)}}
	plain := &Text{Value: s}
	for _, v := range []*Text{view, nearEnd} {
		for b := range len(s) + 1 {
			if got, want := lineIndex(v, b), lineIndex(plain, b); got != want {
				t.Errorf("line of byte %d = %d, want %d", b, got, want)
			}
		}
		for i := -1; i < 8; i++ {
			got, ok := axLineRange(v, i)
			if want, wok := axLineRange(plain, i); got != want || ok != wok {
				t.Errorf("line %d = %v %v, want %v %v", i, got, ok, want, wok)
			}
		}
	}
	if r, ok := axBounds(nearEnd, axRange{14, 0}); ok {
		t.Errorf("the empty line out of view has the box %v", r)
	}
	for _, c := range []struct {
		r    axRange
		want gfx.Rect
		ok   bool
	}{
		{axRange{0, 1}, gfx.Rect{}, false},
		{axRange{2, 3}, gfx.Rect{}, false},
		{axRange{2, 0}, gfx.Rect{}, false},
		{axRange{12, 0}, gfx.Rect{}, false},
		{axRange{12, 1}, gfx.Rect{}, false},
		{axRange{5, 0}, gfx.Rect{H: 10}, true},
		{axRange{6, 1}, gfx.Rect{X: 8, W: 8, H: 10}, true},
		{axRange{0, 14}, gfx.Rect{W: 24, H: 20}, true}, // the part in view
	} {
		if got, ok := axBounds(view, c.r); ok != c.ok || got != c.want {
			t.Errorf("box of %v = %v %v, want %v %v", c.r, got, ok, c.want, c.ok)
		}
	}
}

// A picture's place is a stretch of its own, in the string's UTF-16
// units, though it has no format (#436).
func TestAXStylesPicture(t *testing.T) {
	const s = "é \ufffc!"
	tx := &Text{Value: s, Runs: []TextRun{{Start: 3, End: 6, Image: 7}}}
	got := axStyles(tx, 0, len(s))
	if len(got) != 1 || got[0].r != (axRange{2, 1}) || got[0].Image != 7 {
		t.Errorf("styles %+v", got)
	}
}

// TestAXStyles: the ranges are in the asked string's UTF-16 units.
func TestAXStyles(t *testing.T) {
	const s = "Title\né😀 bold and here now"
	tx := &Text{Value: s, Runs: []TextRun{
		{Start: 0, End: 5, Heading: 2},
		{Start: 13, End: 17, Attrs: TextBold},
		{Start: 22, End: 26, Link: 100},
	}}
	got := axStyles(tx, 6, len(s))
	if len(got) != 2 || got[0].r != (axRange{4, 4}) || got[0].Attrs != TextBold ||
		got[1].r != (axRange{13, 4}) || got[1].Link != 100 {
		t.Errorf("styles %+v", got)
	}
	got = axStyles(tx, 15, 24) // cuts the bold run and the link
	if len(got) != 2 || got[0].r != (axRange{0, 2}) || got[1].r != (axRange{7, 2}) {
		t.Errorf("styles of a part %+v", got)
	}
}
