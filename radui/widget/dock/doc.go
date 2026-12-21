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
// # Status
//
// Experimental: new in 0.3 (radgo #42); the API may change before it is
// marked stable. Floating panels come in a later part: until then every
// panel stays docked.
package dock
