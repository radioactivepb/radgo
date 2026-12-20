package syntax_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/syntax"
)

// A Markdown editor with highlighting, and a preview whose code blocks
// are coloured by language.
func Example() {
	dark := false
	editor := widget.NewTextArea()
	editor.SetStyler(syntax.New(grammars.ForFile("note.md", ""), themes.ForMode(dark)))
	preview := widget.NewMarkdownView("```go\nfunc main() {}\n```\n")
	preview.Highlight = syntax.CodeBlocks(nil, themes.ForMode(dark))
	preview.Rebuild()
	editor.OnChange = preview.SetMarkdown
	fmt.Println(editor.Styler() != nil)
	// Output: true
}

// Styles can be adjusted after the theme: here every comment is also
// struck through, and backgrounds are dropped.
func ExampleHighlighter_Style() {
	h := syntax.New(grammars.Grammar("go"), themes.LightPlus())
	h.Style = func(line int, run widget.TextStyle, scopes []string) widget.TextStyle {
		run.Background = gfx.Color{}
		for _, s := range scopes {
			if strings.HasPrefix(s, "comment") {
				run.Strikethrough = true
			}
		}
		return run
	}
	h.TextChanged(0, 0, "x := 1 // old\n")
	for _, st := range h.StyleLine(0, "x := 1 // old") {
		if st.Strikethrough {
			fmt.Printf("struck %d-%d\n", st.Start, st.End)
		}
	}
	// Output: struck 7-13
}
