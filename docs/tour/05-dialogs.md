# 5. Dialogs

The program is [radui/examples/tour/05-dialogs](../../radui/examples/tour/05-dialogs/main.go). Run it with `go run ./radui/examples/tour/05-dialogs`.

<img src="../../radui/examples/tour/05-dialogs/testdata/window.png" width="420" alt="A question over the list: Remove Wool socks from the list?">

`Alert`, `Confirm` and `Prompt` cover most questions. They do not block: the answer arrives in a function.

```go
root.Confirm("Remove item?", "Remove "+list.Items[i].Name+" from the list?", "Remove", "", func(yes bool) {
```

```go
root.Prompt("Rename item", "", list.Items[i].Name, "Rename", func(text string, ok bool) {
```

For anything else, make a `Dialog` with a body of your own and add its buttons.

```go
d := widget.NewDialog("Remove packed items?",
	widget.NewParagraph(fmt.Sprintf("%d packed items leave the list.", n)))
d.AddCancelButton("", nil)
d.AddButton("Remove", widget.ButtonDanger, func() bool {
```

A button's function returns true to close the dialog.

Previous: [Lists](04-lists.md). Next: [Menus and commands](06-menus.md).
