package widget

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// segmentedRoot shows s at its natural size and returns the root.
func segmentedRoot(t *testing.T, s Widget, rtl bool) (*Root, *testHost) {
	r, h := newTestRoot(t, 400, 80, Column(Row(s).WithAlign(AlignStart)))
	if rtl {
		r.SetDirection(DirRTL)
		r.Layout()
	}
	return r, h
}

func TestSegmentedSelect(t *testing.T) {
	var got []int
	s := NewSegmentedControl(func(i int) { got = append(got, i) }, "Light", "Dark", "System")
	if s.Len() != 3 || s.Selected() != 0 || s.SegmentLabel(1) != "Dark" {
		t.Fatalf("new: len %d sel %d", s.Len(), s.Selected())
	}
	s.Select(2)
	s.Select(7)  // ignored
	s.Select(-2) // ignored
	if s.Selected() != 2 || len(got) != 0 {
		t.Errorf("Select: sel %d, OnChange %v", s.Selected(), got)
	}
	s.Select(-1)
	if s.Selected() != -1 {
		t.Errorf("Select(-1): %d", s.Selected())
	}
	if e := NewSegmentedControl(nil); e.Selected() != -1 || e.Len() != 0 {
		t.Errorf("empty control: sel %d len %d", e.Selected(), e.Len())
	}
	var zero SegmentedControl
	if zero.Selected() != 0 || zero.Len() != 0 {
		t.Errorf("zero control: sel %d", zero.Selected())
	}
}

func TestSegmentedLayoutAndClick(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		var got []int
		s := NewSegmentedControl(func(i int) { got = append(got, i) }, "A", "Longer label", "C")
		r, _ := segmentedRoot(t, s, rtl)
		ns := MeasureChild(s, Constraints{MaxW: Inf, MaxH: Inf})
		if ns.H != r.theme.ControlHeight {
			t.Errorf("rtl %v: height %v, want %v", rtl, ns.H, r.theme.ControlHeight)
		}
		w0, w1 := s.segRect(0).W, s.segRect(1).W
		if math.Abs(w0-w1) > 0.01 || w1 < s.layout(1).Width {
			t.Errorf("rtl %v: segments %v and %v wide", rtl, w0, w1)
		}
		// Segment 0 is at the start edge.
		if first, last := s.segRect(0).X, s.segRect(2).X; (first < last) == rtl {
			t.Errorf("rtl %v: segment 0 at %v, segment 2 at %v", rtl, first, last)
		}
		clickIn(r, s, s.segRect(2))
		clickIn(r, s, s.segRect(2)) // already selected: no OnChange
		clickIn(r, s, s.segRect(1))
		if s.Selected() != 1 || len(got) != 2 || got[0] != 2 || got[1] != 1 {
			t.Errorf("rtl %v: after clicks sel %d, OnChange %v", rtl, s.Selected(), got)
		}
		s.SetDisabled(true)
		clickIn(r, s, s.segRect(0))
		if s.Selected() != 1 {
			t.Errorf("rtl %v: a disabled control changed to %d", rtl, s.Selected())
		}
	}
}

func TestSegmentedKeys(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		var got []int
		s := NewSegmentedControl(func(i int) { got = append(got, i) }, "A", "B", "C")
		r, _ := segmentedRoot(t, s, rtl)
		s.Focus()
		next, prev := window.KeyRight, window.KeyLeft
		if rtl {
			next, prev = prev, next
		}
		press(r, next, 0)
		press(r, next, 0)
		press(r, next, 0) // at the end: no wrap
		if s.Selected() != 2 {
			t.Errorf("rtl %v: after next x3 sel %d", rtl, s.Selected())
		}
		press(r, prev, 0)
		press(r, window.KeyHome, 0)
		press(r, window.KeyEnd, 0)
		press(r, window.KeyEnd, 0)
		want := []int{1, 2, 1, 0, 2}
		if len(got) != len(want) {
			t.Fatalf("rtl %v: OnChange %v, want %v", rtl, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("rtl %v: OnChange %v, want %v", rtl, got, want)
				break
			}
		}
		press(r, window.KeyLeft, window.ModShift)
		if s.Selected() != 2 {
			t.Errorf("rtl %v: Shift+arrow changed the selection to %d", rtl, s.Selected())
		}
	}
}

func TestSegmentedPaint(t *testing.T) {
	s := NewSegmentedControl(nil, "One", "Two")
	r, h := segmentedRoot(t, s, false)
	th := r.theme
	s.Select(1)
	r.Layout()
	fb := frameOf(r, h)
	o := s.WindowRect()
	at := func(seg int) gfx.Color {
		sr := s.segRect(seg)
		return pixelAt(fb, o.X+sr.X+4, o.Y+sr.Y+sr.H/2)
	}
	if c := at(1); colorDist(c, th.Control) > 6 {
		t.Errorf("selected segment %v, want control face %v", c, th.Control)
	}
	if c := at(0); colorDist(c, th.Control) < 8 {
		t.Errorf("unselected segment %v looks selected", c)
	}
	snapshot(t, r, "segmented")
}

func TestSegmentedAccess(t *testing.T) {
	s := NewSegmentedControl(nil, "List", "Grid")
	s.SetLabel("View")
	s.Select(1)
	r, _ := segmentedRoot(t, s, false)
	tree := r.AccessTree("w")
	g := find(tree, a11y.RoleGroup, "View")
	list, grid := find(tree, a11y.RoleRadioButton, "List"), find(tree, a11y.RoleRadioButton, "Grid")
	if g == nil || list == nil || grid == nil {
		t.Fatalf("nodes missing:\n%s", dump(tree))
	}
	if list.States&a11y.Checked != 0 || grid.States&a11y.Checked == 0 {
		t.Errorf("checked states: list %v grid %v", list.States, grid.States)
	}
	if !s.AccessRequest(0, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) || s.Selected() != 0 {
		t.Errorf("click request: sel %d", s.Selected())
	}
	if s.AccessRequest(5, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) {
		t.Error("request for a missing segment succeeded")
	}
	s.Focus()
	tree = r.AccessTree("w")
	if n := find(tree, a11y.RoleRadioButton, "List"); n == nil || n.States&a11y.Focused == 0 {
		t.Errorf("selected segment not focused:\n%s", dump(tree))
	}
}

// A click at the track's very ends, in its inset, picks the end segment
// there: the first at the start edge, the last at the end edge.
func TestSegmentedClickEnds(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		s := NewSegmentedControl(nil, "A", "B", "C")
		r, _ := segmentedRoot(t, s, rtl)
		o := s.WidgetBase().WindowRect()
		y := o.Y + o.H/2
		left, right := 0, 2
		if rtl {
			left, right = 2, 0
		}
		s.Select(1)
		click(r, o.X+1, y)
		if s.Selected() != left {
			t.Errorf("rtl %v: click at x=1 selected %d, want %d", rtl, s.Selected(), left)
		}
		s.Select(1)
		click(r, o.X+o.W-1, y)
		if s.Selected() != right {
			t.Errorf("rtl %v: click at x=W-1 selected %d, want %d", rtl, s.Selected(), right)
		}
	}
}

// A disabled segment (#629) takes no press, the keys pass over it and
// assistive technologies see it as disabled.
func TestSegmentedDisabledSegment(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		var got []int
		s := NewSegmentedControl(func(i int) { got = append(got, i) }, "A", "B", "C", "D")
		s.SetLabel("Page")
		s.SetSegmentDisabled(1, true)
		s.SetSegmentDisabled(3, true)
		if !s.SegmentDisabled(1) || s.SegmentDisabled(2) {
			t.Fatalf("SegmentDisabled: %v %v", s.SegmentDisabled(1), s.SegmentDisabled(2))
		}
		r, _ := segmentedRoot(t, s, rtl)
		s.Focus()
		next, prev := window.KeyRight, window.KeyLeft
		if rtl {
			next, prev = prev, next
		}
		check := func(what string, want int) {
			t.Helper()
			if s.Selected() != want {
				t.Errorf("rtl %v: %s selected %d, want %d", rtl, what, s.Selected(), want)
			}
		}
		press(r, next, 0)
		check("next over a disabled segment", 2)
		press(r, next, 0)
		check("next before a disabled end", 2)
		press(r, prev, 0)
		check("previous", 0)
		press(r, window.KeyEnd, 0)
		check("End", 2)
		press(r, window.KeyHome, 0)
		check("Home", 0)

		o, sr := s.WidgetBase().WindowRect(), s.segRect(1)
		click(r, o.X+sr.X+sr.W/2, o.Y+sr.Y+sr.H/2)
		check("a click on a disabled segment", 0)

		tree := r.AccessTree("w")
		b, c := find(tree, a11y.RoleRadioButton, "B"), find(tree, a11y.RoleRadioButton, "C")
		if b == nil || c == nil {
			t.Fatalf("nodes missing:\n%s", dump(tree))
		}
		if b.States&a11y.Disabled == 0 || len(b.Actions) != 0 {
			t.Errorf("disabled segment's node: states %v, actions %v", b.States, b.Actions)
		}
		if c.States&a11y.Disabled != 0 || len(c.Actions) == 0 {
			t.Errorf("enabled segment's node: states %v, actions %v", c.States, c.Actions)
		}
		if s.AccessRequest(1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) || s.Selected() != 0 {
			t.Errorf("rtl %v: an assistive technology selected a disabled segment (%d)", rtl, s.Selected())
		}

		// The app may still select one; the keys leave it either way.
		n := len(got)
		s.Select(1)
		check("Select", 1)
		if len(got) != n {
			t.Errorf("Select called OnChange: %v", got)
		}
		press(r, next, 0)
		check("next from a disabled segment", 2)
		s.Select(3)
		press(r, next, 0)
		check("next from a disabled last segment", 3)
		press(r, prev, 0)
		check("previous from a disabled segment", 2)
		s.Select(-1)
		s.SetSegmentDisabled(0, true)
		press(r, prev, 0)
		check("a key with no selection", 2)

		// With every segment disabled, keys change nothing.
		s.SetSegmentDisabled(2, true)
		n = len(got)
		for _, k := range []window.Key{next, prev, window.KeyHome, window.KeyEnd} {
			press(r, k, 0)
		}
		if s.Selected() != 2 || len(got) != n {
			t.Errorf("rtl %v: all disabled: selected %d, OnChange %v", rtl, s.Selected(), got[n:])
		}
		s.SetSegmentDisabled(1, false)
		press(r, prev, 0)
		check("previous to a segment enabled again", 1)
	}
}
