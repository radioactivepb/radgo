package widget

import "testing"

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
