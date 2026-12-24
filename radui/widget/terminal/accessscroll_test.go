package terminal

import (
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// A terminal says how far its scrollback is scrolled, and ScrollTo
// moves it (radgo #65).
func TestAccessScrollback(t *testing.T) {
	v, h, p := newViewH(t)
	feed(t, h, p, v, strings.Repeat("line\r\n", 200))
	node := func() *a11y.Node {
		for _, n := range h.Tree().Nodes {
			if n.Role == a11y.RoleTerminal {
				return n
			}
		}
		t.Fatal("no terminal node")
		return nil
	}
	n := node()
	if want := a11y.KindsOf(a11y.SetText, a11y.InsertText, a11y.DeleteText, a11y.SetSelection); n.Refuses != want {
		t.Errorf("refuses %b, want %b", n.Refuses, want)
	}
	s := n.Scroll
	if s == nil || s.ContentH <= s.ViewH || s.Y != s.ContentH-s.ViewH || s.ContentW != s.ViewW || s.Step <= 0 {
		t.Fatalf("at the end: %+v", s)
	}
	h.Root().HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollTo, Y: 0})
	h.Frame()
	if got := node().Scroll.Y; got != 0 {
		t.Fatalf("Y = %v", got)
	}
	for range 2 {
		h.Root().HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollBy, Y: 2 * s.Step})
	}
	h.Root().HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollTo, X: 5, Y: math.NaN()})
	h.Frame()
	if got := node().Scroll.Y; math.Abs(got-4*s.Step) > 1 {
		t.Fatalf("Y = %v after four lines of %v", got, s.Step)
	}
}
