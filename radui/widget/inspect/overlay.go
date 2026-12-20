package inspect

import (
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// The overlay's colours are fixed, not the theme's, so they read the
// same over any app.
var (
	colOutline = gfx.RGBA(0, 150, 255, 90)
	colBadge   = gfx.RGBA(90, 90, 100, 230)
	colFocus   = gfx.RGBA(230, 110, 0, 240)
	colBadgeTx = gfx.RGB(255, 255, 255)
	colTarget  = gfx.RGBA(0, 120, 255, 40)
	colBounds  = gfx.RGB(0, 120, 255)
	colMargin  = gfx.RGBA(255, 160, 0, 90)
	colPadding = gfx.RGBA(40, 200, 90, 90)
	colFlash   = gfx.RGBA(255, 0, 160, 60)
	colPanel   = gfx.RGBA(24, 24, 28, 235)
	colPanelTx = gfx.RGB(235, 235, 235)
)

const fontSize = 12

// overlay fills the window. It draws the outlines and the Tab badges;
// its children are the highlight, the panel and the flashes, each
// placed by the Inspector (Inspector.place) so that only what changes
// is repainted.
type overlay struct {
	widget.Base
	in      *Inspector
	hover   *hoverBox
	panel   *panel
	flashes []*flashBox
}

func newOverlay(in *Inspector) *overlay {
	o := &overlay{in: in, hover: &hoverBox{}, panel: &panel{}}
	ws := []widget.Widget{o.hover}
	for range maxFlashes {
		f := &flashBox{}
		o.flashes = append(o.flashes, f)
		ws = append(ws, f)
	}
	ws = append(ws, o.panel)
	o.SetChildren(ws...)
	return o
}

// HitTest makes the overlay invisible to the pointer.
func (o *overlay) HitTest(gfx.Point) bool { return false }

// Measure takes the whole window.
func (o *overlay) Measure(c widget.Constraints) widget.Size {
	return widget.Size{W: c.MaxW, H: c.MaxH}
}

// Arrange leaves the children where the Inspector put them.
func (o *overlay) Arrange() {}

// Paint outlines every widget and numbers the Tab stops.
func (o *overlay) Paint(p *widget.Painter) {
	in := o.in
	var tops []widget.Widget
	if c := in.root.Content(); c != nil {
		tops = append(tops, c)
	}
	for _, l := range in.root.Layers() {
		if l != in.layer {
			tops = append(tops, l.Widget)
		}
	}
	for _, t := range tops {
		widget.Walk(t, func(w widget.Widget) bool {
			b := w.WidgetBase()
			if b.Hidden() {
				return false
			}
			if r := b.WindowRect(); !r.Empty() {
				p.StrokeRound(gfx.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1, H: r.H - 1}, 0, 1, colOutline)
			}
			return true
		})
	}
	face := o.Theme().Face(widget.Bold, fontSize-1)
	lh := face.Metrics().LineHeight()
	for i, w := range in.order {
		r := w.WidgetBase().WindowRect()
		s := strconv.Itoa(i + 1)
		bw := face.Advance(s) + 6
		c := colBadge
		if w == in.focus {
			c = colFocus
		}
		p.FillRound(gfx.Rect{X: r.X, Y: r.Y, W: bw, H: lh + 2}, 3, c)
		p.DrawText(face, s, r.X+3, r.Y+1, colBadgeTx)
	}
}

// hoverBox highlights the widget under the pointer: inner is its
// rectangle in the box, which is grown by its margin and 2 pixels.
type hoverBox struct {
	widget.Base
	inner           gfx.Rect
	margin, padding widget.Insets
}

func (h *hoverBox) HitTest(gfx.Point) bool { return false }

func (h *hoverBox) Paint(p *widget.Painter) {
	r, m := h.inner, h.margin
	out := gfx.Rect{X: r.X - m.Left, Y: r.Y - m.Top, W: r.W + m.Left + m.Right, H: r.H + m.Top + m.Bottom}
	band(p, out, r, colMargin)
	pd := h.padding
	in := gfx.Rect{X: r.X + pd.Left, Y: r.Y + pd.Top, W: r.W - pd.Left - pd.Right, H: r.H - pd.Top - pd.Bottom}
	if in.W < 0 || in.H < 0 {
		in = r
	}
	band(p, r, in, colPadding)
	p.Fill(in, colTarget)
	p.StrokeRound(gfx.Rect{X: r.X - 1, Y: r.Y - 1, W: r.W + 2, H: r.H + 2}, 0, 2, colBounds)
}

// band fills the part of out outside in.
func band(p *widget.Painter, out, in gfx.Rect, c gfx.Color) {
	for _, r := range subtract(out, in) {
		p.Fill(r, c)
	}
}

// flashBox tints an area a frame repainted; gen is its flash, 0 when
// unused.
type flashBox struct {
	widget.Base
	gen int
}

func (f *flashBox) HitTest(gfx.Point) bool { return false }

func (f *flashBox) Paint(p *widget.Painter) { p.Fill(f.Bounds(), colFlash) }

// panel shows the Inspector's report.
type panel struct {
	widget.Base
	lines []string
}

func (pn *panel) HitTest(gfx.Point) bool { return false }

const panelPad = 8

func (pn *panel) face() *text.Face { return pn.Theme().Face(widget.Mono, fontSize) }

// size is the panel's size for its lines.
func (pn *panel) size() widget.Size {
	f := pn.face()
	var w float64
	for _, l := range pn.lines {
		w = max(w, f.Advance(l))
	}
	h := f.Metrics().LineHeight() * float64(len(pn.lines))
	return widget.Size{W: w + 2*panelPad, H: h + 2*panelPad}
}

func (pn *panel) Paint(p *widget.Painter) {
	p.FillRound(pn.Bounds(), 6, colPanel)
	f := pn.face()
	lh := f.Metrics().LineHeight()
	for i, l := range pn.lines {
		p.DrawText(f, l, panelPad, panelPad+float64(i)*lh, colPanelTx)
	}
}

var roleNames = map[a11y.Role]string{
	a11y.RoleAlert: "alert", a11y.RoleButton: "button", a11y.RoleCheckBox: "check box",
	a11y.RoleCheckMenuItem: "check menu item", a11y.RoleColumnHeader: "column header",
	a11y.RoleComboBox: "combo box", a11y.RoleDialog: "dialog", a11y.RoleGroup: "group",
	a11y.RoleHeading: "heading", a11y.RoleImage: "image", a11y.RoleLabel: "label",
	a11y.RoleLink: "link", a11y.RoleList: "list", a11y.RoleListItem: "list item",
	a11y.RoleMenu: "menu", a11y.RoleMenuBar: "menu bar", a11y.RoleMenuItem: "menu item",
	a11y.RolePassword: "password", a11y.RoleProgressBar: "progress bar",
	a11y.RoleRadioButton: "radio button", a11y.RoleScrollView: "scroll view",
	a11y.RoleSeparator: "separator", a11y.RoleSlider: "slider", a11y.RoleSpinButton: "spin button",
	a11y.RoleSplitPane: "split pane", a11y.RoleStatusBar: "status bar", a11y.RoleTab: "tab",
	a11y.RoleTabList: "tab list", a11y.RoleTabPanel: "tab panel", a11y.RoleTable: "table",
	a11y.RoleTableCell: "table cell", a11y.RoleTableRow: "table row", a11y.RoleTerminal: "terminal",
	a11y.RoleTextArea: "text area", a11y.RoleTextField: "text field",
	a11y.RoleToggleButton: "toggle button", a11y.RoleToolBar: "tool bar", a11y.RoleTooltip: "tooltip",
	a11y.RoleTree: "tree", a11y.RoleTreeItem: "tree item", a11y.RoleWindow: "window",
}

func roleName(r a11y.Role) string {
	if s, ok := roleNames[r]; ok {
		return s
	}
	return "role " + strconv.Itoa(int(r))
}

var stateList = []struct {
	s    a11y.State
	name string
}{
	{a11y.Focusable, "focusable"}, {a11y.Focused, "focused"}, {a11y.Disabled, "disabled"},
	{a11y.Checkable, "checkable"}, {a11y.Checked, "checked"}, {a11y.Mixed, "mixed"},
	{a11y.Selectable, "selectable"}, {a11y.Selected, "selected"}, {a11y.Expandable, "expandable"},
	{a11y.Expanded, "expanded"}, {a11y.Pressed, "pressed"}, {a11y.Editable, "editable"},
	{a11y.ReadOnly, "read-only"}, {a11y.Multiline, "multiline"}, {a11y.Modal, "modal"},
	{a11y.Default, "default"}, {a11y.HasPopup, "has popup"}, {a11y.Busy, "busy"},
	{a11y.Active, "active"}, {a11y.Offscreen, "offscreen"}, {a11y.Horizontal, "horizontal"},
	{a11y.Vertical, "vertical"}, {a11y.MultiSelect, "multi-select"}, {a11y.Invalid, "invalid"},
}

func stateNames(s a11y.State) string {
	var out []string
	for _, e := range stateList {
		if s&e.s != 0 {
			out = append(out, e.name)
		}
	}
	return strings.Join(out, " ")
}
