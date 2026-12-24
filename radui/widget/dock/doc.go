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
// # Documents
//
// With Options.Documents the center area holds panels, as an IDE's
// editor area does, and Options.Center, if set, shows while it is empty.
// The app opens and removes panels while it runs with Dock.AddPanel and
// Dock.RemovePanel; a Panel with Document set opens in the center, and
// closing it removes it (to ask about unsaved changes first, see
// RemovePanel). Dock.SetModified marks a tab with a dot, and
// Dock.ActiveDocument names the document that commands such as Save
// apply to.
//
// The user tabs documents together, splits the center into several
// groups (drag a tab to a side of a group, or "Split to End" and "Split
// to Bottom" in its menu), and drags panels in and out of the area.
// Within 16 logical pixels inside the area's edge a drop goes beside the
// whole area instead of splitting a group in it, as a side of the empty
// center does; the middle of the empty center opens the panel there.
//
// Dock.Layout lists the documents by ID where they are. To have them
// back at the next start, set Options.NewPanel: SetLayout calls it for
// each ID the Dock does not have (at most Options.MaxPanels of them), so
// an ID should say what to open, such as a file's path, within MaxIDLen
// bytes. SetLayout and ResetLayout never remove an open document.
//
//	d := dock.New(tools, def, &dock.Options{Documents: true, Center: welcome, NewPanel: openDocument})
//	d.SetLayout(settings.Dock)          // opens the saved documents
//	if d.Panel(path) == nil {
//		d.AddPanel(openDocument(path)) // and one from the command line
//	}
//	d.Show(path)
//
// # Status
//
// Experimental: new in 0.3 (radgo #42), documents in 0.6 (radgo #96);
// the API may change before it is marked stable.
package dock
