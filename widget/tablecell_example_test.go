package widget_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/widget"
)

// A download manager's table: a check box to pick downloads, the name
// after a file icon, a progress bar and a status badge. Cell still gives
// every cell's text, which screen readers read.
func ExampleTable_PaintCell() {
	type download struct {
		name   string
		picked bool
		done   float64
		failed bool
	}
	rows := []*download{{"a.iso", true, 1, false}, {"b.zip", false, 0.4, false}, {"c.tar", false, 0.1, true}}
	status := func(d *download) string {
		switch {
		case d.failed:
			return "Failed"
		case d.done >= 1:
			return "Done"
		}
		return "Downloading"
	}
	fileIcon := widget.Icon(func(p *widget.Painter, r gfx.Rect, c gfx.Color) { p.StrokeRound(r.Inset(2), 2, 1.5, c) })

	t := widget.NewTable([]widget.TableColumn{
		{Width: 32, Align: text.AlignCenter, Clickable: true},
		{Title: "Name", NoHide: true},
		{Title: "Progress", Width: 120},
		{Title: "Status", Width: 110},
	}, len(rows), func(row, col int) string {
		d := rows[row]
		switch col {
		case 0:
			if d.picked {
				return "Picked"
			}
			return "Not picked"
		case 1:
			return d.name
		case 2:
			return fmt.Sprintf("%.0f%%", d.done*100)
		}
		return status(d)
	})
	t.PaintCell = func(p *widget.Painter, c widget.TableCell) bool {
		d := rows[c.Row]
		switch c.Col {
		case 0:
			st := widget.CheckOff
			if d.picked {
				st = widget.CheckOn
			}
			c.PaintCheck(p, st)
		case 1:
			c.PaintIcon(p, fileIcon)
		case 2:
			c.PaintProgress(p, d.done)
		default:
			kind := widget.BadgeNeutral
			switch c.Text {
			case "Failed":
				kind = widget.BadgeDanger
			case "Done":
				kind = widget.BadgeSuccess
			}
			c.PaintBadge(p, kind)
		}
		return true
	}
	// A click on the check box, or Space on the row, toggles it.
	t.OnCellClick = func(row, col int) {
		rows[row].picked = !rows[row].picked
		t.Refresh()
	}
	t.ColumnMenu = true // right-click the header to show or hide columns
	t.OnCellClick(1, 0)
	fmt.Println(t.Cell(1, 0), t.Cell(1, 2), t.Cell(2, 3))
	// Output: Picked 40% Failed
}

// Columns can be hidden by the app (Hidden, ShowColumn) or by the user
// from the header's menu. A hidden column keeps its index and width.
func ExampleTable_ShowColumn() {
	t := widget.NewTable([]widget.TableColumn{
		{Title: "Name", NoHide: true},
		{Title: "Size", Width: 80},
		{Title: "Permissions", Width: 100, Hidden: true},
	}, 0, func(row, col int) string { return "" })
	t.ShowColumn(1, false)
	t.ShowColumn(2, true)
	// The same items can go in a View menu, which the keyboard reaches.
	for _, it := range t.ColumnMenuItems() {
		fmt.Println(it.Label, *it.Checked, it.Disabled)
	}
	fmt.Println(t.Columns[1].Width)
	// Output:
	// Name true true
	// Size false false
	// Permissions true false
	// 80
}
