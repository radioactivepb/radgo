package widget

import (
	"math"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// TweenRepeat plays its passes one after the other, every second one
// backwards with Reverse, and ends on the value of the last pass.
func TestTweenRepeat(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for _, tc := range []struct {
		name string
		rep  Repeat
		want []float64 // a frame every 40 ms, passes of 100 ms
	}{
		{"once", Repeat{}, []float64{.4, .8, 1}},
		{"three", Repeat{Times: 3}, []float64{.4, .8, .2, .6, 0, .4, .8, 1}},
		{"there and back", Repeat{Times: 2, Reverse: true}, []float64{.4, .8, .8, .4, 0}},
		{"three, reversing", Repeat{Times: 3, Reverse: true}, []float64{.4, .8, .8, .4, 0, .4, .8, 1}},
	} {
		r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
		now := animTestClock(r)
		var got []float64
		r.TweenRepeat(100*time.Millisecond, Linear, tc.rep, func(v float64) { got = append(got, v) })
		for range 12 {
			*now = now.Add(40 * time.Millisecond)
			r.Frame()
		}
		if !slices.EqualFunc(got, tc.want, near) || len(r.anims) != 0 {
			t.Errorf("%s: %v (%d left), want %v", tc.name, got, len(r.anims), tc.want)
		}
	}
}

// An endless animation runs until stopped, and with reduced motion is
// not played: fn gets where it rests.
func TestTweenRepeatForever(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	now := animTestClock(r)
	var got []float64
	fn := func(v float64) { got = append(got, v) }
	stop := r.TweenRepeat(100*time.Millisecond, Linear, Repeat{Times: RepeatForever}, fn)
	for range 100 {
		*now = now.Add(40 * time.Millisecond)
		r.Frame()
	}
	if len(got) != 100 || len(r.anims) != 1 {
		t.Fatalf("%d calls, %d animations, want 100 and 1", len(got), len(r.anims))
	}
	stop()
	*now = now.Add(40 * time.Millisecond)
	r.Frame()
	if len(got) != 100 || len(r.anims) != 0 {
		t.Fatalf("after stop: %d calls, %d animations", len(got), len(r.anims))
	}

	// Becoming reduced mid-way ends it.
	got = nil
	r.TweenRepeat(time.Second, Linear, Repeat{Times: RepeatForever, Reverse: true}, fn)
	*now = now.Add(100 * time.Millisecond)
	r.Frame()
	r.Handle(window.AppearanceEvent{ReduceMotion: true})
	*now = now.Add(100 * time.Millisecond)
	r.Frame()
	if len(got) != 2 || got[1] != 0 || len(r.anims) != 0 {
		t.Fatalf("reduced mid-way: %v, %d animations", got, len(r.anims))
	}

	// Reduced from the start, or no duration: one call, at once.
	for _, tc := range []struct {
		rep  Repeat
		want float64
	}{
		{Repeat{Times: RepeatForever}, 0},
		{Repeat{Times: 2, Reverse: true}, 0},
		{Repeat{Times: 3, Reverse: true}, 1},
		{Repeat{Times: 2}, 1},
	} {
		got = nil
		r.TweenRepeat(time.Second, nil, tc.rep, fn)
		if len(got) != 1 || got[0] != tc.want || len(r.anims) != 0 {
			t.Errorf("reduced, %+v: %v, want %v", tc.rep, got, tc.want)
		}
	}
	r.Handle(window.AppearanceEvent{})
	got = nil
	r.TweenRepeat(0, nil, Repeat{Times: RepeatForever}, fn)
	if len(got) != 1 || got[0] != 0 || len(r.anims) != 0 {
		t.Errorf("no duration: %v", got)
	}
}
