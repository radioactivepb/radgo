package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/window"
)

// An animation started from inside an animation callback must run.
func TestAnimateFromAnimation(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	started, ran := false, 0
	r.Animate(func(time.Time) bool {
		if !started {
			started = true
			r.Animate(func(time.Time) bool { ran++; return ran < 3 })
		}
		return false
	})
	for i := 0; i < 5; i++ {
		r.runAnims(time.Now())
	}
	if ran != 3 {
		t.Fatalf("inner animation ran %d times, want 3", ran)
	}
	if len(r.anims) != 0 {
		t.Fatalf("%d animations left registered", len(r.anims))
	}
}

// Spinners attached to list rows while the wheel glide runs keep spinning.
func TestSpinnerRowDuringGlide(t *testing.T) {
	l := NewList(1000, nil)
	l.RowHeight = 30
	l.Row = func(i int, reuse Widget) Widget { return NewSpinner() }
	r, _ := newTestRoot(t, 300, 300, l)
	now := time.Now()
	r.clock = func() time.Time { return now }
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 50, Y: 50})
	r.Handle(window.ScrollEvent{DY: 5, X: 50, Y: 50})
	for i := 0; i < 30; i++ {
		now = now.Add(16 * time.Millisecond)
		r.runAnims(now)
	}
	if l.s.off.Y == 0 {
		t.Fatal("did not scroll")
	}
	spinning := 0
	for _, w := range l.rows {
		if w.(*Spinner).stop != nil {
			spinning++
		}
	}
	if len(r.anims) < spinning {
		t.Fatalf("%d spinners think they animate but only %d animations are registered", spinning, len(r.anims))
	}
}
