package pagelayout

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
)

func longMarkdown() string {
	var sb strings.Builder
	sb.WriteString("# Report\n\nIntro with a [link](https://example.com/page) and **bold** text.\n\n")
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&sb, "## Section %d\n\n", i)
		for j := 0; j < 3; j++ {
			sb.WriteString("A paragraph of ordinary prose that wraps over several lines so the page has realistic text on it, with *emphasis* and `code` here and there. ")
			sb.WriteString("It keeps going for a while to make the paragraph tall enough.\n\n")
		}
	}
	return sb.String()
}

func TestPageBreaksAvoidLines(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	view := widget.NewMarkdownView(longMarkdown())
	breaks := Lay(view, th, 600, 900, 1).Breaks
	if len(breaks) < 3 {
		t.Fatalf("breaks %v", breaks)
	}
	// No break falls inside a line of text.
	widget.Walk(view, func(w widget.Widget) bool {
		rt, ok := w.(*widget.RichText)
		if !ok {
			return true
		}
		r := rt.WindowRect()
		edges := append([]float64{r.Y, r.Y + r.H}, rt.LineBreaks()...)
		for i := 2; i < len(edges); i++ {
			edges[i] += r.Y
		}
		for _, b := range breaks[1 : len(breaks)-1] {
			if b > r.Y+0.5 && b < r.Y+r.H-0.5 {
				ok := false
				for _, e := range edges {
					if e-0.5 < b && b < e+0.5 {
						ok = true
					}
				}
				if !ok {
					t.Errorf("break %v cuts through text at %v", b, r)
				}
			}
		}
		return false
	})
}
