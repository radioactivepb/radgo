package main

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/syntax"
)

func demoMarkdown(g *gallery) widget.Widget {
	const src = "# Notes\n\nType here. **Bold**, *italic*, `code` and [links](https://example.com).\n\n- [x] Task lists\n- [ ] Tick this box\n\n> A quote\n\n| Item | Count |\n|------|------:|\n| Tea  |     2 |\n\n## More\n\nScroll either side and the other follows.\n"
	editor := widget.NewTextArea()
	editor.SetText(src)
	editor.Label = "Markdown source"
	preview := widget.NewMarkdownView(src)
	preview.OnLink = func(target any) { g.say("Link: " + target.(string)) }
	preview.OnReplace = func(start, end int, s string) { editor.Replace(start, end, s) }
	editor.OnChange = func(s string) {
		if s != preview.Markdown() {
			preview.SetMarkdown(s)
		}
	}
	scroll := widget.NewScrollView(widget.Padded(widget.PadXY(12, 4), preview))
	sync := widget.NewScrollSync(editor, preview, scroll)
	editor.OnScroll = func(gfx.Point) { sync.EditorScrolled() }
	scroll.OnScroll = func(gfx.Point) { sync.PreviewScrolled() }

	split := widget.NewSplitView(widget.Horizontal, editor, scroll)
	split.MinH, split.MaxH = 240, 240
	return split
}

func demoDocView(g *gallery) widget.Widget {
	text := func(s string) []widget.Span { return []widget.Span{{Text: s}} }
	return widget.NewDocView(
		widget.Block{Kind: widget.BlockHeading, Level: 2, Spans: text("A report")},
		widget.Block{Kind: widget.BlockParagraph, Spans: text("Built from blocks, not from markup.")},
		widget.Block{Kind: widget.BlockList, Ordered: true, Start: 1, Tight: true, Children: []widget.Block{
			{Kind: widget.BlockItem, Children: []widget.Block{{Kind: widget.BlockParagraph, Spans: text("Measure")}}},
			{Kind: widget.BlockItem, Children: []widget.Block{{Kind: widget.BlockParagraph, Spans: text("Cut")}}},
		}},
		widget.Block{Kind: widget.BlockQuote, Children: []widget.Block{
			{Kind: widget.BlockParagraph, Spans: text("Twice and once.")},
		}},
	)
}

func demoRichEditor(g *gallery) widget.Widget {
	editor := widget.NewRichEditor(nil)
	if err := editor.SetMarkdown("## Letter\n\nSelect words and press the buttons, or **Ctrl+B**.\n"); err != nil {
		g.say(err.Error())
	}
	editor.Label = "Letter"
	var buttons []widget.Widget
	for _, action := range editor.FormatActions() {
		buttons = append(buttons, action.ToolButton())
	}
	bar := widget.NewToolbar(buttons...)
	bar.SetOverflow(true) // a narrow window folds the rest into a menu
	editor.Grow = 1
	column := widget.Column(bar, editor)
	column.MinH, column.MaxH = 220, 220
	return column
}

func demoCodeEditor(g *gallery) widget.Widget {
	editor := widget.NewCodeEditor()
	editor.SetText("package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfor i := range 3 {\n\t\tfmt.Println(\"line\", i)\n\t}\n}\n")
	colours := func() *highlight.Theme { return themes.ForMode(g.root.Theme().Scheme == widget.Dark) }
	code := syntax.New(grammars.ForFile("main.go", ""), colours())
	editor.SetStyler(code)
	g.recolor = append(g.recolor, func() { // from Root.OnThemeChange
		code.SetTheme(colours())
		editor.Restyle()
	})
	editor.SetDirection(widget.DirLTR)
	editor.Label = "main.go"
	editor.MinH, editor.MaxH = 200, 200
	return editor
}

func demoDiff(g *gallery) widget.Widget {
	before := "one\ntwo\nthree\nfour\n"
	after := "one\n2\nthree\nfour\nfive\n"
	diff := widget.NewDiffView()
	if err := diff.SetTexts(before, after, nil); err != nil {
		g.say(err.Error())
	}
	side := widget.NewCheckbox("Side by side", diff.SetSideBySide)
	diff.Label = "Changes"
	diff.MinH, diff.MaxH = 160, 160
	return widget.Column(side, diff)
}

func demoFindBar(g *gallery) widget.Widget {
	area := widget.NewTextArea()
	area.SetText(strings.Repeat("The quick brown fox jumps over the lazy dog.\n", 4))
	area.Label = "Text"
	find := widget.NewFindBar(area, area)
	find.MinH, find.MaxH = 170, 170
	open := widget.NewButton("Find", find.Open)
	replace := widget.NewButton("Replace", find.OpenReplace)
	return widget.Column(widget.Row(open, replace), find)
}
