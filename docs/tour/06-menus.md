# 6. Menus and commands

The program is [radui/examples/tour/06-menus](../../radui/examples/tour/06-menus/main.go). Run it with `go run ./radui/examples/tour/06-menus`.

<img src="../../radui/examples/tour/06-menus/testdata/window.png" width="420" alt="A context menu on a row, with Rename F2 and Remove Delete">

Write each command once, as an `Action`, with its shortcuts. Then show it wherever it belongs.

```go
removeItem := widget.NewAction("item.remove", "Remove", remove)
removeItem.SetShortcuts("Delete", "Backspace") // a Mac's delete key is Backspace
```

`root.AddActions` makes the shortcuts work in the whole window. `MenuItem` puts an action in a menu and `Button` makes a button of it.

```go
menus := widget.NewMenuBar().
	AddMenu("List", clearPacked.MenuItem(), widget.Sep(), quit.MenuItem()).
	AddMenu("Item", renameItem.MenuItem(), removeItem.MenuItem())
```

```go
rows.ContextMenu = func() []*widget.MenuItem {
	return []*widget.MenuItem{renameItem.MenuItem(), removeItem.MenuItem()}
}
```

Disabling an action greys it out everywhere and stops its shortcut.

```go
removeItem.SetEnabled(selected)
```

Write `Primary` in a shortcut for Command on macOS and Control elsewhere. On macOS the menu bar moves to the system's.

Previous: [Dialogs](05-dialogs.md). Next: [Files](07-files.md).
