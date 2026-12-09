// Package widget is radui-go's retained widget toolkit: a tree of
// widgets laid out with flex-style rows and columns, themed (light and
// dark), and driven by the same explicit poll loop as package window.
//
// A Root binds a widget tree to a window. Feed it the window's events and
// call Frame once per loop iteration; it lays out, paints and presents
// only when something changed:
//
//	app := window.NewApp()
//	w, _ := app.NewWindow(window.Options{Title: "hello"})
//	th, _ := widget.NewTheme(widget.Light)
//	root := widget.NewRoot(w, th)
//	root.SetContent(widget.Column(
//		widget.NewLabel("Hello"),
//		widget.NewButton("Quit", func() { w.Close() }),
//	))
//	widget.Run(app, root)
//
// Widgets embed Base, which holds the tree links, the widget's rectangle
// and its layout hints, and supplies defaults for the Widget methods. A
// custom widget embeds Base and overrides what it needs: Measure and
// Arrange for layout, Paint for drawing and Event for input. Sizes and
// coordinates are logical pixels; the Painter applies the window's
// scale. Each widget's rectangle is relative to its parent.
//
// Keyboard focus: one widget at a time has the keyboard (Root.Focus).
// Tab and Shift+Tab move it through the focusable widgets of the top
// layer that takes the keyboard, in tree order, skipping hidden,
// disabled and zero-size ones. A RadioGroup is one Tab stop (its
// checked radio, or its first when none is checked) and the arrow keys
// move inside it. A click gives the focus to the nearest focusable
// widget under the pointer, except on a menu bar, whose menus hand it
// back. Root.Push remembers where the focus was, and a modal layer
// takes it away from anything below; Root.Pop gives it back if the
// layer had it and that widget can still take it. Escape calls Dismiss
// on the top layer that takes the keyboard, and goes no further down
// than a modal layer. Hiding or disabling the focused widget, or a
// container around it, moves the focus to the nearest ancestor that
// can take it (a Tabs whose page was hidden), or clears it.
//
// Everything runs on the goroutine that owns the window. Nothing in the
// package is global: two Roots, or two apps, never share state.
package widget
