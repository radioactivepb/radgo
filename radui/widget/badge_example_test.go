package widget_test

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

// A file manager's path bar: clicking a segment opens that folder, and
// in edit mode the user types a path.
func ExampleNewBreadcrumb() {
	dir := "/home/josh/notes/2026"
	segments := func() []string {
		return append([]string{"/"}, strings.Split(strings.Trim(dir, "/"), "/")...)
	}
	bar := widget.NewBreadcrumb(segments()...)
	bar.SetIcon(0, icon.Folder)
	open := func(d string) {
		dir = path.Clean(d) // slash paths, as the segments are
		bar.SetSegments(segments()...)
		bar.SetIcon(0, icon.Folder)
	}
	bar.OnSelect = func(i int) {
		open("/" + strings.Join(segments()[1:i+1], "/"))
	}
	bar.Editable = true
	bar.EditText = func() string { return dir }
	bar.OnSubmit = open
	_ = widget.Column(bar, widget.Grow(widget.NewList(0, nil), 1))

	bar.OnSelect(2) // what a click on "josh" does
	fmt.Println(dir, bar.Segments())
	bar.OnSubmit("/tmp/") // what typing a path and Enter do
	fmt.Println(dir, bar.Segments())
	// Output:
	// /home/josh [/ home josh]
	// /tmp [/ tmp]
}

// Unread counts beside the chats in a sidebar, and a status word.
func ExampleNewCountBadge() {
	unread := widget.NewCountBadge(3)
	unread.SetLabel("3 unread messages") // what a screen reader says
	beta := widget.NewBadge("Beta")
	_ = widget.Row(widget.NewLabel("Team chat"), widget.NewSpacer(), unread, beta)

	unread.SetCount(250)
	fmt.Printf("%q\n", unread.Text())
	unread.SetCount(0) // shows nothing now
	fmt.Printf("%q\n", unread.Text())
	// Output:
	// "99+"
	// ""
}

// Removable tags on a note: the chip asks, the app removes the tag and
// the chip.
func ExampleNewChip() {
	tags := []string{"work", "urgent", "q3"}
	row := widget.Row()
	for _, tag := range tags {
		c := widget.NewChip(tag)
		c.Icon = icon.Tag
		c.OnRemove = func() {
			tags = slices.DeleteFunc(tags, func(t string) bool { return t == tag })
			row.Remove(c)
		}
		row.Add(c)
	}
	// A filter chip toggles.
	images := widget.NewChip("Images")
	images.Selectable = true
	images.OnSelect = func(on bool) { fmt.Println("images only:", on) }

	row.Children()[1].(*widget.Chip).OnRemove() // what a click on its cross does
	fmt.Println(tags, len(row.Children()))
	// Output:
	// [work q3] 2
}

// A list that says why it is empty, with the obvious next step.
func ExampleList_SetPlaceholder() {
	var notes []string
	list := widget.NewList(len(notes), func(i int) string { return notes[i] })
	empty := widget.NewEmptyState(icon.FileText, "No notes yet", "Notes you write appear here.")
	empty.SetAction("New note", func() {
		notes = append(notes, "Untitled")
		list.SetCount(len(notes)) // the placeholder goes away
	})
	list.SetPlaceholder(empty)

	empty.Action().Click()
	fmt.Println(notes, list.Count())
	// Output:
	// [Untitled] 1
}
