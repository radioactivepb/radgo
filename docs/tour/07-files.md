# 7. Files

The program is [radui/examples/tour/07-files](../../radui/examples/tour/07-files/main.go). Run it with `go run ./radui/examples/tour/07-files`.

<img src="../../radui/examples/tour/07-files/testdata/window.png" width="420" alt="Save changes? with the buttons Don't Save, Cancel and Save">

A `DocumentController` does the file side of an app: New, Open, Save, Save As, the window's title, and "Save changes?". You give it a function that loads and one that saves.

```go
doc := widget.NewDocumentController(root, &widget.DocumentOptions{
	AppName:  "Packing",
	SaveName: "trip.txt",
	New:      func() { show(packing.List{}) },
```

```go
root.OnClose = doc.MayClose // asks about unsaved changes
edited = func() {
	doc.SetModified(true)
	changed()
}
```

Save with [sys/atomicfile](../../radlib/sys/atomicfile/README.md), so that a crash cannot leave half a file.

```go
f, err := atomicfile.Create(path, nil)
if err != nil {
	return err
}
defer f.Abort() // does nothing after Commit
if err := list.Write(f); err != nil {
	return err
}
return f.Commit()
```

A file is input from outside, so `packing.Read` refuses what it does not understand. An app built around an editor calls `DocumentController.SetEditor` in place of `SetModified`.

Previous: [Menus and commands](06-menus.md). Next: [Theme and settings](08-theme.md).
