package markdown

import (
	"runtime"
	"strings"
	"testing"
)

// paddingBomb is a table of cols columns followed by rows one-cell rows,
// each of which Parse would pad to cols cells.
func paddingBomb(cols, rows int) []byte {
	var b strings.Builder
	b.WriteString(strings.Repeat("|a", cols) + "|\n")
	b.WriteString(strings.Repeat("|-", cols) + "|\n")
	b.WriteString(strings.Repeat("a\n", rows))
	return []byte(b.String())
}

func countKind(doc *Node, k Kind) int {
	n := 0
	doc.Walk(func(x *Node, entering bool) bool {
		if entering && x.Kind == k {
			n++
		}
		return true
	})
	return n
}

// TestTablePaddingBounded is the regression test for issue #205: short
// rows were padded to the header's column count without limit, so 1000
// columns and 1000 rows in 6 KB of input made a million cell nodes and
// hundreds of megabytes of garbage.
func TestTablePaddingBounded(t *testing.T) {
	const cols, rows = 1000, 1000
	src := paddingBomb(cols, rows)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	doc := Parse(src, nil)
	runtime.ReadMemStats(&after)
	alloc := after.TotalAlloc - before.TotalAlloc

	cells := countKind(doc, TableCell)
	// The header's cells plus one written cell and the padding per row.
	tableRows := countKind(doc, TableRow) - 1
	if want := cols + tableRows*cols; cells != want {
		t.Errorf("%d cells in %d body rows, want %d", cells, tableRows, want)
	}
	if padded := tableRows * (cols - 1); padded > DefaultMaxPaddedCells {
		t.Errorf("%d padded cells, want at most DefaultMaxPaddedCells (%d)", padded, DefaultMaxPaddedCells)
	}
	if tableRows != DefaultMaxPaddedCells/(cols-1) {
		t.Errorf("table has %d body rows, want %d", tableRows, DefaultMaxPaddedCells/(cols-1))
	}
	t.Logf("Parse of %d bytes allocated %d bytes", len(src), alloc)
	// DefaultMaxPaddedCells cells cost about 25 MB; the unbounded parse
	// allocated about 375 MB.
	const limit = 64 << 20
	if alloc > limit {
		t.Errorf("Parse of %d bytes allocated %d bytes, want at most %d", len(src), alloc, limit)
	}
}

// TestTablePaddingLimit checks what happens at the limit: rows that fit
// stay in the table, the first row that does not ends it and starts a
// paragraph, the budget is shared by every table in the document, and
// rows with all their cells are never counted.
const tbl1 = "<table>\n<thead>\n<tr>\n<th>a</th>\n<th>b</th>\n<th>c</th>\n</tr>\n</thead>\n<tbody>\n" +
	"<tr>\n<td>x</td>\n<td></td>\n<td></td>\n</tr>\n</tbody>\n</table>\n"

func TestTablePaddingLimit(t *testing.T) {
	opt := GFM
	opt.MaxPaddedCells = 4
	// Each one-cell row needs 2 padded cells: two rows fit, the third
	// ends the table.
	src := "| a | b | c |\n|---|---|---|\n| 1 | 2 | 3 |\n| x |\n| y |\n| z |\nmore\n\n| d | e | f |\n|---|---|---|\n| 4 | 5 | 6 |\n| w |\n"
	got := string(ToHTML([]byte(src), &opt))
	want := "<table>\n<thead>\n<tr>\n<th>a</th>\n<th>b</th>\n<th>c</th>\n</tr>\n</thead>\n<tbody>\n" +
		"<tr>\n<td>1</td>\n<td>2</td>\n<td>3</td>\n</tr>\n" +
		"<tr>\n<td>x</td>\n<td></td>\n<td></td>\n</tr>\n" +
		"<tr>\n<td>y</td>\n<td></td>\n<td></td>\n</tr>\n" +
		"</tbody>\n</table>\n" +
		"<p>| z |\nmore</p>\n" +
		"<table>\n<thead>\n<tr>\n<th>d</th>\n<th>e</th>\n<th>f</th>\n</tr>\n</thead>\n<tbody>\n" +
		"<tr>\n<td>4</td>\n<td>5</td>\n<td>6</td>\n</tr>\n" +
		"</tbody>\n</table>\n" +
		"<p>| w |</p>\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	// Zero means the default: the same input keeps every row.
	opt.MaxPaddedCells = 0
	doc := Parse([]byte(src), &opt)
	if n := countKind(doc, TableRow); n != 9 {
		t.Errorf("default limit: %d table rows, want 9", n)
	}

	// A negative value means no limit: all 2000 rows stay in the table.
	opt.MaxPaddedCells = -1
	doc = Parse(paddingBomb(50, 2000), &opt)
	if n := countKind(doc, TableRow); n != 2001 {
		t.Errorf("negative limit: %d table rows, want 2001", n)
	}

	// In a blockquote and a list item the over-budget row becomes a
	// paragraph inside the container.
	opt.MaxPaddedCells = 2
	for _, c := range []struct{ name, src, want string }{
		{"blockquote", "> | a | b | c |\n> |---|---|---|\n> | x |\n> | y |\n> more\n",
			"<blockquote>\n" + tbl1 + "<p>| y |\nmore</p>\n</blockquote>\n"},
		{"list", "- | a | b | c |\n  |---|---|---|\n  | x |\n  | y |\n- next\n",
			"<ul>\n<li>\n" + tbl1 + "| y |</li>\n<li>next</li>\n</ul>\n"},
	} {
		if got := string(ToHTML([]byte(c.src), &opt)); got != c.want {
			t.Errorf("%s: got\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}

// TestTableCellEscapeRange checks a cell's source range when it has
// "\|" escapes (radlib-go #223: its End was one byte early per escape).
func TestTableCellEscapeRange(t *testing.T) {
	src := "| a | b |\n|-|-|\n| x \\| y \\|| \\|z |\n"
	doc := Parse([]byte(src), &GFM)
	checkTree(t, []byte(src), doc)
	var cells []string
	doc.Walk(func(n *Node, entering bool) bool {
		if entering && n.Kind == TableCell {
			cells = append(cells, src[n.Start:n.End])
		}
		return true
	})
	want := []string{"a", "b", `x \| y \|`, `\|z`}
	if strings.Join(cells, "^") != strings.Join(want, "^") {
		t.Errorf("cells at %q, want %q", cells, want)
	}
}
