package window

import (
	"math"
	"testing"
	"unsafe"
)

func TestIMECaretRect(t *testing.T) {
	type r4 [4]int32
	for _, c := range []struct {
		name  string
		spec  TextInputSpec
		scale float64
		want  r4
	}{
		{"1x", TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16}, 1, r4{10, 20, 11, 36}},
		{"150%", TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16}, 1.5, r4{15, 30, 17, 54}},
		{"125% rounds", TextInputSpec{CaretX: 3, CaretY: 5, CaretW: 1, CaretH: 15}, 1.25, r4{4, 6, 5, 25}},
		{"zero size grows to a pixel", TextInputSpec{CaretX: 7, CaretY: 8}, 2, r4{14, 16, 15, 17}},
		{"zero scale reads as 1", TextInputSpec{CaretX: 7, CaretY: 8, CaretW: 2, CaretH: 3}, 0, r4{7, 8, 9, 11}},
		{"NaN scale reads as 1", TextInputSpec{CaretX: 7, CaretY: 8, CaretW: 2, CaretH: 3}, math.NaN(), r4{7, 8, 9, 11}},
		{"Inf scale reads as 1", TextInputSpec{CaretX: 7, CaretY: 8, CaretW: 2, CaretH: 3}, math.Inf(1), r4{7, 8, 9, 11}},
		{"negative offsets", TextInputSpec{CaretX: -4, CaretY: -2, CaretW: 1, CaretH: 10}, 2, r4{-8, -4, -6, 16}},
	} {
		l, tp, r, b := imeCaretRect(&c.spec, c.scale)
		if got := (r4{l, tp, r, b}); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	// Absurd values clamp instead of wrapping, and the size stays positive.
	for _, sp := range []TextInputSpec{
		{CaretX: math.Inf(1), CaretY: math.NaN(), CaretH: 1e300},
		{CaretX: math.Inf(-1), CaretY: -1e300, CaretW: math.Inf(1), CaretH: math.Inf(1)},
	} {
		l, tp, r, b := imeCaretRect(&sp, 1)
		if r <= l || b <= tp || r-l < 0 || b-tp < 0 {
			t.Errorf("caret %+v: %d %d %d %d", sp, l, tp, r, b)
		}
	}
}

func TestIMECompEvent(t *testing.T) {
	w := &Window{}
	for _, c := range []struct {
		name string
		in   imeComp
		want IMEEvent
	}{
		{
			"preedit with cursor",
			imeComp{flags: gcsCompStr | gcsCursorPos, comp: "にほん", cursor: 2},
			IMEEvent{Preedit: "にほん", CursorBegin: 6, CursorEnd: 6},
		},
		{
			"preedit without cursor puts it at the end",
			imeComp{flags: gcsCompStr, comp: "nihon", cursor: -1},
			IMEEvent{Preedit: "nihon", CursorBegin: 5, CursorEnd: 5},
		},
		{
			"cursor counts UTF-16 units: a surrogate pair is two",
			imeComp{flags: gcsCompStr | gcsCursorPos, comp: "𠀋a", cursor: 2},
			IMEEvent{Preedit: "𠀋a", CursorBegin: 4, CursorEnd: 4},
		},
		{
			"cursor past the end clamps",
			imeComp{flags: gcsCompStr | gcsCursorPos, comp: "你好", cursor: 9},
			IMEEvent{Preedit: "你好", CursorBegin: 6, CursorEnd: 6},
		},
		{
			"commit alone ends the preedit",
			imeComp{flags: gcsResultStr, result: "日本", cursor: -1},
			IMEEvent{Commit: "日本", CursorBegin: -1, CursorEnd: -1},
		},
		{
			"commit and a new composition in one message",
			imeComp{flags: gcsResultStr | gcsCompStr | gcsCursorPos, result: "日本", comp: "ご", cursor: 1},
			IMEEvent{Commit: "日本", Preedit: "ご", CursorBegin: 3, CursorEnd: 3},
		},
		{
			"lParam 0 is a cancel",
			imeComp{cursor: -1},
			IMEEvent{CursorBegin: -1, CursorEnd: -1},
		},
		{
			"empty composition string is a cancel",
			imeComp{flags: gcsCompStr | gcsCursorPos, cursor: 0},
			IMEEvent{CursorBegin: -1, CursorEnd: -1},
		},
		{
			"strings without their flag are ignored",
			imeComp{flags: 0, result: "x", comp: "y"},
			IMEEvent{CursorBegin: -1, CursorEnd: -1},
		},
	} {
		c.want.Window = w
		if got := imeCompEvent(w, c.in); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

// The Windows backend sends an IMEEvent only when it changes something,
// and a click commits the shown composition exactly once: the empty
// composition the cancel after it sends is dropped.
func TestIMETrack(t *testing.T) {
	w := &Window{}
	var tr imeTrack
	end := IMEEvent{Window: w, CursorBegin: -1, CursorEnd: -1}
	if tr.send(end) {
		t.Error("an empty event with nothing showing was sent")
	}
	if _, ok := tr.commitShown(w); ok {
		t.Error("a click with nothing composed committed")
	}
	if !tr.send(IMEEvent{Window: w, Preedit: "にほん", CursorBegin: 9, CursorEnd: 9}) {
		t.Fatal("a preedit was dropped")
	}
	ev, ok := tr.commitShown(w)
	if !ok || ev.Commit != "にほん" || ev.Preedit != "" || ev.CursorBegin != -1 || ev.CursorEnd != -1 || ev.Window != w {
		t.Fatalf("commitShown = %+v, %v", ev, ok)
	}
	if tr.send(end) {
		t.Error("the cancel after a click commit was sent")
	}
	if _, ok := tr.commitShown(w); ok {
		t.Error("a second click committed again")
	}
	// A commit ends the preedit; the WM_IME_ENDCOMPOSITION after it is dropped.
	tr.send(IMEEvent{Window: w, Preedit: "ni", CursorBegin: 2, CursorEnd: 2})
	if !tr.send(IMEEvent{Window: w, Commit: "に", CursorBegin: -1, CursorEnd: -1}) {
		t.Error("a commit was dropped")
	}
	if tr.send(end) {
		t.Error("the end after a commit was sent")
	}
	// An input method cancel with a preedit showing clears it.
	tr.send(IMEEvent{Window: w, Preedit: "ni", CursorBegin: 2, CursorEnd: 2})
	if !tr.send(end) {
		t.Error("a cancel with a preedit showing was dropped")
	}
	if tr.preedit != "" {
		t.Errorf("preedit %q after a cancel", tr.preedit)
	}
}

func TestIMECharPositionLayout(t *testing.T) {
	var cp imeCharPosition
	if n := unsafe.Sizeof(cp); n != 36 {
		t.Errorf("IMECHARPOSITION is %d bytes, want 36", n)
	}
	for _, f := range []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"dwCharPos", unsafe.Offsetof(cp.CharPos), 4},
		{"pt", unsafe.Offsetof(cp.PtX), 8},
		{"cLineHeight", unsafe.Offsetof(cp.LineHeight), 16},
		{"rcDocument", unsafe.Offsetof(cp.DocLeft), 20},
	} {
		if f.got != f.want {
			t.Errorf("%s at offset %d, want %d", f.name, f.got, f.want)
		}
	}
}

func TestIMECharPositionAnswer(t *testing.T) {
	short := imeCharPosition{Size: 20}
	if short.answer(1, 2, 3, 4) || short.PtX != 0 {
		t.Error("a short IMECHARPOSITION was filled")
	}
	cp := imeCharPosition{Size: 36, CharPos: 3}
	if !cp.answer(100, 200, 102, 230) {
		t.Fatal("refused")
	}
	want := imeCharPosition{Size: 36, CharPos: 3, PtX: 100, PtY: 200, LineHeight: 30,
		DocLeft: 100, DocTop: 200, DocRight: 102, DocBottom: 230}
	if cp != want {
		t.Errorf("got %+v, want %+v", cp, want)
	}
	flat := imeCharPosition{Size: 36}
	if flat.answer(5, 5, 6, 5); flat.LineHeight != 1 {
		t.Errorf("line height %d, want at least 1", flat.LineHeight)
	}
}
