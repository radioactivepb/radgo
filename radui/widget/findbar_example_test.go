package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// A find bar over a code editor: put the FindBar where the editor would
// have gone. Primary+F, F3, Enter and Escape then work inside it; a
// program can drive it the same way.
func ExampleNewFindBar() {
	code := widget.NewCodeEditor()
	code.SetText("let x = 1\nlet y = x + 1\n")
	find := widget.NewFindBar(code, nil)
	_ = widget.Column(widget.NewLabel("main.go"), widget.Grow(find, 1))

	find.Open() // what Primary+F does
	find.SetQuery("x")
	cur, total := find.Matches()
	fmt.Println(cur, "of", total)
	find.Next() // Enter or F3
	start, end := code.Selection()
	fmt.Println(code.Text()[start:end], "at", code.Buffer().Pos(start))
	find.Close() // Escape
	// Output:
	// 1 of 2
	// x at {1 8}
}

// Replace All is one undo step; with Regexp the replacement can use the
// match's groups.
func ExampleFindBar_ReplaceAll() {
	notes := widget.NewTextArea()
	notes.SetText("call 555-1234 or 555-9876")
	find := widget.NewFindBar(notes, nil)
	find.OpenReplace()
	find.SetOptions(widget.FindOptions{Regexp: true})
	find.SetQuery(`(\d{3})-(\d{4})`)
	find.SetReplacement("$2-$1")
	fmt.Println(find.ReplaceAll(), notes.Text())
	notes.Undo()
	fmt.Println(notes.Text())
	// Output:
	// 2 call 1234-555 or 9876-555
	// call 555-1234 or 555-9876
}

// A document view is searched paragraph by paragraph; put it in a
// ScrollView and pass that as the content, so matches scroll into view.
// A DocView is read-only, so the bar has no replacement field.
func ExampleNewFindBar_docView() {
	doc := widget.NewMarkdownView("# Notes\n\nAlpha and *alpha*.\n\n- not ALPHA_1\n")
	find := widget.NewFindBar(doc, widget.NewScrollView(doc))
	find.Open()
	find.SetOptions(widget.FindOptions{WholeWord: true})
	find.SetQuery("alpha")
	_, total := find.Matches()
	fmt.Println(total)
	// Output:
	// 2
}

// In a RichEditor a replacement keeps the formats of the text it
// replaces.
func ExampleNewFindBar_richEditor() {
	ed := widget.NewRichEditor(nil)
	ed.SetMarkdown("Meet on **Monday**, not on [Monday](https://example.com).")
	find := widget.NewFindBar(ed, nil)
	find.OpenReplace()
	find.SetQuery("Monday")
	find.SetReplacement("Friday")
	fmt.Println(find.ReplaceAll())
	fmt.Print(ed.Markdown())
	// Output:
	// 2
	// Meet on **Friday**, not on [Friday](https://example.com).
}
