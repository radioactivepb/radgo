# 2. Layout

The program is [radui/examples/tour/02-layout](../../radui/examples/tour/02-layout/main.go). Run it with `go run ./radui/examples/tour/02-layout`.

<img src="../../radui/examples/tour/02-layout/testdata/window.png" width="420" alt="A text field with an Add button, three checkboxes and a status line">

Screens are made of rows and columns. A child takes the size it needs. `Grow` gives it the room that is left over, and `WithPadding` keeps the content off the window's edges.

```go
input := widget.Row(widget.Grow(name, 1), add)
```

```go
return widget.Column(
	widget.NewHeading("Packing list"),
	input,
	widget.Grow(items, 1),
	widget.NewLabel("Nothing to pack yet"),
).WithPadding(widget.Pad(16))
```

The field takes the width the button leaves, and the items take the height the rest leaves, which keeps the status line at the bottom. Nothing here works yet.

A `Label` on a field is what a screen reader calls it. Tests find widgets by that name too.

```go
name := widget.NewTextField("Something to pack")
name.Label = "New item" // what a screen reader calls it
```

Previous: [A window](01-window.md). Next: [State](03-state.md).
