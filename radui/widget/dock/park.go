package dock

import (
	"slices"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
)

// A panel whose content is not shown (a background tab, or auto-hidden
// and in) is parked: out of the tree, but held for the window it is in,
// so that content which goes on working there, such as a terminal
// reading a program's output, does. A closed panel's is not.

// park parks the contents of the open panels that are not shown, and
// ends that for those the Dock no longer holds out of its tree. The Dock
// calls it after every change of what is shown.
func (d *Dock) park() {
	home, _ := treehook.WorkRoot(d).(*widget.Root)
	var now []widget.Widget
	for _, p := range d.order {
		c := p.Content
		if c == nil || home == nil {
			continue
		}
		g := d.m.group(p.ID)
		if g == nil {
			continue // closed
		}
		r := d.rootOf(g)
		if r == nil {
			r = home // its window is not open yet
		}
		treehook.Park(c, d, r) // nothing for one that is shown
		now = append(now, c)
	}
	for _, c := range d.parked {
		if !slices.Contains(now, c) {
			d.unpark(c)
		}
	}
	d.parked = now
}

// unpark ends the parking of content c.
func (d *Dock) unpark(c widget.Widget) { treehook.Park(c, d, (*widget.Root)(nil)) }

// unparkAll ends all parking: the Dock left its window.
func (d *Dock) unparkAll() {
	for _, c := range d.parked {
		d.unpark(c)
	}
	d.parked = nil
}
