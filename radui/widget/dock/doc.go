// Package dock lays out panels the user can move, as IDE-style editors
// and CAD apps do: tab groups and splits around an optional central
// widget, with the layout saved and restored as plain data.
//
// A Layout says where every panel is: a tree of Nodes (tab groups and
// splits) docked in the window, floating windows, and closed panels.
// It has toml and json tags, so an app keeps it with its settings, next
// to its widget.SavedState, and gives it back at the next start. A
// Layout read from a settings file is checked before use: a damaged or
// hand-edited one is cleaned up (unknown panels dropped, sizes made
// sane) or refused with ErrBadLayout, and one over the limits
// (DefaultMaxDepth, DefaultMaxNodes, DefaultMaxFloats) with ErrTooLarge.
//
// A Dock is the widget: New takes the Panels, the default Layout and
// Options (such as the Center widget). The user drags a tab, or a
// group's grip, to move panels, or uses the group's menu; Dock.Layout
// returns where everything is, to save from the app's close handler or
// from OnChange, and SetLayout puts it back:
//
//	d := dock.New([]*dock.Panel{
//		{ID: "files", Title: "Files", Content: files},
//		{ID: "terminal", Title: "Terminal", Content: term},
//	}, dock.Layout{Root: dock.Node{Axis: widget.Vertical, Children: []dock.Node{
//		{Axis: widget.Horizontal, Children: []dock.Node{
//			{Panels: []string{"files"}},
//			{Center: true, Fill: true},
//		}, Fill: true},
//		{Panels: []string{"terminal"}, Size: 200},
//	}}}, &dock.Options{Center: editor})
//	if err := d.SetLayout(settings.Dock); err != nil {
//		log.Print(err) // the default layout stays
//	}
//
// # Floating panels
//
// A panel floats in a tool window of its own (widget.Root.OpenToolWindow)
// when the user drags its tab out of every window, or picks Float in the
// group's menu; Dock.Float does it from code. The window stays above the
// dock's window, is left out of the task bar, and hides and closes with
// it. Dragging a tab onto a floating window adds it there as a tab;
// dragging it back onto the dock, or Dock in the menu, docks it again.
// The window's close button closes its panels (each OnClose may refuse;
// a NoClose panel is docked). Layout keeps each floating window's size,
// and on X11, Windows and macOS its place and monitor. A Dock taken out
// of its window closes its floating windows, and opens them again when
// it is shown again; while the dock's window shows a modal dialog they
// take no input.
//
// Floating needs a window.Window host: elsewhere Float reports false and
// a Layout's floating panels are docked. Dragging a tab out floats it
// only where the platform tells a drop from a cancel (see
// widget.Drag.DroppedOutside); Wayland compositors that do not report a
// drop on nothing leave the menu as the way to float. Options.NoFloat
// and Panel.NoFloat keep panels docked.
//
// # Auto-hide
//
// With Options.AutoHide, a panel or a whole group can be unpinned
// (Auto-hide and Auto-hide group in the group menu, Dock.AutoHide and
// Dock.AutoHideGroup from code) to a narrow strip on the start, end or
// bottom side of the dock, whichever it is nearest; on the side strips
// the titles are turned. Clicking a title on a strip, or Space or Enter
// on it, slides the panel out over the content, as wide or high as it
// was docked, without moving anything else. It goes away when the focus
// leaves it (a click elsewhere, Tab past its last widget, F6), on
// Escape, and on a second click on its title. It slides only where the
// Root plays transitions (widget.Root.Transitions) and motion is not
// reduced (widget.Root.ReducedMotion), else it appears at once.
//
// Pin, the pushpin in the panel's header or the menu's item, puts it
// back in its group, at its tab and size; Pin group does so for every
// panel of the group. By keyboard, F6 also stops at each strip, the
// arrow keys move along it, and the Menu key or Shift+F10 opens a
// panel's menu. Screen readers see each strip as a toolbar of buttons
// that are expanded while their panel is out.
//
// A Layout keeps the unpinned panels in their groups (Node.Unpinned and
// Node.Edge), so pinning puts them back after a restart too. A panel
// that floats and is docked again, or is closed and shown again, goes
// back to its strip while the app runs.
//
// Without Options.AutoHide nothing of this shows, and a Layout's
// unpinned panels are docked.
//
// # Status
//
// Experimental: new in 0.3 (radgo #42); the API may change before it is
// marked stable.
package dock
