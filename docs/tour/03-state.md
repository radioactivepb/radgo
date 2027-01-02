# 3. State

The program is [radui/examples/tour/03-state](../../radui/examples/tour/03-state/main.go). Run it with `go run ./radui/examples/tour/03-state`.

<img src="../../radui/examples/tour/03-state/testdata/window.png" width="420" alt="The list with Passport ticked and 1 of 3 packed">

Keep what your app knows in plain Go that does not import RadUI. Here that is the [packing](../../radui/examples/tour/packing/packing.go) package, which is tested like any other code, without a window.

```go
type Item struct {
	Name   string
	Packed bool
}
```

The window shows that state and changes it. After a change, `refresh` builds the checkboxes again.

```go
add := func() {
	if list.Add(name.Text()) {
		name.SetText("")
		refresh()
	}
	root.SetFocus(name) // ready for the next one
}
name.OnSubmit = func(string) { add() }
```

Callbacks run on the UI goroutine, so they may touch widgets directly. For slow work use `Root.Go`, which runs it elsewhere and comes back when it is done. When several widgets show one value, [observable values](../../radui/docs/mvvm.md) keep them in step.

Previous: [Layout](02-layout.md). Next: [Lists](04-lists.md).
