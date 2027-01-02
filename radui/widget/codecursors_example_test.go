package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// Every place with the word at the caret gets a cursor, and then a caret
// is put at the start of each of three lines.
func ExampleCodeEditor_SelectAllMatches() {
	ed := widget.NewCodeEditor()
	ed.SetText("x := 1\ny := x\nprint(x)")
	ed.Select(0, 0)
	fmt.Println(ed.SelectAllMatches(), ed.Selections())

	ed.SelectColumns(0, 0, 2, 0)
	fmt.Println(ed.Selections())
	// Output:
	// 3 [{12 13} {20 21} {0 1}]
	// [{0 0} {7 7} {14 14}]
}
