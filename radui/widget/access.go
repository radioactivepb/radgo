package widget

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
)

// Accessible widgets describe themselves to assistive technologies.
// Widgets that don't (layout containers, spacers) are left out of the
// accessibility tree and their children take their place.
type Accessible interface {
	// Access fills in c.Node, and adds the widget's parts that are not
	// widgets with c.Virtual. It runs on the UI goroutine while the tree
	// for assistive technologies is built.
	Access(c *AccessContext)
}

// AccessActor widgets carry out assistive technologies' requests: key
// is -1 for the widget itself, or the key of one of its virtual nodes.
// It reports whether it handled the request.
type AccessActor interface {
	// AccessRequest carries out r and reports whether it did. It runs on
	// the UI goroutine.
	AccessRequest(key int, r a11y.Request) bool
}

// AccessContext is what Access fills in.
type AccessContext struct {
	// Node describes the widget. Its ID, bounds and children are set by
	// the root; Base.Label, Base.Tooltip and the focus and enabled
	// states are applied after Access returns.
	Node *a11y.Node

	root     *Root
	origin   gfx.Point // the widget's top left in window coordinates
	clip     gfx.Rect  // the visible area, in window coordinates
	wid      uint64
	virtual  []*a11y.Node
	focusKey int // virtual node that has the focus when the widget does, or -1
	// labelsChild says a child's node carries the widget's Label, Form
	// label and Tooltip (a SpinBox's field), so the widget gets no node
	// of its own for them and the name is not read twice.
	labelsChild bool
	nested      []nestedNode // virtual nodes under other virtual nodes
	// rowOf is the virtual node that a child widget goes under, for the
	// widgets that are a list's rows. The others go under Node.
	rowOf map[Widget]*a11y.Node
}

// nestedNode is a virtual node under another one: a table's cell, under
// its row.
type nestedNode struct{ parent, n *a11y.Node }

// Virtual adds a child node for a part of the widget that is not a
// widget itself (a menu item, a tab, a list row). key identifies it in
// AccessRequest and must stay the same for the same part; bounds are in
// the widget's coordinates. It returns the node to fill in.
func (c *AccessContext) Virtual(key int, bounds gfx.Rect) *a11y.Node {
	n := &a11y.Node{ID: c.virtualID(key), Bounds: moved(bounds, c.origin.X, c.origin.Y)}
	c.virtual = append(c.virtual, n)
	return n
}

// virtualID is the ID of the node Virtual makes for key.
func (c *AccessContext) virtualID(key int) uint64 { return c.wid | uint64(uint32(key+1)) }

// FocusVirtual says that when the widget has the keyboard focus, the
// virtual node key is what is focused (the hovered menu item, the
// list's cursor row).
func (c *AccessContext) FocusVirtual(key int) { c.focusKey = key }

const accessWindowID = 1

func (r *Root) accessIDOf(w Widget) uint64 {
	b := w.WidgetBase()
	if b.aid == 0 {
		b.aid = lastAID.Add(1)
	}
	return uint64(b.aid) << 32
}

// lastAID is the last accessibility id given out. All roots share it: a
// widget keeps its id when it moves to another window, where the id must
// not be another widget's already.
var lastAID atomic.Uint32

// accCache is what the last accessibility build made for a widget, so
// that a later build can reuse the subtree of a widget that has not
// changed instead of asking every widget again.
type accCache struct {
	epoch    uint64    // the root's epoch it was built in
	seen     uint64    // the last build that walked or reused it
	at       gfx.Point // its parent's child origin, in window coordinates
	clip     gfx.Rect  // the visible area it was walked with
	disabled bool      // an ancestor was disabled
	ids      []uint64  // the nodes it made itself (its own and virtual)
	top      []uint64  // what it added to its parent node's children
	kids     []Widget  // the children it walked
	focus    uint64    // the focused node in its subtree, or 0
}

// accListKeyer is a widget whose arrow keys move the highlight of a list
// that does not take the keyboard: a code editor's completions, a command
// palette's results.
type accListKeyer interface{ accKeyList() *List }

// accPointedList returns the list whose highlighted row a screen reader's
// focus is on, instead of the focused widget, or nil.
func (r *Root) accPointedList() *List {
	k, ok := r.focus.(accListKeyer)
	if !ok || !r.winFocus {
		return nil
	}
	l := k.accKeyList()
	if l == nil || !l.accPointed || l.root != r || !accessLive(l) {
		return nil
	}
	if first, last := l.visible(); l.cursor < first || l.cursor >= last {
		return nil // the row has no node: the focus stays
	}
	return l
}

// AccessTree describes the window's interface for assistive
// technologies. title names the window.
//
// Builds after the first reuse the nodes of widgets that have not been
// invalidated since, and the tree lists what changed from the one the
// previous call returned (a11y.Tree.Prev), so that an adapter's work
// follows the change, not the size of the interface.
//
// Geometry in the tree is in the host's logical pixels, as the a11y
// package wants: under a UI scale (SetUIScale) it is the widgets'
// window coordinates times the scale.
func (r *Root) AccessTree(title string) *a11y.Tree {
	r.Layout()
	prev := r.accTree
	if prev != nil {
		prev.Prev = nil // keep one tree back, not a chain
	}
	full := prev == nil || r.accWinFocus != r.winFocus || r.accZoom != r.zoom()
	t := &a11y.Tree{Root: accessWindowID}
	if full {
		r.accEpoch++
		t.Nodes = make(map[uint64]*a11y.Node, len(r.accessWidgets)+8)
		r.accessWidgets = map[uint32]Widget{}
		r.accCellTables = nil
	} else {
		t.Nodes = maps.Clone(prev.Nodes)
		t.Prev = prev
	}
	r.accBuild++
	r.accWinFocus = r.winFocus
	r.accZoom = r.zoom()
	if l := r.accPointedList(); l != r.accList {
		// The focus goes between a widget and a row of another one, which
		// must both be built again.
		for _, was := range []*List{r.accList, l} {
			if was != nil {
				was.accessChanged()
			}
		}
		if r.focus != nil {
			r.focus.WidgetBase().accessChanged()
		}
		r.accList = l
	}
	r.accChanged, r.accRemoved, r.accVanished = r.accChanged[:0], r.accRemoved[:0], r.accVanished[:0]
	for _, id := range r.accDetached {
		if t.Nodes[id] != nil {
			delete(t.Nodes, id)
			r.accRemoved = append(r.accRemoved, id)
		}
	}
	r.accDetached = nil

	win := &a11y.Node{ID: accessWindowID, Role: a11y.RoleWindow, Name: title,
		Bounds: r.windowRect()}
	if r.winFocus {
		win.States |= a11y.Active
	}
	if r.dlg != nil {
		win.States |= a11y.Modal // a dialog window: served as a dialog
	}
	t.Nodes[win.ID] = win
	r.accChanged = append(r.accChanged, win.ID)
	tops := r.accTops[:0:0]
	if r.content != nil {
		tops = append(tops, r.content)
	}
	for _, l := range r.layers {
		tops = append(tops, l.Widget)
	}
	for _, w := range tops {
		clip := r.accessView(w)
		if f := r.accessWalk(t, win, w, gfx.Point{}, clip, false); f != 0 && t.Focus == 0 {
			t.Focus = f
		}
	}
	for _, w := range r.accTops {
		if !containsWidget(tops, w) {
			r.accVanished = append(r.accVanished, w)
		}
	}
	r.accTops = tops
	for _, w := range r.accVanished {
		r.accessDrop(t, w)
	}
	r.zoomAccess(t)
	r.accPopups = r.accessPopups()
	if !full {
		t.Changed = slices.Clone(r.accChanged)
		// A node removed in one place and made in another is changed.
		for _, id := range r.accRemoved {
			if t.Nodes[id] == nil {
				t.Removed = append(t.Removed, id)
			}
		}
	}
	r.accTree = t
	return t
}

// accessDetach forgets what the last build made for a widget that leaves
// the root: the next build may be another root's, and must not take it
// for its own.
func (r *Root) accessDetach(w Widget) {
	b := w.WidgetBase()
	if b.acc == nil {
		return
	}
	r.accDetached = append(r.accDetached, b.acc.ids...)
	r.accessForget(w)
}

// accessForget drops w's cache, and the ways a request finds w.
func (r *Root) accessForget(w Widget) {
	b := w.WidgetBase()
	if r.accessWidgets[b.aid] == w {
		delete(r.accessWidgets, b.aid)
	}
	if tw, ok := w.(interface{ accTable() *Table }); ok {
		delete(r.accCellTables, tw.accTable().cellIDs.aid)
	}
	b.acc = nil
}

// accessDrop forgets a widget that is no longer in the tree, and its
// subtree, unless this build walked it somewhere else.
func (r *Root) accessDrop(t *a11y.Tree, w Widget) {
	b := w.WidgetBase()
	c := b.acc
	if c == nil || c.seen == r.accBuild {
		return
	}
	for _, id := range c.ids {
		if n := t.Nodes[id]; n != nil {
			delete(t.Nodes, id)
			r.accRemoved = append(r.accRemoved, id)
		}
	}
	r.accessForget(w)
	for _, k := range c.kids {
		r.accessDrop(t, k)
	}
}

// describeAccess builds w's own node, wr being its window rectangle:
// its Access, then its Label, form label, Tooltip and validation
// message. The caller adds states, children and virtual nodes (c).
func (r *Root) describeAccess(w Widget, wr, clip gfx.Rect, id uint64) (*a11y.Node, *AccessContext) {
	b := w.WidgetBase()
	n := &a11y.Node{ID: id, Bounds: wr}
	c := &AccessContext{Node: n, root: r, origin: gfx.Point{X: wr.X, Y: wr.Y}, clip: clip, wid: id, focusKey: -1}
	if a, ok := w.(Accessible); ok {
		a.Access(c)
	}
	if !c.labelsChild {
		if b.Label == "" && b.formLabel != "" && n.Role != a11y.RoleNone {
			formName(n, b.formLabel)
		}
		if b.Label != "" {
			n.Name = b.Label
			if n.Role == a11y.RoleNone {
				n.Role = a11y.RoleGroup
			}
		}
		// A tooltip that only repeats the name (an icon button's) would
		// be read twice.
		if n.Description == "" && b.Tooltip != "" && b.Tooltip != n.Name {
			n.Description = b.Tooltip
		}
		b.formDescribe(n)
	}
	// A field's validation message goes ahead of its description, after
	// the label and tooltip have had their say, and a field showing an
	// error (not a warning) is marked invalid (#232, #236).
	if fm, ok := w.(fieldMessager); ok && n.Role != a11y.RoleNone {
		m := fm.fieldMessage()
		m.access(n)
		if !m.valid() {
			n.States |= a11y.Invalid
		}
	}
	return n, c
}

// accessView is the visible area for the content or layer top. A layer in
// a popup window is visible where that window is, which may reach past
// the top-level window (radgo #36).
func (r *Root) accessView(top Widget) gfx.Rect {
	if l := r.nativeLayer(top); l != nil && l.win != nil && !l.win.Closed() {
		return r.popupView(l)
	}
	return r.windowRect()
}

// accessWalk adds w's subtree to t under parent and returns the focused
// node in it, or 0. at is the child origin of w's parent in window
// coordinates; clip is the visible area.
func (r *Root) accessWalk(t *a11y.Tree, parent *a11y.Node, w Widget, at gfx.Point, clip gfx.Rect, disabled bool) uint64 {
	b := w.WidgetBase()
	if b.hidden {
		return 0
	}
	if b.accItem != nil && b.accItem.merged(w) {
		if b.acc != nil {
			r.accessDrop(t, w) // it had a node of its own before
		}
		return 0
	}
	if c := b.acc; c != nil && !b.accDirty && c.epoch == r.accEpoch && c.at == at && c.clip == clip && c.disabled == disabled {
		parent.Children = append(parent.Children, c.top...)
		c.seen = r.accBuild
		return c.focus
	}
	old := b.acc
	nc := &accCache{epoch: r.accEpoch, seen: r.accBuild, at: at, clip: clip, disabled: disabled}
	b.acc = nc
	b.accDirty = false
	start := len(parent.Children)

	wr := moved(b.rect, at.X, at.Y)
	disabled = disabled || b.disabled
	id := r.accessIDOf(w)
	r.accessWidgets[b.aid] = w
	n, c := r.describeAccess(w, wr, clip, id)
	vis := wr.Intersect(clip)
	off := vis.Empty()
	states := a11y.State(0)
	if disabled {
		states |= a11y.Disabled
	}
	if off {
		states |= a11y.Offscreen
	}
	// A widget whose child's node speaks for it (labelsChild: a
	// SpinBox) drops its busy and invalid marks here: that child's
	// Access adds them (TextField.Access takes its SpinBox's
	// accStates), so they are not lost and not said twice.
	if !c.labelsChild {
		if b.accBusy && n.Role == a11y.RoleNone {
			n.Role = a11y.RoleGroup // a busy container needs a node to say so
		}
		n.States |= b.accStates()
	}
	focused := r.focus == w && r.winFocus
	if l := r.accList; l != nil {
		if w == Widget(l) {
			focused = true
		} else if w == r.focus {
			focused = false
		}
	}
	into := parent
	if n.Role != a11y.RoleNone {
		n.States |= states
		if b.focusable && !disabled {
			n.States |= a11y.Focusable
		}
		if focused && c.focusKey < 0 {
			n.States |= a11y.Focused
			nc.focus = n.ID
		}
		r.accessPut(t, n, nc)
		parent.Children = append(parent.Children, n.ID)
		into = n
	}
	for _, v := range c.virtual {
		v.States |= states
		if focused && v.ID == id|uint64(uint32(c.focusKey+1)) {
			v.States |= a11y.Focused
			nc.focus = v.ID
		}
		if v.Bounds.Intersect(clip).Empty() {
			v.States |= a11y.Offscreen
		}
		r.accessPut(t, v, nc)
		into.Children = append(into.Children, v.ID)
	}
	for _, x := range c.nested {
		x.n.States |= states
		if x.n.Bounds.Intersect(clip).Empty() {
			x.n.States |= a11y.Offscreen
		}
		r.accessPut(t, x.n, nc)
		x.parent.Children = append(x.parent.Children, x.n.ID)
	}
	if b.clip {
		clip = clip.Intersect(wr)
	}
	off2 := childOffset(w)
	childAt := gfx.Point{X: wr.X + off2.X, Y: wr.Y + off2.Y}
	for _, ch := range b.children {
		if ch.WidgetBase().hidden {
			continue
		}
		nc.kids = append(nc.kids, ch)
		under := into
		if row := c.rowOf[ch]; row != nil {
			under = row
		}
		if f := r.accessWalk(t, under, ch, childAt, clip, disabled); f != 0 && nc.focus == 0 {
			nc.focus = f
		}
	}
	for _, row := range c.rowOf {
		if row.Name != "" {
			continue
		}
		// VoiceOver reads what is in a row. NVDA and Narrator go by the
		// focused item's own name.
		if !r.accMore {
			row.Name = strings.Join(accNames(t, row, nil), ", ")
		}
		if row.Name == "" && (!r.accMore || len(row.Children) == 0) {
			// Its widget has nothing to say: the row's number, which is
			// its key in a GridView, whose items have no Pos on macOS.
			n := row.Pos
			if n == 0 {
				n = int(uint32(row.ID))
			}
			row.Name = strconv.Itoa(n)
		}
	}
	if n.Role != a11y.RoleNone {
		nc.top = []uint64{n.ID}
	} else {
		nc.top = slices.Clone(parent.Children[start:])
	}
	if old != nil {
		has := func(id uint64) bool { return slices.Contains(nc.ids, id) }
		if len(nc.ids) > 64 { // a table with its cells
			set := make(map[uint64]bool, len(nc.ids))
			for _, id := range nc.ids {
				set[id] = true
			}
			has = func(id uint64) bool { return set[id] }
		}
		for _, id := range old.ids {
			if !has(id) {
				delete(t.Nodes, id)
				r.accRemoved = append(r.accRemoved, id)
			}
		}
		if !slices.Equal(old.kids, nc.kids) {
			now := make(map[Widget]bool, len(nc.kids))
			for _, k := range nc.kids {
				now[k] = true
			}
			for _, k := range old.kids {
				if !now[k] {
					r.accVanished = append(r.accVanished, k)
				}
			}
		}
	}
	return nc.focus
}

// accNames appends the names of what is in n, the outermost named nodes,
// to names.
func accNames(t *a11y.Tree, n *a11y.Node, names []string) []string {
	for _, id := range n.Children {
		switch c := t.Nodes[id]; {
		case c == nil:
		case c.Name != "":
			names = append(names, c.Name)
		default:
			names = accNames(t, c, names)
		}
	}
	return names
}

// accessPut adds a node a widget made.
func (r *Root) accessPut(t *a11y.Tree, n *a11y.Node, nc *accCache) {
	t.Nodes[n.ID] = n
	nc.ids = append(nc.ids, n.ID)
	r.accChanged = append(r.accChanged, n.ID)
}

// formName names node n by the label Form put beside its widget. A
// field's own name is only its placeholder, a hint, so the label takes
// its place and the hint becomes the description. Other widgets keep a
// name of their own (a checkbox's text); a button that shows a choice
// sees to its label itself (accessChoice).
func formName(n *a11y.Node, label string) {
	switch n.Role {
	case a11y.RoleTextField, a11y.RoleTextArea, a11y.RolePassword, a11y.RoleSpinButton:
		if n.Description == "" {
			n.Description = n.Name
		}
		n.Name = label
	default:
		if n.Name == "" {
			n.Name = label
		}
	}
}

// formDescribe describes n by the text that a form shows with b: a Help
// goes ahead of a description it has, such as a field's placeholder.
func (b *Base) formDescribe(n *a11y.Node) {
	switch {
	case b.formDesc == "" || n.Role == a11y.RoleNone:
	case n.Description == "":
		n.Description = b.formDesc
	case b.formHelp && n.Description != b.formDesc:
		n.Description = joinTexts(b.formDesc, n.Description)
	}
}

// HandleAccess carries out an assistive technology's request, as
// returned by an a11y.Adapter's OnRequest, for a node of the tree
// AccessTree last returned. Requests for a node that is gone, or for a
// widget that is disabled or hidden, or inside one, or covered by a
// modal layer or a dialog window (ShowDialogWindow), are ignored, as
// clicks and keys would be; nothing reports that. A request for a table's
// cell acts on its row. a11y.ScrollTo and a11y.ScrollBy scroll the widget
// at once, and a11y.ScrollIntoView shows the node without moving the
// focus or the selection. Call it on the UI goroutine (widget.Run posts
// requests there).
func (r *Root) HandleAccess(req a11y.Request) {
	w := r.accessWidgets[uint32(req.Node>>32)]
	key := int(uint32(req.Node)) - 1
	tb, col := r.accCellTables[uint32(req.Node>>32)], -1
	if tb != nil {
		w, key, col = tb.cellRow(uint32(req.Node))
	}
	if w == nil || w.WidgetBase().root != r || !accessLive(w) || !r.inScope(w) || len(r.dialogRoots) > 0 {
		return
	}
	if r.tool != nil && r.toolBlocked() {
		return // its owner shows a modal dialog
	}
	if req.Kind == a11y.ScrollTo || req.Kind == a11y.ScrollBy {
		for _, v := range []float64{req.X, req.Y} {
			if !zfinite(v) && !(req.Kind == a11y.ScrollTo && math.IsNaN(v)) {
				return
			}
		}
		z := r.zoom() // the request is in the host's logical pixels
		req.X, req.Y = req.X/z, req.Y/z
	}
	below := len(r.layers)
	defer r.actOn(w)()
	if a, ok := w.(AccessActor); ok && a.AccessRequest(key, req) {
		r.accessOpened(w, below)
		return
	}
	switch {
	case req.Kind == a11y.DoAction && req.Action == a11y.Focus && w.WidgetBase().Focusable():
		w.WidgetBase().Focus()
	case req.Kind == a11y.ScrollTo && key == -1:
		if s, ok := w.(accScroller); ok {
			s.accScroll().accessTo(req.X, req.Y)
		}
	case req.Kind == a11y.ScrollBy && key == -1:
		if s, ok := w.(accScroller); ok {
			st := s.accScroll()
			st.accessTo(st.physX()+req.X, st.off.Y+req.Y)
		}
	case req.Kind == a11y.ScrollIntoView:
		if tb != nil {
			tb.ScrollToColumn(col)
		}
		r.accessReveal(w, key)
	}
}

// accessOpened has the focus go to w when the popup closes that a request
// to w opened, if any: a layer of w's above the first below ones. A click
// focuses w before it opens the popup, and so do the keys, but a request
// moves no focus, which would end where it was before, or nowhere (#249).
func (r *Root) accessOpened(w Widget, below int) {
	if !canFocus(w, r) {
		return
	}
	for _, l := range r.layers[min(below, len(r.layers)):] {
		if l.Owner == w && !l.passive && !l.Overlay {
			l.prevFocus = w
			return // a layer above it goes back into it
		}
	}
}

// accessLive reports whether w and its ancestors are shown and enabled.
func accessLive(w Widget) bool {
	for b := w.WidgetBase(); b != nil; {
		if b.hidden || b.disabled {
			return false
		}
		if b.parent == nil {
			break
		}
		b = b.parent.WidgetBase()
	}
	return true
}

// --- the widgets ---

// Access describes the Label to assistive technology (Accessible).
func (l *Label) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleLabel
	switch {
	case l.Role >= TypeH1 && l.Role <= TypeH6:
		c.Node.Role = a11y.RoleHeading
		c.Node.Level = int(l.Role-TypeH1) + 1
	case l.Role == TypeTitle, l.Style == Bold && l.FontSize < 0:
		c.Node.Role = a11y.RoleHeading
		c.Node.Level = 2
	}
	c.Node.Name = l.text
}

// Access describes the Button to assistive technology (Accessible).
func (b *Button) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleButton
	c.Node.Name = b.text
	c.Node.Actions = []a11y.Action{a11y.Click}
	if a := b.act; a != nil {
		// A button showing an action: a toggle button for a checkable
		// one, and the shortcut as the description, as menu items have.
		if a.checkable {
			c.Node.Role = a11y.RoleToggleButton
			if a.checked {
				c.Node.States |= a11y.Pressed
			}
		}
		if sc := a.shortcut(); sc != "" {
			c.Node.Description = shortcutText(sc)
		}
	}
	if b.Kind == ButtonPrimary {
		c.Node.States |= a11y.Default
	}
}

// AccessRequest carries out an assistive technology request on part key of the Button (AccessActor).
func (b *Button) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.DoAction && r.Action == a11y.Click && !b.Disabled() {
		if b.OnClick != nil {
			b.OnClick()
		}
		return true
	}
	return false
}

// accessChoice names the node of a button that shows a choice, such as
// a Dropdown: by the choice, or, when b has a Label or a form label, by
// that with the choice as the node's text, so that both are read.
func accessChoice(c *AccessContext, b *Base, choice string) {
	c.Node.Name = choice
	if label := cmp.Or(b.Label, b.formLabel); label != "" {
		c.Node.Name = label
		c.Node.Text = &a11y.Text{Value: choice}
	}
}

// Access describes the Dropdown to assistive technology (Accessible):
// a combo box named by its chosen option (with a Label or form label,
// named by that, its value the option), expandable, and expanded while
// its menu shows.
func (d *Dropdown) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleComboBox
	accessChoice(c, &d.Base, d.label())
	// With nothing chosen the placeholder names an unlabelled box, and
	// describes a labelled one that has no tooltip, as a TextField's.
	if d.unchosen() {
		if c.Node.Name == "" {
			c.Node.Name = d.Placeholder
		} else if d.Tooltip == "" {
			c.Node.Description = d.Placeholder
		}
	}
	c.Node.States |= a11y.HasPopup | a11y.Expandable
	if d.menuOpen {
		c.Node.States |= a11y.Expanded
	}
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// AccessRequest carries out an assistive technology request on part key of the Dropdown (AccessActor).
func (d *Dropdown) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.DoAction && r.Action == a11y.Click && !d.Disabled() {
		d.open()
		return true
	}
	return false
}

// Access describes the checkbox, radio button or switch to assistive
// technology (Accessible).
func (t *toggle) Access(c *AccessContext) {
	switch t.kind {
	case kindSwitch:
		c.Node.Role = a11y.RoleToggleButton
		if t.checked {
			c.Node.States |= a11y.Pressed
		}
	case kindRadio:
		c.Node.Role = a11y.RoleRadioButton
	default:
		c.Node.Role = a11y.RoleCheckBox
	}
	c.Node.Name = t.text
	c.Node.States |= a11y.Checkable
	if t.mixed {
		c.Node.States |= a11y.Mixed
	} else if t.checked {
		c.Node.States |= a11y.Checked
	}
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// AccessRequest carries out a click request on the toggle (AccessActor).
func (t *toggle) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.DoAction && r.Action == a11y.Click && !t.Disabled() {
		if t.onClick != nil {
			t.onClick()
		}
		return true
	}
	return false
}

// Access describes the Slider to assistive technology (Accessible).
func (s *Slider) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleSlider
	if s.Axis == Vertical {
		c.Node.States |= a11y.Vertical
	} else {
		c.Node.States |= a11y.Horizontal
	}
	c.Node.Value = &a11y.Value{Min: s.Min, Max: s.Max, Step: s.keyStep(), Now: s.value}
	c.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
}

// AccessRequest carries out an assistive technology request on part key of the Slider (AccessActor).
func (s *Slider) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || s.Disabled() {
		return false
	}
	switch {
	case r.Kind == a11y.SetValue:
		s.change(r.Number)
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		s.nudge(1)
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		s.nudge(-1)
	default:
		return false
	}
	return true
}

// Access describes the ProgressBar to assistive technology (Accessible).
func (b *ProgressBar) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleProgressBar
	if b.value < 0 {
		c.Node.States |= a11y.Busy
		return
	}
	c.Node.Value = &a11y.Value{Min: 0, Max: 1, Step: 0.01, Now: b.value}
}

// Access describes the Separator to assistive technology (Accessible).
func (s *Separator) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleSeparator
	if s.Axis == Horizontal {
		c.Node.States |= a11y.Horizontal
	} else {
		c.Node.States |= a11y.Vertical
	}
}

// Access describes the ScrollView to assistive technology (Accessible).
func (s *ScrollView) Access(c *AccessContext) {
	if s.plain {
		return // around the body of a dialog that fits: not there
	}
	c.Node.Role = a11y.RoleScrollView
	c.Node.Scroll = s.s.access(0)
}

// Access describes the Image to assistive technology (Accessible).
func (i *Image) Access(c *AccessContext) { c.Node.Role = a11y.RoleImage }

// Access describes the tooltip bubble to assistive technology (Accessible).
func (t *tooltip) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleTooltip
	c.Node.Name = t.text
}

// Access describes the Dialog to assistive technology (Accessible).
func (d *Dialog) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleDialog
	c.Node.Name = d.title
	if d.layer != nil && d.layer.Modal {
		c.Node.States |= a11y.Modal
	}
}

// editor accessibility, shared by TextField and TextArea.
// origin is where the editor's layout starts, in the widget's
// coordinates; ok is false when the text is not laid out.
func (ed *editor) access(c *AccessContext, role a11y.Role, name string, origin gfx.Point, laidOut bool) {
	n := c.Node
	n.Role = role
	n.Name = name
	if ed.password {
		n.Role = a11y.RolePassword
		n.Refuses = a11y.KindsOf(a11y.InsertText, a11y.DeleteText, a11y.SetSelection)
		dots := strings.Repeat("•", len([]rune(ed.text)))
		n.Text = &a11y.Text{Value: dots}
		n.Text.Caret = len("•") * len([]rune(ed.text[:ed.caret]))
		n.Text.SelStart, n.Text.SelEnd = n.Text.Caret, n.Text.Caret
	} else {
		a, b := ed.selection()
		n.Text = &a11y.Text{Value: ed.text, Caret: ed.caret, SelStart: a, SelEnd: b}
		if l := ed.lay; laidOut && ed.layOK && l != nil && ed.layText == ed.text {
			wr := ed.owner.WindowRect()
			ox, oy := wr.X+origin.X, wr.Y+origin.Y
			top, bottom := math.Inf(-1), math.Inf(1)
			if ed.multiline {
				// Only the lines in view, as CodeEditor and RichText: a
				// long text must not cost its whole layout at every
				// repaint.
				view := wr.Intersect(c.clip)
				if view.Empty() {
					top, bottom = 0, 0
				} else {
					top, bottom = view.Y-oy, view.Y+view.H-oy
				}
			}
			n.Text.Lines = accLines(n.Text.Lines, l, 0, len(l.paras)-1, top, bottom, ox, oy)
		}
	}
	if ed.readOnly {
		n.States |= a11y.ReadOnly
	} else {
		n.States |= a11y.Editable
	}
	if ed.multiline {
		n.States |= a11y.Multiline
	}
}

// accLines appends to out the lines of paragraphs p0 to p1 of l that
// reach into [top, bottom) of the layout's coordinates, for a layout
// whose origin is at (ox, oy) in the window.
func accLines(out []a11y.TextLine, l *paraLayout, p0, p1 int, top, bottom, ox, oy float64) []a11y.TextLine {
	if top >= bottom {
		return out
	}
	for p := max(p0, l.paraAtY(top)); p <= p1 && l.paras[p].y < bottom; p++ {
		b := l.paras[p]
		for k := range b.lay.Lines {
			ln := l.line(p, k)
			if ln.Y+ln.Descent <= top || ln.Y-ln.Ascent >= bottom {
				continue
			}
			xs := b.lay.LineCarets(k)
			for i := range xs {
				xs[i] += b.x + ox
			}
			out = append(out, a11y.TextLine{
				Start: ln.Start, End: b.start + b.lay.LineEnd(k), X: xs,
				Bounds: gfx.Rect{X: ox + ln.X, Y: oy + ln.Y - ln.Ascent, W: ln.Width, H: ln.Ascent + ln.Descent},
			})
		}
	}
	return out
}

// accessRequest applies a text request; it reports whether the text
// changed.
func (ed *editor) accessRequest(r a11y.Request) (changed, ok bool) {
	if ed.password && r.Kind != a11y.SetText {
		return false, false
	}
	if isScroll(r.Kind) {
		return false, false // the Root's to do, also when read-only
	}
	clampB := func(i int) int {
		i = max(0, min(i, len(ed.text)))
		for i > 0 && i < len(ed.text) && ed.text[i]&0xc0 == 0x80 {
			i--
		}
		return i
	}
	switch r.Kind {
	case a11y.SetSelection:
		ed.anchor, ed.caret = clampB(r.Start), clampB(r.End)
		ed.hasPrefer = false // Up and Down go from here
		ed.layOK = false
		ed.owner.Invalidate()
		return false, true
	}
	if ed.readOnly {
		return false, true
	}
	str := r.Str
	if !ed.multiline {
		str = oneLine(str)
	}
	if ed.rich != nil && r.Kind == a11y.InsertText {
		str = cleanInput(str) // as typed text is
	}
	switch r.Kind {
	case a11y.SetText:
		if ed.rich != nil && ed.rich.setText != nil {
			return ed.rich.setText(str), true
		}
		ed.replace(0, len(ed.text), str, kindNone)
	case a11y.InsertText:
		p := clampB(r.Start)
		ed.replace(p, p, str, kindNone)
	case a11y.DeleteText:
		a, b := clampB(r.Start), clampB(r.End)
		if a > b {
			a, b = b, a
		}
		ed.replace(a, b, "", kindNone)
	default:
		return false, false
	}
	return true, true
}

// Access describes the TextField to assistive technology (Accessible).
// Its name is Placeholder unless Base.Label (or a Form label) gives
// one. The root calls it while building AccessTree, on the UI
// goroutine.
//
// The field of a SpinBox is the spin button itself: it is what takes
// the focus, so it carries the value and the step actions too, and the
// SpinBox's Label (or Form label) names it.
func (f *TextField) Access(c *AccessContext) {
	name := f.Placeholder
	ok := f.Theme() != nil && !f.rect.Empty()
	var x, y float64
	if ok {
		x, y = f.textOrigin()
	}
	f.ed.access(c, a11y.RoleTextField, name, gfx.Point{X: x, Y: y}, ok)
	if f.accDesc != "" {
		c.Node.Description = f.accDesc
	}
	f.accessSuggest(c)
	var sb *Base // the widget whose labels the field's node carries
	if s := f.spin; s != nil {
		s.accessValue(c)
		sb = &s.Base
	} else if cb := f.combo; cb != nil {
		sb = &cb.Base
	} else if d := f.date; d != nil {
		sb = &d.Base
	}
	if sb != nil {
		// The own label or form label of the spin box, combo box or
		// date field names it, and its tooltip describes it: that one
		// adds no node of its own.
		if sb.Label != "" {
			c.Node.Name = sb.Label
		} else if sb.formLabel != "" {
			c.Node.Name = sb.formLabel
		}
		if c.Node.Description == "" && sb.Tooltip != "" && sb.Tooltip != c.Node.Name {
			c.Node.Description = sb.Tooltip
		}
		sb.formDescribe(c.Node)
		c.Node.States |= sb.accStates()
	}
	// The buttons shown inside the box are child buttons, so a screen
	// reader can find and press them; the reveal button is a toggle
	// that reports whether the password shows. The text itself stays
	// bullets either way.
	b, n := f.buttons()
	str := stringsOf(f)
	for k := range n {
		var r gfx.Rect
		if ok {
			r = f.buttonRect(k)
		}
		v := c.Virtual(int(b[k]), r)
		v.Actions = []a11y.Action{a11y.Click}
		switch b[k] {
		case clearButton:
			v.Role = a11y.RoleButton
			v.Name = str.Clear
		case calendarButton:
			v.Role = a11y.RoleButton
			v.Name = str.PickADate
			v.States |= a11y.HasPopup
		case revealButton:
			v.Role = a11y.RoleToggleButton
			v.Name = str.ShowPassword
			v.States |= a11y.Checkable
			if f.ed.revealed {
				v.States |= a11y.Checked | a11y.Pressed
			}
		}
	}
}

// AccessRequest carries out an assistive technology request on part key
// of the TextField (AccessActor): the field itself (key -1), or the
// clear, reveal or calendar button inside it.
func (f *TextField) AccessRequest(key int, r a11y.Request) bool {
	if f.Disabled() {
		return false
	}
	if key >= suggestKey {
		return f.accessSuggestRequest(key, r)
	}
	if key != -1 {
		b := fieldButton(key)
		if r.Kind != a11y.DoAction || r.Action != a11y.Click || b == noButton || !f.shown(b) {
			return false
		}
		f.pressButton(b)
		return true
	}
	if f.spin != nil && (r.Kind == a11y.SetValue || r.Kind == a11y.DoAction && (r.Action == a11y.Increment || r.Action == a11y.Decrement)) {
		return f.spin.AccessRequest(-1, r)
	}
	changed, ok := f.ed.accessRequest(r)
	if changed || ok && r.Kind == a11y.SetSelection {
		f.reveal() // an edit has already called OnChange
	}
	return ok
}

// Access describes the TextArea to assistive technology (Accessible),
// with the places of the characters of the lines in view.
func (a *TextArea) Access(c *AccessContext) {
	ok := a.Theme() != nil && !a.rect.Empty()
	var x, y float64
	if ok {
		l := a.ed.layout(a.textWidth())
		x, y = a.textOrigin()
		n := 0
		for _, p := range l.paras {
			n += len(p.lay.Lines)
		}
		c.Node.Scroll = a.s.access(l.Height / float64(max(1, n)))
	}
	a.ed.access(c, a11y.RoleTextArea, a.Placeholder, gfx.Point{X: x, Y: y}, ok)
	if h := a.ed.rich; h != nil && h.access != nil {
		h.access(c)
	}
}

// AccessRequest carries out an assistive technology request on part key of the TextArea (AccessActor).
func (a *TextArea) AccessRequest(key int, r a11y.Request) bool {
	if h := a.ed.rich; key >= 0 && h != nil && h.follow != nil && !a.Disabled() {
		return h.follow(key, r)
	}
	if key != -1 || a.Disabled() {
		return false
	}
	changed, ok := a.ed.accessRequest(r)
	if changed || ok && r.Kind == a11y.SetSelection {
		// The caret comes into view and OnSelect hears of it, as when a
		// key moves it. An edit has already called OnChange.
		a.sync(true)
	}
	return ok
}

// Access describes the List to assistive technology (Accessible). Its rows
// are virtual list items, which say which are selected, where the cursor
// is and how many there are; rows that are widgets have those widgets
// under their items. A row of widgets is named by Text, else (but on
// macOS, which reads what is in it) by the names of what is in it.
func (l *List) Access(c *AccessContext) {
	if t := l.table; t != nil {
		// The rows of a table: the table node holds the header.
		c.Node.Role = a11y.RoleNone
		if l.Multi {
			c.Node.States |= a11y.MultiSelect
		}
		l.accessRows(c, a11y.RoleTableRow, t.rowText, nil)
		return
	}
	c.Node.Role = a11y.RoleList
	if l.Multi {
		c.Node.States |= a11y.MultiSelect
	}
	c.Node.Scroll = l.s.access(l.accStep())
	l.accessRows(c, a11y.RoleListItem, func(i int) string {
		if l.Text != nil {
			return l.Text(i)
		}
		if c.root.accMore && l.rows[i] == nil {
			return strconv.Itoa(i + 1) // so that VoiceOver has a text to stop on
		}
		return ""
	}, l.accessHook)
}

// accMaxMore is the most rows out of view, on each side, that a tree has
// nodes for (Root.accMore).
const accMaxMore = 100

func (l *List) accessRows(c *AccessContext, role a11y.Role, name func(int) string, more func(i int, n *a11y.Node)) {
	first, last := l.visible()
	from, to := first, last // the rows in view
	var ends []int          // other rows to have, where VoiceOver's cursor can jump to
	// The rows of a list that run something when picked, as a menu's do,
	// don't say how many they are: VoiceOver gets a list for them then,
	// not a table.
	total := l.count
	if l.leftPickOnly {
		total = 0
	}
	if c.root.accMore {
		// A page more on each side, for a screen reader's cursor to go
		// on to.
		page := min(last-first, accMaxMore)
		first, last = max(first-page, 0), min(last+page, l.count)
		if !l.leftPickOnly && l.count > 0 {
			// The cursor's row too, or the focus would leave it, and take
			// VoiceOver along, when that has gone far enough from it.
			ends = []int{0, max(0, min(l.cursor, l.count-1)), l.count - 1}
		}
	}
	key := func(i int) int { return i }
	if l.accKeys != nil {
		key = l.accKeys()
	}
	sticky, sr := l.stickyRow()
	var cells func(i, key int, n *a11y.Node, box gfx.Rect)
	// Rows made of widgets already have their content in the tree.
	if t := l.table; t != nil && l.Row == nil && c.root.accCells {
		cells = t.accessCells(c)
	}
	row := func(i int) {
		y, h := l.rowSpan(i)
		b := gfx.Rect{Y: y - l.s.off.Y, W: l.rect.W, H: h}
		if i == sticky {
			b = sr
		}
		k := key(i)
		n := c.Virtual(k, b)
		n.Role = role
		n.Name = name(i)
		n.Pos, n.SetSize = i+1, total
		// A row's widgets go under its item. (Those of a table with Row
		// widgets stay beside its rows, which hold their cells.)
		if w := l.rows[i]; w != nil && (c.root.accMore || l.table == nil) {
			if c.rowOf == nil {
				c.rowOf = map[Widget]*a11y.Node{}
			}
			c.rowOf[w] = n
		}
		if i != sticky && (i < from || i >= to) {
			n.States |= a11y.Offscreen
		}
		if i == l.cursor {
			c.FocusVirtual(k)
		}
		if l.IsSectionHeader(i) {
			n.Role = a11y.RoleHeading
			n.Level = 2
			return
		}
		n.States |= a11y.Selectable
		if l.selected[i] {
			n.States |= a11y.Selected
		}
		n.Actions = []a11y.Action{a11y.Click}
		if more != nil {
			more(i, n)
		}
		if cells != nil {
			cells(i, k, n, b)
		}
	}
	if sticky >= 0 && l.rows[sticky] != nil && (c.root.accMore || l.table == nil) {
		ends = append(ends, sticky) // its widget needs the row
		slices.Sort(ends)
	}
	ends = slices.Compact(ends)
	for _, i := range ends {
		if i < first {
			row(i)
		}
	}
	for i := first; i < last; i++ {
		row(i)
	}
	for _, i := range ends {
		if i >= last {
			row(i)
		}
	}
	if sticky >= 0 && (sticky < first || sticky >= last) && !slices.Contains(ends, sticky) {
		n := c.Virtual(key(sticky), sr)
		n.Role, n.Level, n.Name = a11y.RoleHeading, 2, name(sticky)
		n.Pos, n.SetSize = sticky+1, total
	}
}

// AccessRequest carries out an assistive technology request on part key of the List (AccessActor).
func (l *List) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || key >= l.count || l.Disabled() || l.IsSectionHeader(key) {
		return false
	}
	if r.Kind == a11y.DoAction && (r.Action == a11y.Click || r.Action == a11y.Focus) {
		l.pick(key, 0, false)
		return true
	}
	return false
}

// Access describes the Tree to assistive technology (Accessible).
func (t *Tree[N]) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleTree
	if t.table == nil {
		c.Node.Scroll = t.s.access(t.accStep())
	}
	role, name := a11y.RoleTreeItem, func(i int) string {
		if i < len(t.flat) {
			return t.rowLabel(t.flat[i].node)
		}
		return ""
	}
	if tb := t.table; tb != nil {
		// The rows of a TreeTable: table rows, with the tree's levels
		// and expansion; the table node holds the header.
		// MultiSelect goes on the table node (Table.Access).
		c.Node.Role = a11y.RoleNone
		role, name = a11y.RoleTableRow, tb.rowText
	}
	t.accessRows(c, role, name, func(i int, n *a11y.Node) {
		if i >= len(t.flat) {
			return
		}
		row := t.flat[i]
		n.Level = row.depth + 1
		if t.Checkable {
			n.States |= a11y.Checkable
			switch t.rowCheck(i) {
			case CheckOn:
				n.States |= a11y.Checked
			case CheckMixed:
				n.States |= a11y.Mixed
			}
		}
		if row.kids {
			n.States |= a11y.Expandable
			if t.expanded[row.node] {
				n.States |= a11y.Expanded
				n.Actions = append(n.Actions, a11y.Collapse)
			} else {
				n.Actions = append(n.Actions, a11y.Expand)
			}
		}
	})
}

// AccessRequest carries out an assistive technology request on part key of the Tree (AccessActor).
func (t *Tree[N]) AccessRequest(key int, r a11y.Request) bool {
	i := key
	if key >= 0 {
		if i = t.accRow(key); i < 0 {
			return true // the row is gone
		}
	}
	if i >= 0 && r.Kind == a11y.DoAction && (r.Action == a11y.Expand || r.Action == a11y.Collapse) {
		t.SetExpanded(t.flat[i].node, r.Action == a11y.Expand)
		return true
	}
	return t.List.AccessRequest(i, r)
}

// treeAccKeys numbers the rows of a tree for assistive technologies by
// their nodes, so that a row stays the same one when another above it
// opens or closes (#249). As with a table's cells, a number is given out
// when a row comes into the tree, kept while it stays there, and not used
// again.
type treeAccKeys[N comparable] struct {
	next int
	keys map[treeAccRow[N]]int
	at   map[int]treeAccPlace[N]
}

// treeAccRow is a row: its node, the key of the row it is under, -1 for
// none, for Children may put a node in more than one place, and which one
// of them it is, should they be under the same row.
type treeAccRow[N comparable] struct {
	node    N
	up, nth int
}

// treeAccPlace is a row and where it was in the last walk.
type treeAccPlace[N comparable] struct {
	id  treeAccRow[N]
	row int
}

func (k *treeAccKeys[N]) walk(flat []treeRow[N]) func(i int) int {
	old := k.keys
	k.keys, k.at = map[treeAccRow[N]]int{}, map[int]treeAccPlace[N]{}
	done := map[int]int{} // the rows' keys
	var walk func(i int) int
	walk = func(i int) int {
		if i >= len(flat) {
			return -2 - i // the rows changed under the list
		}
		if key, ok := done[i]; ok {
			return key
		}
		id := treeAccRow[N]{node: flat[i].node, up: -1}
		if p := flat[i].parent; p >= 0 {
			id.up = walk(p) // also when it is out of view
		}
		for {
			if _, dup := k.keys[id]; !dup {
				break
			}
			id.nth++
		}
		key, ok := old[id]
		if !ok {
			if k.next >= math.MaxInt32 {
				k.next = 0 // after two billion rows
			}
			key = k.next
			k.next++
		}
		k.keys[id], k.at[key], done[i] = key, treeAccPlace[N]{id, i}, key
		return key
	}
	return walk
}

// row returns the row key is for, or -1.
func (k *treeAccKeys[N]) row(flat []treeRow[N], key int) int {
	was, ok := k.at[key]
	if !ok {
		return -1
	}
	up := -1
	if was.id.up >= 0 {
		if up = k.row(flat, was.id.up); up < 0 {
			return -1
		}
	}
	is := func(r treeRow[N]) bool { return r.node == was.id.node && r.parent == up }
	if was.row < len(flat) && is(flat[was.row]) {
		return was.row
	}
	return slices.IndexFunc(flat, is)
}

// Access describes the Tabs to assistive technology (Accessible).
func (t *Tabs) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleTabList
	if t.upright() {
		c.Node.States |= a11y.Vertical
	}
	for i, title := range t.titles {
		b := gfx.Rect{H: t.headerH()} // not laid out yet
		if i+1 < len(t.tabX) {
			b = t.tabHitRect(i)
		}
		n := c.Virtual(i, b)
		n.Role = a11y.RoleTab
		n.Name = title
		n.States |= a11y.Selectable
		if i == t.sel {
			n.States |= a11y.Selected
		}
		n.Actions = []a11y.Action{a11y.Click}
	}
	c.FocusVirtual(t.sel)
}

// AccessRequest carries out an assistive technology request on part key of the Tabs (AccessActor).
func (t *Tabs) AccessRequest(key int, r a11y.Request) bool {
	if key >= 0 && key < len(t.titles) && r.Kind == a11y.DoAction && (r.Action == a11y.Click || r.Action == a11y.Focus) {
		t.change(key)
		return true
	}
	return false
}

// Access describes the menu and its items, as virtual children, to assistive
// technology (Accessible).
func (m *menu) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleMenu
	top, vh := m.view()
	for i, it := range m.items {
		var y0, y1 float64
		if i+1 < len(m.rowY) {
			y0, y1 = m.rowY[i], m.rowY[i+1]
		}
		// A scrolling menu shows its rows only between the arrow bands:
		// report the part of a row shown there, and a row scrolled
		// wholly out of it as offscreen (issue #56).
		hidden := false
		if v0, v1 := max(y0, top), min(y1, top+vh); m.scrolling && v1 > v0 {
			y0, y1 = v0, v1
		} else if m.scrolling {
			hidden = true
		}
		n := c.Virtual(i, gfx.Rect{Y: y0, W: m.rect.W, H: y1 - y0})
		if hidden {
			n.States |= a11y.Offscreen
		}
		switch {
		case it.Separator:
			n.Role = a11y.RoleSeparator
			continue
		case it.Checked != nil:
			n.Role = a11y.RoleCheckMenuItem
			n.States |= a11y.Checkable
			if *it.Checked {
				n.States |= a11y.Checked
			}
		default:
			n.Role = a11y.RoleMenuItem
		}
		n.Name = it.Label
		if it.Shortcut != "" {
			n.Description = shortcutText(it.Shortcut)
		}
		if it.Disabled {
			n.States |= a11y.Disabled
		}
		if len(it.Submenu) > 0 {
			n.States |= a11y.HasPopup
		}
		n.States |= a11y.Selectable
		if i == m.hover {
			n.States |= a11y.Selected
		}
		n.Actions = []a11y.Action{a11y.Click}
	}
	if m.hover >= 0 {
		c.FocusVirtual(m.hover)
	}
}

// AccessRequest activates the menu item with index key on a click request
// (AccessActor).
func (m *menu) AccessRequest(key int, r a11y.Request) bool {
	if key >= 0 && key < len(m.items) && r.Kind == a11y.DoAction && r.Action == a11y.Click {
		m.activate(key)
		return true
	}
	return false
}

// Access describes the MenuBar to assistive technology (Accessible).
func (b *MenuBar) Access(c *AccessContext) {
	if b.native {
		return // the system menu bar is described by the system
	}
	c.Node.Role = a11y.RoleMenuBar
	for i, title := range b.titles {
		var x0, x1 float64
		if i+1 < len(b.x) {
			x0, x1 = b.x[i], b.x[i+1]
		} else if i < len(b.x) {
			x0, x1 = b.x[i], b.rect.W
		}
		tr := gfx.Rect{X: x0, W: x1 - x0, H: b.rect.H}
		if b.rtl() {
			tr = mirrorX(tr, b.rect.W)
		}
		n := c.Virtual(i, tr)
		n.Role = a11y.RoleMenuItem
		n.Name = title
		n.States |= a11y.HasPopup | a11y.Expandable
		if i == b.open {
			n.States |= a11y.Expanded
		}
		n.Actions = []a11y.Action{a11y.Click}
	}
}

// AccessRequest carries out an assistive technology request on part key of the MenuBar (AccessActor).
func (b *MenuBar) AccessRequest(key int, r a11y.Request) bool {
	if b.native {
		return false
	}
	if key >= 0 && key < len(b.titles) && r.Kind == a11y.DoAction && r.Action == a11y.Click {
		b.openMenu(key)
		return true
	}
	return false
}

func moved(r gfx.Rect, dx, dy float64) gfx.Rect { r.X += dx; r.Y += dy; return r }

// Access describes the Table to assistive technology (Accessible).
func (t *Table) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleTable
	if t.tree != nil && t.list != nil && t.list.Multi {
		// A TreeTable's rows node has no role; the table carries it.
		c.Node.States |= a11y.MultiSelect
	}
	if l := t.list; l != nil {
		// The rows' node has no role, so the table says how they
		// scroll and counts them.
		c.Node.Scroll = l.s.access(l.accStep())
		c.Node.Grid = &a11y.Grid{Rows: l.count, Cols: t.shownCount()}
		// The rows' names and cells follow the columns, which the rows'
		// widget does not hear of: build it again with the table.
		l.accDirty = true
	}
	h := t.headerH()
	pos := -1 // the column's place among the shown ones
	for _, i := range t.ord() {
		if !t.Columns[i].Hidden {
			pos++
		}
		if !t.shown(i) {
			continue
		}
		col := t.Columns[i]
		box, off := t.accessSide(t.colRect(i, h))
		n := c.Virtual(i, box)
		n.Role = a11y.RoleColumnHeader
		if off {
			n.States |= a11y.Offscreen
		}
		n.Name = col.Title
		n.Cell = &a11y.Cell{Row: -1, Col: pos}
		if t.OnSort != nil {
			n.Actions = []a11y.Action{a11y.Click}
		}
		if i == t.sortCol {
			if t.sortAsc {
				n.Description = stringsOf(t).SortedAscending
			} else {
				n.Description = stringsOf(t).SortedDescending
			}
		}
	}
}

// AccessRequest carries out an assistive technology request on part key of the Table (AccessActor).
func (t *Table) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || key >= len(t.Columns) || t.Columns[key].Hidden || t.OnSort == nil || t.Disabled() {
		return false
	}
	if r.Kind == a11y.DoAction && r.Action == a11y.Click {
		asc := key != t.sortCol || !t.sortAsc
		t.sortCol, t.sortAsc = key, asc
		t.Invalidate()
		t.OnSort(key, asc)
		return true
	}
	return false
}

// Access describes the divider as a split pane with a value between 0 and 1
// (Accessible).
func (h *splitHandle) Access(c *AccessContext) {
	s := h.s
	c.Node.Role = a11y.RoleSplitPane
	if s.Axis == Horizontal {
		c.Node.States |= a11y.Vertical // the divider line runs vertically
	} else {
		c.Node.States |= a11y.Horizontal
	}
	c.Node.Value = &a11y.Value{Min: 0, Max: 1, Step: 0.05, Now: s.Ratio}
	c.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
}

// AccessRequest moves the divider on a value or increment/decrement request
// (AccessActor). A value that is NaN is refused.
func (h *splitHandle) AccessRequest(key int, r a11y.Request) bool {
	s := h.s
	if key != -1 || h.Disabled() {
		return false
	}
	room := s.length() - splitBar
	switch {
	case r.Kind == a11y.SetValue && math.IsNaN(r.Number):
		return false // radui-go issue #177
	case r.Kind == a11y.SetValue:
		s.moveTo(r.Number * room)
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		s.moveTo(s.barPos() + room*0.05)
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		s.moveTo(s.barPos() - room*0.05)
	default:
		return false
	}
	return true
}

// Access describes the SpinBox to assistive technology (Accessible).
// Its field, which takes the focus, is the spin button node, holding
// the text, the value (Min, Max, the step and the shown text) and the
// increment and decrement actions. The box itself adds no node: its
// Base.Label (or Form label) names the spin button and its Base.Tooltip
// describes it, so the name is read once. The root calls it while
// building AccessTree, on the UI goroutine.
func (s *SpinBox) Access(c *AccessContext) {
	c.labelsChild = true
	// The field's node shows the box's Label and Tooltip, so a change
	// to them (SetLabel marks only the box and its ancestors) must
	// rebuild the field's node too, or it keeps the old name.
	s.field.accDirty = true
}

// accessValue makes the node a spin button over the box's value.
func (s *SpinBox) accessValue(c *AccessContext) {
	c.Node.Role = a11y.RoleSpinButton
	c.Node.Value = &a11y.Value{Min: min(s.Min, s.Max), Max: max(s.Min, s.Max), Step: s.step(), Now: s.value, Text: s.format(s.value)}
	c.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
}

// AccessRequest carries out an assistive technology request on part key of the SpinBox (AccessActor).
func (s *SpinBox) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || s.Disabled() {
		return false
	}
	switch {
	case r.Kind == a11y.SetValue:
		s.change(r.Number)
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		s.change(s.value + s.step())
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		s.change(s.value - s.step())
	default:
		return false
	}
	return true
}

// Access describes the Spinner to assistive technology (Accessible).
func (s *Spinner) Access(c *AccessContext) {
	if !s.running {
		return
	}
	c.Node.Role = a11y.RoleProgressBar
	c.Node.States |= a11y.Busy
}

// Access describes the CommandPalette to assistive technology (Accessible).
func (p *CommandPalette) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleDialog
	c.Node.Name = stringsOf(p).CommandPalette
	if p.Label != "" {
		c.Node.Name = p.Label
	}
}

// accessPopups lists the layers of the last tree that are shown in
// native popup windows, for the Windows adapter, which serves each one
// from its own window (internal/a11ypopup). A layer is listed when its
// window has a native handle and its widget gave the tree one top node;
// otherwise it stays in the top-level window's part of the tree.
func (r *Root) accessPopups() []a11ypopup.Popup {
	var out []a11ypopup.Popup
	for _, l := range r.layers {
		if !l.native || l.win == nil || l.win.Closed() {
			continue
		}
		nw, ok := l.win.(interface{ Native() uintptr })
		if !ok || nw.Native() == 0 {
			continue
		}
		b := l.Widget.WidgetBase()
		if b.hidden || b.acc == nil || b.acc.seen != r.accBuild || len(b.acc.top) != 1 {
			continue
		}
		x, y := l.win.Position()
		out = append(out, a11ypopup.Popup{Node: b.acc.top[0], Native: nw.Native(), X: float64(x), Y: float64(y)})
	}
	return out
}
