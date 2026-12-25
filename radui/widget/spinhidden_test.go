package widget

import (
	"testing"
	"time"
)

// spinStep draws n frames, 16 ms apart, on r's test clock.
func spinStep(r *Root, now *time.Time, n int) {
	for range n {
		*now = now.Add(16 * time.Millisecond)
		r.Frame()
	}
}

// A Spinner stops asking for frames while it, or a widget around it, is
// hidden, and goes on when it is shown again (#432).
func TestSpinnerHiddenAndShown(t *testing.T) {
	alone, inBox := NewSpinner(), NewSpinner()
	onPage, asPage := NewSpinner(), NewSpinner()
	box := Column(inBox)
	tabs := NewTabs()
	tabs.AddTab("first", NewLabel("x"))
	tabs.AddTab("in a box", Column(onPage))
	tabs.AddTab("itself", asPage)
	for _, c := range []struct {
		name       string
		content    Widget
		sp         *Spinner
		hide, show func()
	}{
		{"itself", Column(alone), alone,
			func() { alone.SetHidden(true) }, func() { alone.SetHidden(false) }},
		{"a widget around it", Column(box), inBox,
			func() { box.SetHidden(true) }, func() { box.SetHidden(false) }},
		{"a tab page", tabs, onPage,
			func() { tabs.Select(0) }, func() { tabs.Select(1) }},
		{"the tab page itself", tabs, asPage,
			func() { tabs.Select(0) }, func() { tabs.Select(2) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := newTestRoot(t, 200, 200, c.content)
			defer r.SetContent(nil)
			now := time.Unix(1000, 0)
			r.clock = func() time.Time { return now }
			c.show()
			spinStep(r, &now, 3)
			for round := range 2 {
				c.hide()
				spinStep(r, &now, 3)
				if d := r.Deadline(); d == 0 {
					t.Fatalf("round %d: a hidden spinner asks for frames", round)
				}
				c.show()
				spinStep(r, &now, 2)
				before := c.sp.phase
				spinStep(r, &now, 2)
				if c.sp.phase == before || r.Deadline() != 0 {
					t.Fatalf("round %d: shown again, the spinner stays still", round)
				}
				if len(r.anims) != 1 {
					t.Fatalf("round %d: %d animations, want 1", round, len(r.anims))
				}
			}
		})
	}
}

// A Spinner or an indeterminate ProgressBar moved to another Root before
// the old one drew a frame goes on there.
func TestBusyWidgetsMovedToAnotherRoot(t *testing.T) {
	sp, bar := NewSpinner(), NewProgressBar(0)
	bar.SetValue(-1) // indeterminate
	col := Column(sp, bar)
	old, _ := newTestRoot(t, 200, 200, col)
	now := time.Unix(1000, 0)
	old.clock = func() time.Time { return now }
	spinStep(old, &now, 3)
	// The old Root draws no frame in between, as that of a closed window.
	old.SetContent(nil)
	r, _ := newTestRoot(t, 200, 200, col)
	r.clock = old.clock
	spinStep(r, &now, 2)
	p, q := sp.phase, bar.phase
	spinStep(r, &now, 2)
	if sp.phase == p {
		t.Error("the spinner stays still")
	}
	if bar.phase == q {
		t.Error("the progress bar stays still")
	}
	// The old Root's frames leave the new animations alone.
	spinStep(old, &now, 2)
	p, q = sp.phase, bar.phase
	spinStep(r, &now, 2)
	if sp.phase == p || bar.phase == q || len(r.anims) != 2 {
		t.Errorf("after the old Root's frames: %d animations", len(r.anims))
	}
}
