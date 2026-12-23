package terminal

import (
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
	s := n.Scroll
	if s == nil || s.ContentH <= s.ViewH || s.Y != s.ContentH-s.ViewH || s.ContentW != s.ViewW || s.Step <= 0 {
		t.Fatalf("at the end: %+v", s)
	}
	h.Root().HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.ScrollTo, Y: 0})
	h.Frame()
	if got := node().Scroll.Y; got != 0 {
		t.Fatalf("Y = %v", got)
	}
}
