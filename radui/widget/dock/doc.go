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
// # Linked windows
//
// An app with several windows (widget.App.OpenWindow) links their Docks
// by giving them one Group, and the user moves panels between them: by
// dragging a tab or a grip from one window onto the other's Dock, or with
// "Move to <window title>" in a group's menu. The Panel moves, its
// Content with its state:
//
//	shared := &dock.Group{}
//	main := dock.New(mainPanels, mainLayout, &dock.Options{Center: editor, Group: shared})
//	tools := dock.New(toolPanels, toolLayout, &dock.Options{Group: shared})
//
// Each Dock's Layout names only the panels it holds: save them all, from
// OnChange, which every Dock a change touched calls. At the next start,
// SetLayout brings each panel a Layout names to that Dock, whichever
// window is restored first. A panel's home is the Dock whose New it was
// given to; when a window closes, the panels it has on loan go back home,
// and those it lent stay where they are. ResetLayout calls a Dock's own
// panels home. If the app ends with its main window, call App.Quit from
// that window's OnClose, so that the windows closing one by one do not
// send the panels home before the next start:
//
//	r.OnClose = func() bool { r.App().Quit(); return true }
//
// Docks of different Groups, or of none, take nothing from each other. A
// Dock refuses a panel whose ID it already has, so two windows of the
// same kind can each keep a panel "outline".
//
// # Status
//
// Experimental: new in 0.3 (radgo #42), Group in 0.6 (radgo #96); the
// API may change before it is marked stable.
package dock
