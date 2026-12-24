package dock

import (
	"fmt"
	"maps"
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
)

// Linked docks. The Docks of a Group hand panels to one another: the
// *Panel leaves one Dock's model and panel list and joins the other's,
// so a panel is in one Dock at a time. Each Dock remembers the panels
// were given to it (own), so it knows which of the ones it holds are on loan,
// and where the ones it lent were (lent).

// Group links the Docks of an app's windows, so that the user can move
// panels between them: by dragging a tab or a group's grip from one Dock
// onto another, or with "Move to <window title>" in a group's menu. Give
// the same *Group to New (Options.Group) for each Dock to link; docks of
// different groups, or of none, refuse each other's panels. The zero
// value is ready to use. Like a Dock it is for the UI goroutine only.
//
// A panel's home is the Dock it was given to with New, AddPanel or
// Options.NewPanel (the last one, if several); in another Dock it is on
// loan. It goes back home, to the place
// it left, when the window of the Dock that has it closes. The home Dock's
// own window may close: the panels it lent stay where the user put them.
// Dock.ResetLayout also calls a Dock's own panels home and sends back
// those on loan to it.
//
// Nothing moves once widget.App.Quit was called, so the layouts saved then
// keep every panel in place. An app that ends when its main window closes
// should call Quit from that window's OnClose: otherwise the windows close
// one by one, and each sends its borrowed panels home first.
//
// A Dock takes a linked Dock's panel only if it has no panel of its own
// or on loan with the same ID, so windows of the same kind, each with a
// panel "outline", keep theirs. A Panel.Document moves only between Docks
// that both have Options.Documents, or neither: closing it means another
// thing in the other. A panel moves with its Modified mark; an
// auto-hidden or floating one arrives docked and pinned, and goes back to
// its strip or window with its home.
//
// Experimental: new in 0.6.
type Group struct {
	docks []*Dock // the members, in the order they joined
	moves int     // counts takeOut's, for handOver.seq
}

// windowTitle returns the title of r's window, and whether the user can
// see it; tests replace it.
var windowTitle = func(r *widget.Root) (string, bool) {
	w := r.Window()
	if w == nil {
		return "", true
	}
	return w.Title(), w.Visible()
}

// windowShut reports whether r's window has closed; tests replace it.
var windowShut = func(r *widget.Root) bool {
	w := r.Window()
	return w != nil && w.Closed()
}

// shut reports whether d's window has closed, whether or not d has been
// told yet: windows that close together, as at a quit, give each other
// nothing.
func (d *Dock) shut() bool {
	return d.gone || d.watched != nil && windowShut(d.watched)
}

// handOver is a panel on its way out of a Dock.
type handOver struct {
	p      *Panel
	at     place // where it was
	closed bool  // it was closed there
	seq    int   // larger for one that left later
	// Its last floating window, and its place inside the window.
	lastWin    *widget.SavedWindow
	lastInside *FloatRect
}

func (g *Group) member(d *Dock) bool { return slices.Contains(g.docks, d) }

// holder returns the member that holds p, or nil.
func (g *Group) holder(p *Panel) *Dock {
	if o := g.lastHolder(p); o != nil && g.member(o) {
		return o
	}
	return nil
}

// lastHolder returns the Dock given g that holds p, a member or one whose
// window closed, or nil.
func (g *Group) lastHolder(p *Panel) *Dock {
	if o := p.in; o != nil && o.group == g && o.panels[p.ID] == p {
		return o
	}
	return nil
}

// homeOf returns the member p was given to last, or nil.
func (g *Group) homeOf(p *Panel) *Dock {
	if h := p.home; h != nil && h.own[p.ID] == p && g.member(h) {
		return h
	}
	return nil
}

// onLoan reports whether a member that is not p's home holds p.
func (g *Group) onLoan(p *Panel) bool {
	o := g.holder(p)
	return o != nil && o.own[p.ID] != p
}

// claim makes d, which was given panels ps, their home, and takes from the
// Docks that had them those d holds: an app may make a window's Dock again
// from the same Panels.
func (d *Dock) claim(ps []*Panel) {
	from := map[*Dock][]string{}
	var had []*Dock
	for _, p := range ps {
		if d.panels[p.ID] != nil {
			if o := d.group.lastHolder(p); o != nil {
				if from[o] == nil {
					had = append(had, o)
				}
				from[o] = append(from[o], p.ID)
			}
			p.in = d
		}
	}
	for _, o := range had {
		o.touched()
		o.takeOut(from[o])
	}
	for _, p := range ps {
		if h := p.home; h != nil && h.group == d.group && h.own[p.ID] == p {
			delete(h.own, p.ID)
			delete(h.lent, p.ID)
		}
		p.home = d
	}
	for _, o := range had {
		o.rebuild()
	}
}

// join adds d, takes back its own panels left in a Dock whose window has
// closed, and gives the docks whose last SetLayout named panels that were
// nowhere yet the chance to take them now.
func (g *Group) join(d *Dock) {
	if g.member(d) {
		return
	}
	g.docks = append(g.docks, d)
	left := map[*Dock][]string{}
	var from []*Dock
	for _, id := range slices.Sorted(maps.Keys(d.own)) {
		o := g.lastHolder(d.own[id])
		if o == nil || o == d || g.member(o) {
			continue
		}
		if left[o] == nil {
			from = append(from, o)
		}
		left[o] = append(left[o], id)
	}
	for _, o := range from {
		d.putBack(o.takeOut(left[o]))
		o.rebuild()
	}
	if len(from) > 0 {
		d.rebuild()
	}
	for _, o := range slices.Clone(g.docks) {
		if o != d {
			o.claimWanted()
		}
	}
}

func (g *Group) leave(d *Dock) {
	g.docks = slices.DeleteFunc(g.docks, func(x *Dock) bool { return x == d })
}

// accepts reports whether d can hold p, which it does not and another Dock
// of its group does.
func (d *Dock) accepts(p *Panel) bool {
	if own := d.own[p.ID]; d.panels[p.ID] != nil || own != nil {
		return own == p
	}
	return !p.Document || p.in.opt.Documents == d.opt.Documents
}

// lentTo returns the linked Dock that holds d's own panel id, or nil when
// d holds it or has none.
func (d *Dock) lentTo(id string) *Dock {
	p := d.own[id]
	if d.group == nil || p == nil || d.panels[id] == p {
		return nil
	}
	return d.group.holder(p)
}

// takeOut removes panels ids, which d holds, from d's model and panel
// list and returns them with where each was. The caller rebuilds d.
func (d *Dock) takeOut(ids []string) []handOver {
	d.syncSizes()
	d.group.moves++
	out := make([]handOver, len(ids))
	var open []string
	for i, id := range ids {
		out[i] = handOver{p: d.panels[id], closed: d.m.closed[id], seq: d.group.moves}
		if g := d.m.group(id); g != nil {
			open = append(open, id)
			d.noteFloat(id)
		}
		if w, ok := d.lastWin[id]; ok {
			out[i].lastWin = &w
		}
		if r, ok := d.lastInside[id]; ok {
			out[i].lastInside = &r
		}
		if out[i].closed {
			out[i].at = d.m.last[id]
		}
	}
	left := d.leaving(ids)
	places := d.m.removeAll(open)
	for i, id := range ids {
		if k := slices.Index(open, id); k >= 0 {
			out[i].at = places[k]
		}
		d.unregister(out[i].p)
		if out[i].p == d.own[id] {
			d.lent[id] = out[i]
		}
	}
	left()
	return out
}

// takeIn adds h's panel to d, in no group: the caller places it.
func (d *Dock) takeIn(h handOver) {
	id := h.p.ID
	delete(d.lent, id) // when it is d's own, it is back
	h.p.in = d
	d.register(h.p)
	delete(d.m.closed, id)
	if h.lastWin != nil {
		d.lastWin[id] = *h.lastWin
	}
	if h.lastInside != nil {
		d.lastInside[id] = *h.lastInside
	}
}

// putBack adds panels to d and places each: where d last had it, when it
// is d's own that comes back, and closed if it was closed where it was or
// there is no room for it. The caller rebuilds d.
func (d *Dock) putBack(hs []handOver) {
	// The last to leave comes back first: the place of one that left
	// before names it, and its own was taken without that one.
	hs = slices.Clone(hs)
	slices.SortStableFunc(hs, func(a, b handOver) int { return d.lent[b.p.ID].seq - d.lent[a.p.ID].seq })
	at := make([]place, len(hs))
	for i, h := range hs {
		if l, ok := d.lent[h.p.ID]; ok && d.own[h.p.ID] == h.p {
			at[i] = l.at
		}
		d.takeIn(h)
	}
	for i, h := range hs {
		if h.closed || !d.m.restore(h.p.ID, at[i]) {
			d.m.closed[h.p.ID] = true
			d.m.last[h.p.ID] = at[i]
		}
	}
}

// foreign returns the panels d has on loan whose own Dock is a member
// that can take them back, by that Dock and in tab order.
func (d *Dock) foreign(skip map[string]bool) (homes []*Dock, ids map[*Dock][]string) {
	ids = map[*Dock][]string{}
	for _, p := range d.order {
		h := d.group.homeOf(p)
		if h == nil || h == d || skip[p.ID] || h.shut() {
			continue
		}
		if ids[h] == nil {
			homes = append(homes, h)
		}
		ids[h] = append(ids[h], p.ID)
	}
	return homes, ids
}

// canTake reports whether panels ids of src may move into d.
func (d *Dock) canTake(src *Dock, ids []string) bool {
	g := d.group
	if g == nil || src == d || src.group != g || !g.member(d) || !g.member(src) || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		p := src.panels[id]
		if p == nil || !d.accepts(p) {
			return false
		}
	}
	return true
}

// takes returns the panels of a drag that may be dropped on d: d's own, or
// a linked Dock's that it can take. One that was removed, moved to
// another window or, in a linked Dock, closed since the drag began stays
// out of it.
func (d *Dock) takes(it *dragItems) []string {
	ids := it.d.present(it.ids)
	if it.d == d {
		return ids
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return !it.d.m.shown(id) })
	if !d.canTake(it.d, ids) {
		return nil
	}
	return ids
}

// hasRoom reports whether d can place p, which it accepts, as putBack
// does: there is room but for a dock at its limits with no group to join.
func (d *Dock) hasRoom(p *Panel) bool {
	at := place{}
	if l, ok := d.lent[p.ID]; ok && d.own[p.ID] == p {
		at = l.at
	}
	return d.m.try([]string{p.ID}, func() bool { return d.m.restore(p.ID, at) })
}

// bring moves panels ids from linked Dock src to t in d, selecting sel,
// and rebuilds both. It reports whether it did: not where d.m.drop would
// refuse them.
func (d *Dock) bring(src *Dock, ids []string, sel string, t target) bool {
	d.syncSizes()
	if !d.canTake(src, ids) || !d.m.takes(ids, sel, t) {
		return false
	}
	for _, h := range src.takeOut(ids) {
		d.takeIn(h)
	}
	d.m.drop(ids, sel, t)
	d.m.settle()
	d.touched()
	src.touched()
	if !slices.Contains(ids, sel) {
		sel = ids[0]
	}
	d.activate(sel)
	src.rebuild()
	d.rebuild()
	return true
}

// userBring is bring for a move the user made: both docks tell the app,
// and said is told msg.
func (d *Dock) userBring(src *Dock, ids []string, sel string, t target, said *Dock, msg string) {
	if d.bring(src, ids, sel, t) {
		d.changed()
		src.changed()
		said.announce(msg)
	}
}

// announceOn tells a screen reader msg; tests replace it.
var announceOn = func(r *widget.Root, msg string) { r.Announce(msg, a11y.Polite) }

func (d *Dock) announce(msg string) {
	if r := d.Root(); r != nil && msg != "" {
		announceOn(r, msg)
	}
}

// menuMove moves panel id of d to linked Dock to, from the group menu:
// where to had it last, else where its default layout puts it or at its
// End. The focus stays in d's window.
func (d *Dock) menuMove(id string, to *Dock) {
	p := d.panels[id]
	if p == nil || d.m.group(id) == nil || !to.canTake(d, []string{id}) || !to.hasRoom(p) {
		return
	}
	title, _ := to.title()
	r := d.Root()
	// The panel left of it in its group, to take the focus after.
	next := ""
	if g := d.m.group(id); len(g.panels) > 1 {
		if i := indexOf(g.panels, id); i > 0 {
			next = g.panels[i-1]
		} else {
			next = g.panels[1]
		}
	}
	had := r != nil && r.Focus() != nil && isIn(r.Focus(), d)
	to.syncSizes()
	to.putBack(d.takeOut([]string{id}))
	d.touched()
	to.touched()
	to.activate(id)
	d.rebuild()
	to.rebuild()
	d.changed()
	to.changed()
	d.announce(fmt.Sprintf(d.str("%s moved to %s"), p.Title, title))
	if had && (r.Focus() == nil || r.Focus().WidgetBase().Root() != r) {
		if g := d.groups[d.m.group(next)]; g != nil && g.Root() == r {
			r.SetFocus(g.tabs)
		} else {
			d.cycleFocus(r, d.roots(), false)
		}
	}
}

// title returns the title of d's window, and whether d is in a window
// the user can see.
func (d *Dock) title() (string, bool) {
	r := d.Root()
	if r == nil || d.shut() {
		return "", false
	}
	t, seen := windowTitle(r)
	if t == "" {
		t = d.str("Another Window")
	}
	return t, seen
}

// linkItems returns the group menu's "Move to <window title>" items
// for panel id: one for each linked Dock in a window that can take it.
func (d *Dock) linkItems(id string) []*widget.MenuItem {
	if d.group == nil {
		return nil
	}
	var items []*widget.MenuItem
	seen := map[string]int{}
	for _, o := range d.group.docks {
		title, ok := o.title()
		if !ok || !o.canTake(d, []string{id}) || !o.hasRoom(d.panels[id]) {
			continue
		}
		label := fmt.Sprintf(d.str("Move to %s"), title)
		if seen[label]++; seen[label] > 1 {
			label = fmt.Sprintf("%s (%d)", label, seen[label])
		}
		items = append(items, &widget.MenuItem{Label: label, Action: func() { d.menuMove(id, o) }})
	}
	if items != nil {
		items = append([]*widget.MenuItem{{Separator: true}}, items...)
	}
	return items
}

// linkAttached joins d to its group, again if it had left, and watches
// for the close of the window of its new Root r.
func (d *Dock) linkAttached(r *widget.Root) {
	if d.group == nil || r == d.watched {
		return
	}
	if d.unwatch != nil {
		d.unwatch()
	}
	d.watched, d.gone = r, false
	d.unwatch = r.AfterClose(func() {
		if d.watched != r {
			return
		}
		d.watched, d.unwatch = nil, nil
		if in := d.Root(); in == nil || in == r { // not moved to another window
			d.windowClosed()
		}
	})
	d.group.join(d)
}

// windowClosed leaves the group as d's window closes, giving back the
// panels on loan to it.
func (d *Dock) windowClosed() {
	g := d.group
	d.gone = true
	d.touched()
	if !g.member(d) {
		return
	}
	homes, ids := d.foreign(nil)
	g.leave(d)
	if len(homes) == 0 {
		return
	}
	var moved []handOver
	for _, h := range homes {
		out := d.takeOut(ids[h])
		h.syncSizes()
		h.putBack(out)
		h.touched()
		moved = append(moved, out...)
	}
	d.rebuild()
	for _, h := range homes {
		h.rebuild()
	}
	d.changed()
	for _, h := range homes {
		h.changed()
	}
	for _, m := range moved {
		if h := g.holder(m.p); h != nil && !m.closed {
			h.announce(fmt.Sprintf(h.str("%s moved back"), m.p.Title))
		}
	}
}

// layoutIDs returns every panel ID l names.
func layoutIDs(l *Layout) []string {
	var ids []string
	add := func(n *Node) bool {
		ids = append(ids, n.Panels...)
		return true
	}
	walkLayout(&l.Root, add)
	for i := range l.Floating {
		walkLayout(&l.Floating[i].Group, add)
	}
	return append(ids, l.Closed...)
}

// setLinkedLayout is SetLayout for a Dock in a Group. Panels of linked
// docks that l names move here, and panels on loan that it does not name
// go back. A panel of d's own that is lent and not named stays there, so
// that the windows of an app can be restored in any order. With create,
// Options.NewPanel makes the ones that are nowhere, and the documents that
// belong to the layout of another Dock (Dock.placed).
func (d *Dock) setLinkedLayout(l Layout, create bool) error {
	if err := check(&l, d.lim); err != nil {
		return err
	}
	g := d.group
	d.syncSizes()
	named := map[string]bool{}
	var sources, homes []*Dock
	from := map[*Dock][]string{}
	taken := map[string]bool{}
	var absent []string
	for _, id := range layoutIDs(&l) {
		if id == "" || len(id) > MaxIDLen || named[id] {
			continue
		}
		named[id] = true
		if d.panels[id] != nil || !g.member(d) {
			continue
		}
		i := slices.IndexFunc(g.docks, func(o *Dock) bool {
			p := o.panels[id]
			return p != nil && d.accepts(p) && (!create || d.own[id] == p || !o.placed[id])
		})
		if i < 0 {
			absent = append(absent, id)
			continue
		}
		src := g.docks[i]
		if from[src] == nil {
			sources = append(sources, src)
		}
		from[src] = append(from[src], id)
		taken[id] = true
	}
	// Nothing changes before it is sure that l fits.
	var made []string
	if create {
		var err error
		if made, err = d.missing(&l, taken); err != nil {
			return err
		}
	}
	if err := d.m.trial(&l, d.lim, append(slices.Sorted(maps.Keys(taken)), made...)); err != nil {
		return err
	}
	if len(made) > 0 {
		d.create(made)
		absent = slices.DeleteFunc(absent, func(id string) bool { return d.panels[id] != nil })
	}
	// Each source's panels leave together, so each remembers its place
	// among the others.
	for _, src := range sources {
		for _, h := range src.takeOut(from[src]) {
			d.takeIn(h)
		}
		if src.wanted != nil {
			// Not to be taken back when src's layout is applied again.
			names := layoutIDs(src.wanted)
			if slices.ContainsFunc(from[src], func(id string) bool { return slices.Contains(names, id) }) {
				src.touched()
			}
		}
	}
	if g.member(d) {
		var ids map[*Dock][]string
		homes, ids = d.foreign(named)
		for _, h := range homes {
			h.syncSizes()
			h.putBack(d.takeOut(ids[h]))
		}
	}
	err := d.m.apply(&l, d.lim) // tried above
	d.m.settle()
	d.touched()
	if len(absent) > 0 {
		kept := cloneLayout(l)
		d.wanted, d.absent = &kept, absent
	}
	d.placed = map[string]bool{}
	for id := range named {
		if d.m.docs[id] {
			d.placed[id] = true
		}
	}
	for _, o := range sources {
		o.rebuild()
	}
	d.rebuildTree(true)
	for _, o := range homes {
		o.rebuild()
	}
	return err
}

// claimWanted applies d's last SetLayout again if a panel it named that
// was nowhere then can be had now. The layout is kept only until the
// user or the app changes d, so this undoes nothing.
func (d *Dock) claimWanted() {
	if d.wanted == nil {
		return
	}
	g := d.group
	there := slices.ContainsFunc(d.absent, func(id string) bool {
		return slices.ContainsFunc(g.docks, func(o *Dock) bool {
			p := o.panels[id]
			return o != d && p != nil && d.accepts(p)
		})
	})
	if there {
		d.setLinkedLayout(*d.wanted, false) // it was accepted before
	}
}

// resetLinked is ResetLayout for a Dock in a Group: d's own panels come
// back from linked docks and the ones on loan to it go back.
func (d *Dock) resetLinked() {
	g := d.group
	d.touched()
	d.syncSizes()
	var others []*Dock
	also := func(o *Dock) {
		if !slices.Contains(others, o) {
			others = append(others, o)
		}
	}
	if g.member(d) {
		for _, o := range g.docks {
			if o == d {
				continue
			}
			var ids []string
			for _, p := range o.order {
				if d.own[p.ID] == p {
					ids = append(ids, p.ID)
				}
			}
			if len(ids) > 0 {
				for _, h := range o.takeOut(ids) {
					d.takeIn(h)
				}
				also(o)
			}
		}
		homes, ids := d.foreign(nil)
		for _, h := range homes {
			h.syncSizes()
			h.putBack(d.takeOut(ids[h]))
			also(h)
		}
	}
	def := cloneLayout(d.def)
	d.m.apply(&def, d.lim) // New made sure that it fits
	// Panels on loan whose own Dock is gone are not in def: keep them
	// shown.
	for _, p := range d.order {
		if d.own[p.ID] != p {
			delete(d.m.closed, p.ID)
		}
	}
	d.m.settle()
	d.rebuildTree(true)
	for _, o := range others {
		o.rebuild()
	}
	for _, o := range others {
		o.changed()
	}
}

// moveAcross is Move for a panel d does not hold.
func (d *Dock) moveAcross(id, next string, side Side) bool {
	t, ok := d.m.beside(next, side)
	return ok && d.bringHere(id, t)
}

// bringHere moves panel id, which d does not hold, to t: one of its own
// that is lent, or else a linked Dock's. It tells that Dock's app.
func (d *Dock) bringHere(id string, t target) bool {
	if d.group == nil {
		return false
	}
	src := d.lentTo(id)
	if src == nil {
		i := slices.IndexFunc(d.group.docks, func(o *Dock) bool {
			p := o.panels[id]
			return p != nil && d.accepts(p)
		})
		if i < 0 {
			return false
		}
		src = d.group.docks[i]
	}
	if !d.bring(src, []string{id}, id, t) {
		return false
	}
	src.changed()
	return true
}

// follow runs fn, which names panel id, on the linked Dock that holds
// d's own panel, telling its app when fn reports a change. ok is false
// when d does not have the panel lent.
func (d *Dock) follow(id string, fn func(*Dock) bool) (done, ok bool) {
	o := d.lentTo(id)
	if o == nil {
		return false, false
	}
	if done = fn(o); done {
		o.changed()
	}
	return done, true
}

// raiseWindow raises d's window, where the platform lets an app do that.
func (d *Dock) raiseWindow() {
	if r := d.Root(); r != nil {
		if w := r.Window(); w != nil && w.Visible() {
			w.Activate("")
		}
	}
}
