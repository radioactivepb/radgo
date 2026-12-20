package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/text"
)

// List and Table drop their cached row and cell layouts when the theme
// changes the font (#219).
func TestIssue219ListTableThemeChange(t *testing.T) {
	l := NewList(5, func(i int) string { return fmt.Sprint("row ", i) })
	r, _ := newTestRoot(t, 500, 300, l)
	r.Frame()
	before := l.textCache[0]
	big := r.Theme().WithTokens(Tokens{FontSize: 28})
	r.SetTheme(big)
	r.Frame()
	want := big.Body().Layout("row 0", text.Options{})
	if after := l.textCache[0]; after == nil || after.Height < want.Height*0.9 {
		t.Errorf("list row 0 after SetTheme: height %.1f (old %.1f), want about %.1f", heightOf(after), before.Height, want.Height)
	}

	tb := NewTable([]TableColumn{{Title: "A", Width: 200}, {Title: "B", Width: 200}}, 5,
		func(row, col int) string { return fmt.Sprint("row ", row) })
	r2, _ := newTestRoot(t, 500, 300, tb)
	r2.Frame()
	r2.SetTheme(r2.Theme().WithTokens(Tokens{FontSize: 28}))
	r2.Frame()
	if after := tb.cells[[2]int{0, 0}]; after == nil || after.Height < want.Height*0.9 {
		t.Errorf("table cell (0,0) after SetTheme: height %.1f, want about %.1f", heightOf(after), want.Height)
	}
}

func heightOf(l *text.Layout) float64 {
	if l == nil {
		return -1
	}
	return l.Height
}
