package widget

import (
	"testing"
	"unicode/utf8"
)

// #145: mapStyles agrees with codeRow.toDisp, and stays cheap with
// very many tabs and styles (it was O(styles x tabs)).
func TestMapStylesMatchesToDisp(t *testing.T) {
	const n = 60000
	var tabs []codeTab
	var st []TextStyle
	for k := 0; k < n; k++ {
		tabs = append(tabs, codeTab{src: 2 * k, extra: 3 + k%2})
		st = append(st, TextStyle{Start: 2*k + 1, End: 2*k + 2})
	}
	st = append(st, TextStyle{Start: 0, End: 2*n + 5})
	got := mapStyles(st, tabs)
	r := codeRow{tabs: tabs}
	for _, k := range []int{0, 1, 2, 777, n / 2, n - 1, n} {
		if k >= len(st) {
			continue
		}
		w := TextStyle{Start: r.toDisp(st[k].Start), End: r.toDisp(st[k].End)}
		if got[k].Start != w.Start || got[k].End != w.End {
			t.Fatalf("style %d: got %d-%d want %d-%d", k, got[k].Start, got[k].End, w.Start, w.End)
		}
	}
}

// #150: Replace inside a multi-byte character keeps the text valid.
func TestCodeEditorReplaceMidRune(t *testing.T) {
	c := NewCodeEditor()
	c.SetText("aé b")
	c.Replace(2, 2, "X")
	if got := c.Text(); got != "aXé b" || !utf8.ValidString(got) {
		t.Fatalf("got %q", got)
	}
	c.SetText("日本語")
	c.Replace(1, 4, "-")
	if got := c.Text(); !utf8.ValidString(got) || got != "-本語" {
		t.Fatalf("got %q", got)
	}
}
