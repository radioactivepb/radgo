package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/window"
)

func TestReducedMotionSources(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	if r.ReducedMotion() {
		t.Fatal("reduced with nothing set")
	}
	r.ReduceMotion = true
	if !r.ReducedMotion() {
		t.Fatal("app setting ignored")
	}
	r.ReduceMotion = false
	// The desktop's request applies with FollowSystem off too.
	r.SetFollowSystem(false)
	r.Handle(window.AppearanceEvent{ReduceMotion: true})
	if !r.ReducedMotion() {
		t.Fatal("desktop setting ignored")
	}
	r.Handle(window.AppearanceEvent{})
	if r.ReducedMotion() {
		t.Fatal("desktop setting stuck")
	}
}

func TestReducedMotionTween(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	now := animTestClock(r)
	r.Handle(window.AppearanceEvent{ReduceMotion: true})
	var got []float64
	r.Tween(time.Second, nil, func(v float64) { got = append(got, v) })
	if len(got) != 1 || got[0] != 1 || len(r.anims) != 0 {
		t.Fatalf("reduced: %v, %d anims", got, len(r.anims))
	}

	// Becoming reduced mid-way ends a running Tween at its last value.
	r.Handle(window.AppearanceEvent{})
	got = nil
	r.Tween(time.Second, Linear, func(v float64) { got = append(got, v) })
	*now = now.Add(100 * time.Millisecond)
	r.Frame()
	r.ReduceMotion = true
	*now = now.Add(16 * time.Millisecond)
	r.Frame()
	if len(got) != 2 || got[1] != 1 || len(r.anims) != 0 {
		t.Fatalf("reduced mid-way: %v, %d anims", got, len(r.anims))
	}
}

func TestReducedMotionTransitions(t *testing.T) {
	body := &animSwatch{}
	x := NewExpander("Section", body)
	red, blue := &animSwatch{}, &animSwatch{}
	tabs := NewTabs().AddTab("A", red).AddTab("B", blue)
	r, _ := newTestRoot(t, 300, 300, Column(x, tabs))
	animTestClock(r)
	r.Transitions, r.ReduceMotion = true, true
	x.SetExpanded(true)
	tabs.Select(1)
	r.ShowToast(Toast{Text: "Saved"})
	card := r.toasts.Children()[0].(*toastCard)
	if x.reveal != 1 || x.clip || blue.fade != 0 || card.fade != 0 || card.shift.Y != 0 || len(r.anims) != 0 {
		t.Fatalf("transitions ran under reduced motion: reveal %v clip %v fade %v toast %v %v, %d anims",
			x.reveal, x.clip, blue.fade, card.fade, card.shift, len(r.anims))
	}
}

func TestReducedMotionScrollJumps(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		col := Column()
		for range 100 {
			col.Add(NewLabel("row"))
		}
		sv := NewScrollView(col)
		r, _ := newTestRoot(t, 200, 200, sv)
		animTestClock(r)
		r.ReduceMotion = reduced
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 50, Y: 50})
		r.Handle(window.ScrollEvent{DY: 5, X: 50, Y: 50})
		if glides := len(r.anims) != 0; glides == reduced {
			t.Fatalf("reduced %v: glides %v", reduced, glides)
		}
		if reduced && sv.s.off.Y == 0 {
			t.Fatal("did not scroll")
		}
	}
}

func TestReducedMotionAnimatedImage(t *testing.T) {
	g := newAnimImgRig(t, 0, nil)
	g.r.Handle(window.AppearanceEvent{ReduceMotion: true})
	for range 5 {
		g.step(100 * time.Millisecond)
	}
	if f := g.frame(t); f != 0 {
		t.Fatalf("advanced under reduced motion: frame %d", f)
	}
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("paused animation keeps the loop awake: Deadline %v", d)
	}
	g.r.Handle(window.AppearanceEvent{})
	g.step(0) // repaints everything, which starts the frame timer
	g.step(100 * time.Millisecond)
	if f := g.frame(t); f != 1 {
		t.Fatalf("after reduced motion ended: frame %d, want 1", f)
	}
}
