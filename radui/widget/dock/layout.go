package dock

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// Side says where a moved panel goes relative to a group, or to the
// whole dock (Dock.Move).
type Side uint8

const (
	// Tab puts the panel into the group, as a tab. It is not valid for
	// the dock's edges.
	Tab Side = iota
	// Start puts it before the group horizontally: at the left, or at
	// the right in a right-to-left layout.
	Start
	// End puts it after the group horizontally: at the right, or at the
	// left in a right-to-left layout.
	End
	// Top puts it above the group.
	Top
	// Bottom puts it below the group.
	Bottom
)

// String returns the side's name, such as "Start".
func (s Side) String() string {
	switch s {
	case Tab:
		return "Tab"
	case Start:
		return "Start"
	case End:
		return "End"
	case Top:
		return "Top"
	case Bottom:
		return "Bottom"
	}
	return fmt.Sprintf("Side(%d)", uint8(s))
}

// axis returns the axis a split for s runs along.
func (s Side) axis() widget.Axis {
	if s == Top || s == Bottom {
		return widget.Vertical
	}
	return widget.Horizontal
}

// before reports whether s puts the new group before its neighbour.
func (s Side) before() bool { return s == Start || s == Top }

// Node is one area of a Layout: a tab group of panels when Children is
// empty, else a split of Children along Axis.
type Node struct {
	// Axis is the direction a split's Children run in: widget.Horizontal
	// for side by side, widget.Vertical for one above the other.
	// Ignored for a tab group.
	Axis widget.Axis `toml:"axis,omitempty" json:"axis,omitempty"`
	// Children are a split's areas, in order: left to right (right to
	// left in a right-to-left layout) or top to bottom. Empty for a tab
	// group.
	Children []Node `toml:"children,omitempty" json:"children,omitempty"`
	// Panels are a tab group's panel IDs in tab order. A split has
	// none.
	Panels []string `toml:"panels,omitempty" json:"panels,omitempty"`
	// Selected is the ID of the group's shown panel; empty, or an ID
	// not in Panels, means the first.
	Selected string `toml:"selected,omitempty" json:"selected,omitempty"`
	// Center marks the center area, where Options.Center goes. A Layout
	// has one at most. Without Options.Documents it has no Panels and no
	// Children. With Documents it may have either: Panels as a tab
	// group, or Children as a split of the area into several groups;
	// Options.Center shows while it has neither.
	Center bool `toml:"center,omitempty" json:"center,omitempty"`
	// Size is the area's size along its parent split's Axis, in logical
	// pixels; zero, a negative size, NaN and infinity mean DefaultSize,
	// and sizes over about a million pixels are capped. For a Fill area
	// it is instead its share of the room the other areas leave, as
	// widget.Pane.Size is; zero counts as 1. Ignored for Layout.Root
	// and floating groups.
	Size float64 `toml:"size,omitempty" json:"size,omitempty"`
	// Fill makes the area share the room the others leave, as
	// widget.Pane.Fill does.
	Fill bool `toml:"fill,omitempty" json:"fill,omitempty"`
	// Unpinned are the IDs of a tab group's Panels that are
	// auto-hidden: each is a tab on a strip along one side of the dock
	// instead of in the group, and goes back into it when pinned. A
	// group with every panel unpinned takes no room. IDs not in Panels
	// are dropped, and so are documents and the panels in the center
	// (Options.Documents), which are never auto-hidden. Without
	// Options.AutoHide the list is ignored.
	Unpinned []string `toml:"unpinned,omitempty" json:"unpinned,omitempty"`
	// Edge is the side of the strip that shows Unpinned: Start, End or
	// Bottom; another side is ErrBadLayout. Zero lets the Dock choose
	// by where the group is. It has no effect when Unpinned is empty.
	Edge Side `toml:"edge,omitempty" json:"edge,omitempty"`
}

// Float is one floating window of a Layout: its areas and its window.
type Float struct {
	// Group is what the window holds: a tab group (a Node with Panels
	// and no Children), or a split with Children, as Layout.Root is,
	// but without a Center. Splits in a floating window are
	// Experimental and new in 0.6: a Dock of radgo 0.5 or earlier
	// refuses a Layout that has one with ErrBadLayout.
	Group Node `toml:"group" json:"group"`
	// Window is the window's size, and its position where the platform
	// tells (widget.SavedWindow); Maximized and Fullscreen are ignored.
	// SetLayout drops a size or position out of range (see
	// widget.MaxSavedWindowSide, MaxSavedWindowPos and
	// MaxSavedMonitorName), and the position where its monitor is gone.
	Window widget.SavedWindow `toml:"window" json:"window"`
	// Inside is where the panel is when it floats inside the window
	// (Options.InWindowFloat); zero where it never did. SetLayout drops
	// a negative, huge or NaN value. A Dock that opens windows keeps it
	// as it is. Experimental.
	Inside FloatRect `toml:"inside,omitzero" json:"inside,omitzero"`
}

// Layout is where every panel of a Dock is: docked in Root (pinned, or
// auto-hidden: Node.Unpinned), floating, or closed. Get it with
// Dock.Layout, keep it with the app's settings and give it back to
// Dock.SetLayout at the next start. It is plain data with toml (and
// json) tags, as widget.SavedState is.
//
// The zero Layout has no panels docked.
type Layout struct {
	// Version is the layout format's version, LayoutVersion when the
	// Dock made it; zero reads as 1.
	Version int `toml:"version" json:"version"`
	// Root is the docked area.
	Root Node `toml:"root" json:"root"`
	// Floating are the floating windows.
	Floating []Float `toml:"floating,omitempty" json:"floating,omitempty"`
	// Closed are the IDs of panels the user closed; Dock.Show brings
	// them back.
	Closed []string `toml:"closed,omitempty" json:"closed,omitempty"`
}

// LayoutVersion is the Layout format a Dock writes. SetLayout refuses a
// later one. Splits in a floating window (Float.Group) did not change
// it: a layout without them is read by radgo 0.5 as before, and one
// with them is refused there with ErrBadLayout.
const LayoutVersion = 1

// Limits on a Layout given to SetLayout, which may come from a settings
// file that was damaged or edited by hand, and on panel IDs. Options
// can change the three Default limits.
const (
	// MaxIDLen is the most bytes in a panel ID.
	MaxIDLen = 256
	// DefaultSize is the size of a new group across its split, and of
	// a Node whose Size is zero, in logical pixels.
	DefaultSize = 240
	// DefaultMaxDepth is how deep Nodes may nest: Layout.Root is at
	// depth 1.
	DefaultMaxDepth = 16
	// DefaultMaxNodes is how many Nodes Layout.Root and every Float's
	// Group may hold together, the Nodes under each included.
	DefaultMaxNodes = 256
	// DefaultMaxFloats is how many floating windows a Layout may have.
	DefaultMaxFloats = 32
	// DefaultMaxPanels is how many panels unknown to the Dock a Layout
	// may name when Options.NewPanel is set to make them.
	DefaultMaxPanels = 1024
)

// Errors SetLayout returns. ErrTooLarge wraps ErrBadLayout, so
// errors.Is(err, ErrBadLayout) matches both.
var (
	// ErrBadLayout: the layout is not one a Dock can show, such as a
	// Version above LayoutVersion, two Center nodes, a Center with
	// panels or Children without Options.Documents, a split with
	// panels, an Axis other than Horizontal or Vertical, a split with
	// unpinned panels, an Edge other than Start, End, Bottom or zero, or
	// a floating window with a Center or unpinned panels.
	ErrBadLayout = errors.New("dock: bad layout")
	// ErrTooLarge: the layout is over the Options' MaxDepth, MaxNodes,
	// MaxFloats or MaxPanels.
	ErrTooLarge = fmt.Errorf("dock: layout over limits: %w", ErrBadLayout)
)

// limits are the bounds a Layout is checked against, and whether its
// center may hold panels.
type limits struct {
	depth, nodes, floats, panels int
	documents                    bool
}

// over reports whether l is over lim in any way.
func (l limits) over(lim limits) bool {
	return l.depth > lim.depth || l.nodes > lim.nodes || l.floats > lim.floats
}

// outgrown reports whether l is over lim in a way that was was not, or
// was less.
func (l limits) outgrown(lim, was limits) bool {
	return l.depth > max(lim.depth, was.depth) || l.nodes > max(lim.nodes, was.nodes) || l.floats > max(lim.floats, was.floats)
}

func (o *Options) limits() limits {
	l := limits{depth: DefaultMaxDepth, nodes: DefaultMaxNodes, floats: DefaultMaxFloats, panels: DefaultMaxPanels}
	if o != nil {
		l.documents = o.Documents
		if o.MaxPanels > 0 {
			l.panels = o.MaxPanels
		}
		if o.MaxDepth > 0 {
			l.depth = o.MaxDepth
		}
		if o.MaxNodes > 0 {
			l.nodes = o.MaxNodes
		}
		if o.MaxFloats > 0 {
			l.floats = o.MaxFloats
		}
	}
	return l
}

// check reports whether l has a shape a Dock can show within lim:
// ErrTooLarge or ErrBadLayout, wrapped with the reason, or nil. It looks
// at structure only; panel IDs, sizes and selections are cleaned up by
// the model.
func check(l *Layout, lim limits) error {
	if l.Version < 0 || l.Version > LayoutVersion {
		return fmt.Errorf("%w: version %d", ErrBadLayout, l.Version)
	}
	if len(l.Floating) > lim.floats {
		return fmt.Errorf("%w: %d floating windows", ErrTooLarge, len(l.Floating))
	}
	c := checker{lim: lim}
	if err := c.node(&l.Root, 1); err != nil {
		return err
	}
	c.floating = true
	for i := range l.Floating {
		if err := c.node(&l.Floating[i].Group, 1); err != nil {
			return err
		}
	}
	return nil
}

type checker struct {
	lim      limits
	nodes    int
	centers  int
	floating bool // in a floating window's tree
}

func (c *checker) node(n *Node, depth int) error {
	if depth > c.lim.depth {
		return fmt.Errorf("%w: nested deeper than %d", ErrTooLarge, c.lim.depth)
	}
	c.nodes++
	if c.nodes > c.lim.nodes {
		return fmt.Errorf("%w: more than %d nodes", ErrTooLarge, c.lim.nodes)
	}
	if n.Axis != widget.Horizontal && n.Axis != widget.Vertical {
		return fmt.Errorf("%w: axis %d", ErrBadLayout, n.Axis)
	}
	if n.Center {
		if c.floating {
			return fmt.Errorf("%w: a floating window holds the center", ErrBadLayout)
		}
		c.centers++
		if c.centers > 1 {
			return fmt.Errorf("%w: two centers", ErrBadLayout)
		}
		if !c.lim.documents && (len(n.Panels) > 0 || len(n.Children) > 0) {
			return fmt.Errorf("%w: the center holds panels", ErrBadLayout)
		}
	}
	if len(n.Children) > 0 && len(n.Panels) > 0 {
		return fmt.Errorf("%w: a split holds panels", ErrBadLayout)
	}
	if c.floating && len(n.Unpinned) > 0 {
		return fmt.Errorf("%w: a floating window is auto-hidden", ErrBadLayout)
	}
	if len(n.Children) > 0 && len(n.Unpinned) > 0 {
		return fmt.Errorf("%w: a split is auto-hidden", ErrBadLayout)
	}
	if n.Edge != Tab && n.Edge != Start && n.Edge != End && n.Edge != Bottom {
		return fmt.Errorf("%w: auto-hide edge %d", ErrBadLayout, n.Edge)
	}
	for i := range n.Children {
		if err := c.node(&n.Children[i], depth+1); err != nil {
			return err
		}
	}
	return nil
}
