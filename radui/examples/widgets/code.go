package main

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/v2/text/highlight/grammars"
	"git.radon.win/radon/radlib-go/v2/text/highlight/themes"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/syntax"
)

// codePage is a CodeEditor on a Go sample: line numbers, highlighting,
// indentation and a button that loads a large file to scroll through.
// It returns a hook for theme changes (the code colours follow light
// and dark).
func codePage(say func(string)) (widget.Widget, func(*widget.Theme)) {
	ed := widget.NewCodeEditor()
	ed.SetText(goSample + "\nfunc main() {\n\tGreet(\"Ada\", \"Grace\")\n}\n")
	hl := syntax.New(grammars.Grammar("go"), themes.LightPlus())
	ed.SetStyler(hl)
	pos := widget.NewLabel("Ln 1, Col 1")
	ed.OnSelect = func(start, end int) {
		p := ed.Buffer().Pos(end)
		col := ed.Buffer().Snapshot().Column(end, widget.DefaultCodeTabWidth) + 1
		s := fmt.Sprintf("Ln %d, Col %d", p.Line+1, col)
		if end > start {
			s += fmt.Sprintf(" (%d selected)", end-start)
		}
		pos.SetText(s)
	}

	tabs := widget.NewCheckbox("Indent with tabs", func(on bool) { ed.UseTabs = on })
	tabs.SetChecked(true)
	ed.UseTabs = true
	numbers := widget.NewCheckbox("Line numbers", func(on bool) {
		ed.HideLineNumbers = !on
		ed.Invalidate()
	})
	numbers.SetChecked(true)
	big := widget.NewButton("Load 20,000 lines", func() {
		ed.SetText(bigGo(20000))
		say("Loaded a 20,000-line file")
	})

	onTheme := func(t *widget.Theme) {
		hl.SetTheme(themes.ForMode(t.Scheme == widget.Dark))
		ed.Restyle()
	}
	page := widget.Column(
		widget.Row(tabs, numbers, big, widget.Grow(widget.NewLabel(""), 1), pos).WithAlign(widget.AlignCenter).WithGap(12),
		widget.Grow(ed, 1),
	).WithPadding(widget.Pad(16)).WithAlign(widget.AlignStretch)
	return page, onTheme
}

// bigGo returns n lines of Go-looking code.
func bigGo(n int) string {
	var b strings.Builder
	b.WriteString("package big\n\n")
	for i := 2; i < n; i += 6 {
		fmt.Fprintf(&b, "// F%d returns x times %d.\nfunc F%d(x int) int {\n\ts := \"line %d\"\n\t_ = s\n\treturn x * %d\n}\n", i, i, i, i, i)
	}
	return b.String()
}
