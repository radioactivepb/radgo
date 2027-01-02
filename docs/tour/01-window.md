# 1. A window

The program is [radui/examples/tour/01-window](../../radui/examples/tour/01-window/main.go). Run it with `go run ./radui/examples/tour/01-window`.

<img src="../../radui/examples/tour/01-window/testdata/window.png" width="420" alt="A window with a heading, a line of text and a Quit button">

`RunApp` opens a window, makes the theme, runs the event loop and returns when the window closes. You give it a function that builds what the window shows.

```go
err := widget.RunApp(context.Background(), &widget.AppOptions{
	Window: window.Options{Title: "Packing", Width: 420, Height: 320},
}, newView)
```

That function returns a tree of widgets. Here it is a column of three.

```go
func newView(root *widget.Root) widget.Widget {
	return widget.Column(
		widget.NewHeading("Packing list"),
		widget.NewLabel("Nothing to pack yet"),
		widget.NewButton("Quit", root.Close),
	).WithPadding(widget.Pad(16)).WithAlign(widget.AlignStart)
}
```

A window's content reaches its edges, so padding is yours to add. `root` is the window's `Root`: it closes the window, moves the keyboard focus, shows dialogs and more.

Next: [Layout](02-layout.md).
