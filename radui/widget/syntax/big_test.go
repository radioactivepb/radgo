package syntax

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// bigGo returns about 10 MB of Go in 200,000 lines.
func bigGo() string {
	var b strings.Builder
	for i := 0; b.Len() < 10<<20; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&b, "func f%d(x int) int { // a comment about f%d and its job\n", i, i)
		case 1:
			fmt.Fprintf(&b, "\treturn x * %d + len(\"string literal %d here\") // more\n", i, i)
		case 2:
			b.WriteString("}\n")
		default:
			b.WriteString("// a line of comment text, long enough to look like real code\n")
		}
	}
	return b.String()
}

var bigGoSrc string

// BenchmarkCodeEditorBigHighlight types in a 10 MB Go file with a
// Highlighter on the editor (radui-go issue #115): a keystroke plus a
// frame and a paint, at the start, the middle and the end.
func BenchmarkCodeEditorBigHighlight(b *testing.B) {
	if bigGoSrc == "" {
		bigGoSrc = bigGo()
	}
	theme, err := testtheme.New(widget.Light)
	if err != nil {
		b.Skip(err)
	}
	open := func() (*widget.CodeEditor, *widget.Root, *host) {
		c := widget.NewCodeEditor()
		c.SetText(bigGoSrc)
		c.SetStyler(New(grammars.Default().ForFile("x.go", ""), themes.LightPlus()))
		h := &host{fb: gfx.NewSurface(600, 400)}
		r := widget.NewRoot(h, theme)
		r.SetContent(c)
		r.Layout()
		c.Focus()
		frame(b, r, h)
		return c, r, h
	}
	b.Run("open", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			open()
		}
	})
	for _, at := range []string{"start", "mid", "end"} {
		for _, what := range []string{"type", "enter"} {
			b.Run(what+"-"+at, func(b *testing.B) {
				c, r, h := open()
				p := map[string]int{"start": 0, "mid": len(bigGoSrc) / 2, "end": len(bigGoSrc)}[at]
				c.Select(p, p)
				for !c.Styler().(*Highlighter).Advance(1 << 20) {
				}
				frame(b, r, h)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if what == "enter" {
						r.Handle(window.KeyEvent{Key: window.KeyEnter, Pressed: true})
						r.Handle(window.KeyEvent{Key: window.KeyEnter})
					} else {
						r.Handle(window.TextEvent{Text: "x"})
					}
					frame(b, r, h)
				}
			})
		}
	}
}

func frame(b testing.TB, r *widget.Root, h *host) {
	if err := r.Frame(); err != nil {
		b.Fatal(err)
	}
	r.Paint(h.fb)
}
