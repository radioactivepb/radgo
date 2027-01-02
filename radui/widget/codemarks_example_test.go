package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Diagnostics as a language server publishes them, with positions in
// UTF-16 code units, shown as wavy underlines and gutter marks that
// follow the user's edits until the next publish.
func ExampleCodeEditor_SetDecorations() {
	code := widget.NewCodeEditor()
	code.MarkerColumn = true
	code.SetText("s := \"ü\"\nx := undefinedName\n")
	type diagnostic struct {
		line, startChar, endChar int // a language server's range on one line
		severity                 int // 1 error, 2 warning
		message                  string
	}
	publish := func(ds []diagnostic) {
		snap := code.Buffer().Snapshot()
		var decos []widget.CodeDecoration
		var marks []widget.GutterMark
		for _, d := range ds {
			start := snap.OffsetUnits(buffer.Pos{Line: d.line, Col: d.startChar}, buffer.UTF16)
			end := snap.OffsetUnits(buffer.Pos{Line: d.line, Col: d.endChar}, buffer.UTF16)
			kind, col := widget.GutterError, gfx.RGB(220, 50, 47)
			if d.severity == 2 {
				kind, col = widget.GutterWarning, gfx.RGB(181, 137, 0)
			}
			decos = append(decos, widget.CodeDecoration{Start: start, End: end, Style: widget.TextStyle{Wavy: col}, Tip: d.message})
			marks = append(marks, widget.GutterMark{Line: d.line, Kind: kind, Tip: d.message})
		}
		code.SetDecorations("diagnostics", decos)
		code.SetGutterMarks("diagnostics", marks)
	}
	publish([]diagnostic{{1, 5, 18, 1, "undefined: undefinedName"}})

	// The user adds a line at the top: the underline moves with the text.
	code.Replace(0, 0, "package main\n")
	d := code.Decorations("diagnostics")[0]
	fmt.Printf("%q at line %d\n", code.Text()[d.Start:d.End], code.GutterMarks("diagnostics")[0].Line)

	// A debugger's breakpoints, toggled by clicks in the marker column.
	code.OnGutterClick = func(line int, b window.Button) {
		if b != window.ButtonLeft {
			return
		}
		var marks []widget.GutterMark
		removed := false
		for _, m := range code.GutterMarks("breakpoints") { // where they are now
			if m.Line == line {
				removed = true
				continue
			}
			marks = append(marks, m)
		}
		if !removed {
			marks = append(marks, widget.GutterMark{Line: line, Kind: widget.GutterBreakpoint})
		}
		code.SetGutterMarks("breakpoints", marks)
	}
	// Output:
	// "undefinedName" at line 2
}

// Completions from a language server, which answers on another
// goroutine: OnComplete sends the request and returns nil, and the
// answer is shown from the UI goroutine with ShowCompletions.
func ExampleCodeEditor_ShowCompletions() {
	var root *widget.Root // the Root of the editor's window
	code := widget.NewCodeEditor()
	code.CompleteOn = "." // the server's trigger characters
	code.AutoComplete = true
	type item struct{ label, detail, insert string }
	request := func(line, char int, answer func([]item)) {
		// Send textDocument/completion over radlib-go's net/jsonrpc and
		// call answer with the result; here, at once.
		go answer([]item{{"Println", "func(a ...any)", "Println"}, {"Printf", "func(format string, a ...any)", "Printf"}})
	}
	code.OnComplete = func(offset int) []widget.CompletionItem {
		p := code.Buffer().Snapshot().PosUnits(offset, buffer.UTF16)
		request(p.Line, p.Col, func(items []item) {
			root.Post(func() {
				var out []widget.CompletionItem
				for _, it := range items {
					out = append(out, widget.CompletionItem{Label: it.label, Detail: it.detail, Text: it.insert})
				}
				code.ShowCompletions(offset, out) // dropped if the user moved on
			})
		})
		return nil
	}
	code.OnCompleted = func(it widget.CompletionItem) {
		// Apply the item's additional edits (an import), if any.
	}
}

// An editor knows whether its text is saved, also after undo and redo.
func ExampleCodeEditor_MarkSaved() {
	code := widget.NewCodeEditor()
	code.SetText("one\n") // as read from a file
	code.MarkSaved()
	cancel := code.WatchModified(func(modified bool) {
		fmt.Println("modified:", modified) // such as for a dot in the title
	})
	defer cancel()

	code.Replace(0, 0, "zero\n")
	code.Undo() // back to the saved text
	code.Redo()
	code.MarkSaved() // after writing the file
	// Output:
	// modified: true
	// modified: false
	// modified: true
	// modified: false
}
