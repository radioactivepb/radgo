package window

import (
	"math"
	"testing"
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
		{"negative offsets", TextInputSpec{CaretX: -4, CaretY: -2, CaretW: 1, CaretH: 10}, 2, r4{-8, -4, -6, 16}},
	} {
		l, tp, r, b := imeCaretRect(&c.spec, c.scale)
		if got := (r4{l, tp, r, b}); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	// Absurd values clamp instead of wrapping.
	l, tp, r, b := imeCaretRect(&TextInputSpec{CaretX: math.Inf(1), CaretY: math.NaN(), CaretH: 1e300}, 1)
	if r <= l || b <= tp || l < 0 {
		t.Errorf("huge caret: %d %d %d %d", l, tp, r, b)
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

func TestIMECommitEvent(t *testing.T) {
	ev := imeCommitEvent(nil, "日本語")
	if ev.Commit != "日本語" || ev.Preedit != "" || ev.CursorBegin != -1 || ev.CursorEnd != -1 {
		t.Errorf("got %+v", ev)
	}
}
