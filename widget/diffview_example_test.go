package widget_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/text/diff"
	"git.radon.win/radon/radlib-go/v2/text/highlight/grammars"
	"git.radon.win/radon/radlib-go/v2/text/highlight/themes"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/syntax"
)

// A "file changed on disk" compare view: the saved text against the
// editor's, coloured as Go, side by side.
func ExampleDiffView() {
	saved := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"
	edited := "package main\n\nfunc main() {\n\tprintln(\"hello\")\n\tprintln(\"bye\")\n}\n"

	dv := widget.NewDiffView()
	g, theme := grammars.ForFile("main.go", ""), themes.ForMode(false)
	dv.SetStylers(syntax.New(g, theme), syntax.New(g, theme))
	if err := dv.SetTexts(saved, edited, nil); err != nil {
		fmt.Println(err)
		return
	}
	dv.SetSideBySide(true)
	fmt.Println(dv.ChangeCount(), "change in", len(dv.FilePatch().Hunks), "hunk")
	// Output: 1 change in 1 hunk
}

// A git client's diff pane: a patch from git diff, with a button on each
// hunk and a context-menu command for the selected lines.
func ExampleDiffView_actions() {
	p, err := diff.Parse([]byte("diff --git a/x.txt b/x.txt\n--- a/x.txt\n+++ b/x.txt\n@@ -1,2 +1,2 @@\n-old\n+new\n same\n"), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	dv := widget.NewDiffView()
	dv.HunkActions = []widget.DiffAction{{Label: "Stage Hunk", Run: func(lines []widget.DiffLine) {
		fmt.Println("stage hunk", lines[0].Hunk, "with", len(lines), "changed lines")
	}}}
	dv.LineActions = []widget.DiffAction{{Label: "Stage Lines", Run: func(lines []widget.DiffLine) {
		for _, l := range lines {
			fmt.Printf("stage %v %q\n", l.Op, l.Text)
		}
	}}}
	dv.SetPatch(p.Files[0])

	// What the user would do with the mouse: select the added line and
	// choose Stage Lines from the context menu.
	dv.SelectLines([]widget.DiffLine{{Hunk: 0, Index: 1}})
	dv.Menu()[0].Action()
	// Output: stage insert "new\n"
}
