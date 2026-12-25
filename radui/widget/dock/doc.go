// Package dock lays out panels the user can move, as IDE-style editors
// and CAD apps do: tab groups and splits around an optional central
// widget, with the layout saved and restored as plain data.
//
// A Layout says where every panel is: a tree of Nodes (tab groups and
// splits) docked in the window, floating windows, auto-hidden panels and
// closed ones. It has toml and json tags, so an app keeps it with its
// settings, next to its widget.SavedState, and gives it back at the next
// start. A Layout read from a settings file is checked before use: a
// damaged or hand-edited one is cleaned up (unknown panels dropped, sizes
// made sane) or refused with ErrBadLayout, and one over the limits
// (DefaultMaxDepth, DefaultMaxNodes, DefaultMaxFloats) with ErrTooLarge.
// Neither the user nor the app can take a Dock past those limits, so it
// always takes back its own Layout.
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
// Panels float in windows of their own (Options.Floating can change
// that). The rest is off until its option is set: floating inside the
// window (FloatWindowsOrInside), a center area for documents (Documents),
// panels that hide at the sides (AutoHide), and docks that share their
// panels (Link).
// They work together; "All together" below says how.
//
// Only the content a group shows is in the widget tree: that of a
// background tab, or of an auto-hidden panel that is in, has no Root. A
// terminal there (package widget/terminal) still takes its program's
// output and answers its queries, as the panel is still in the window; a
// closed panel's does not. When the Dock changes, the content of a panel
// that did not move stays in the tree, undisturbed.
//
// # Floating panels
//
// A panel floats in a tool window of its own (widget.Root.OpenToolWindow)
// when the user drags its tab out of every window, or picks Float in the
// group's menu; Dock.Float does it from code. The window stays above the
// dock's window, is left out of the task bar, and hides and closes with
// it. A floating window takes dropped panels as the dock does, so it can
// hold tab groups and splits (Float.Group): a drop on a group's tabs or
// middle adds a tab, one on its sides or near the window's edge splits
// it. In the menu, Move to Window moves a panel into another floating
// window, and the Move to Start, End, Top and Bottom commands of a panel
// in a window with other panels move it within that window. F6 moves
// between a window's groups. Dragging a panel back onto the dock, or
// Dock in the menu, docks it again. The window's close button closes its
// panels (each OnClose may refuse; a NoClose panel is docked). Layout
// keeps each floating window's areas and size, and on X11, Windows and
// macOS its place and monitor. A Dock taken out of its window closes its
// floating windows, and opens them again when it is shown again; while
// the dock's window shows a modal dialog they take no input.
// A floating window is drawn by the same window.Options.Renderer as the
// dock's window. It opens opaque, also when the dock's window is
// see-through (window.Options.Translucent); an app that wants it
// see-through calls SetTranslucent on the window of the panel's content,
// again each time the panel floats.
//
// A floating window needs a window.Window host: elsewhere, unless
// Options.Floating is FloatWindowsOrInside, Float reports false and a
// Layout's floating panels are docked. Dragging a tab out floats it only where the
// platform tells a drop from a cancel (see widget.Drag.DroppedOutside);
// Wayland compositors that do not report a drop on nothing leave the menu
// as the way to float. FloatNone keeps every panel docked, and
// Panel.NoFloat a single one.
//
// # Floating inside the window
//
// An app without a window system to ask for windows (a framebuffer app,
// a test host) can set Options.Floating to FloatWindowsOrInside. A
// floating panel is then
// drawn over the dock, inside it: it has a title bar, a close button and
// a corner to resize it, holds tab groups and splits as a floating
// window does, and stacks above the panels that floated before it. A
// press on it, or the focus moving into it, brings it to the front. The
// keyboard does all of this: Tab reaches the title bar and the corner,
// where the arrow keys (with Shift, in larger steps) move and resize the
// panel; Enter on the title bar opens its menu, and the group menu has
// the same Move Window and Resize Window commands beside Dock. F6 goes
// through its groups after the docked ones and the strips. Layout keeps
// each place (Float.Inside). There is nothing to drag a tab out of, so
// Float in the group's menu, or Dock.Float, is how a panel starts to
// float.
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
// # Linked windows
//
// An app with several windows (widget.App.OpenWindow) links their Docks
// by giving them one Link, and the user moves panels between them: by
// dragging a tab or a grip from one window onto the other's Dock, or with
// "Move to <window title>" in a group's menu. The Panel moves, its
// Content with its state:
//
//	shared := &dock.Link{}
//	main := dock.New(mainPanels, mainLayout, &dock.Options{Center: editor, Link: shared})
//	tools := dock.New(toolPanels, toolLayout, &dock.Options{Link: shared})
//
// Give the windows' Options the same Renderer, if they have one.
//
// Each Dock's Layout names only the panels it holds: save them all, from
// OnChange, which every Dock a change touched calls. At the next start,
// SetLayout brings each panel a Layout names to that Dock, whichever
// window is restored first. A panel's home is the Dock it was given to by
// New, AddPanel or Options.NewPanel; when a window closes, the panels it
// has on loan go back home, and those it lent stay where they are. The
// same happens to a Dock taken out of a window that stays open (the app
// showed another widget in its place): it leaves the Link, so that no
// panel is held by a Dock nobody sees, and joins again when it is shown
// again, without the panels it gave back. A Dock on a hidden page of
// widget.Tabs is still in its window and keeps them.
// ResetLayout calls a Dock's own panels home. If the app ends with its
// main window, call App.Quit from that window's OnClose, so that the
// windows closing one by one do not send the panels home before the next
// start:
//
//	r.OnClose = func() bool { r.App().Quit(); return true }
//
// Docks of different Links, or of none, take nothing from each other. A
// Dock refuses a panel whose ID it already has, so two windows of the
// same kind can each keep a panel "outline".
//
// # All together
//
// Documents float, split and tabbed with other panels, in windows and in
// frames inside the window, and "Move to Center" in a group's menu or
// Dock.MoveToCenter brings them back. Dock.ActiveDocument follows the
// focus into them. Where a Layout's floating group cannot float, its
// documents open in the center and its other panels dock at the end.
//
// Only docked panels outside the center area are auto-hidden: documents,
// tools in the center and floating panels stay as they are, and a hidden
// panel moved into the center or a floating window is pinned there. A
// document in a group whose other panels are hidden keeps the group open.
// A tab's position in its group counts the hidden panels between the
// tabs, so pinning one puts it back between the same neighbours.
//
// Panels, documents and hidden panels move to a linked Dock from wherever
// they are, and arrive docked and pinned where they are dropped (or in a
// floating window of that Dock, or next to a hidden panel, with it). A
// Panel keeps its Modified mark. One that comes home goes back to its
// tab, strip or floating window. A document moves only between Docks that
// both have Options.Documents, or neither, since the Dock that has it
// removes it when it is closed: then it is in neither Dock. The home
// Dock's methods, such as Close, RemovePanel, SetModified and AutoHide,
// act on a panel on loan where it is.
//
// # Status
//
// Experimental: new in 0.3 (radgo #42). New in 0.6 (radgo #96) are split
// floating windows (Float.Group), Options.Floating, the center area
// with Options.Documents, Options.AutoHide and Options.Link, with what
// belongs to each. The API may change before it is marked stable.
package dock
