# 4. Lists

The program is [radui/examples/tour/04-lists](../../radui/examples/tour/04-lists/main.go). Run it with `go run ./radui/examples/tour/04-lists`.

<img src="../../radui/examples/tour/04-lists/testdata/window.png" width="420" alt="The items in a list with one row selected">

Rebuilding every row is fine for ten items and slow for ten thousand. `List` only builds the rows in view and reuses them as it scrolls. You tell it how many rows there are, and `Row` returns the widget for one of them.

```go
rows.Row = func(i int, reuse widget.Widget) widget.Widget {
	row, _ := reuse.(*itemRow)
	if row == nil {
		row = newItemRow(list, func() { status.SetText(list.Summary()) })
	}
	row.show(i)
	return row
}
```

A reused row still shows its old item, so `show` sets everything again.

```go
func (r *itemRow) show(i int) {
	it := r.list.Items[i]
	r.i = i
	r.name.SetText(it.Name)
	r.box.SetLabel("Packed: " + it.Name)
	r.box.SetChecked(it.Packed)
}
```

When the data changes, tell the list which rows went in or out, so that the selection stays on the right item.

```go
list.Remove(i)
rows.RemoveRows(i, 1)
```

For columns use `Table`, and for nesting use `Tree`.

Previous: [State](03-state.md). Next: [Dialogs](05-dialogs.md).
