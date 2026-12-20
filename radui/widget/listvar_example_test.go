package widget_test

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// A chat: messages of any length as wrapped paragraphs, the view stuck
// to the newest one, and older history loaded above without the view
// moving.
func ExampleList_SetVariableHeight() {
	messages := []string{"Hi!", "Did you see the build from last night? It failed on the 32-bit runner again."}
	chat := widget.NewList(len(messages), nil)
	chat.Row = func(i int, reuse widget.Widget) widget.Widget {
		p, _ := reuse.(*widget.Label)
		if p == nil {
			p = widget.NewParagraph("")
		}
		p.SetText(messages[i]) // a new text relayouts: the row is measured again
		return p
	}
	chat.SetVariableHeight(true)
	chat.StickToBottom = true

	// A new message: appended rows scroll into view while the user is
	// at the end.
	receive := func(m string) {
		messages = append(messages, m)
		chat.InsertRows(len(messages)-1, 1)
	}
	// Older history at the top: what is on screen stays where it is.
	loadOlder := func(older []string) {
		messages = append(append([]string(nil), older...), messages...)
		chat.InsertRows(0, len(older))
	}
	receive("Yes, fixed in the next one.")
	loadOlder([]string{"Morning.", "Morning! Coffee?"})
}

// Mail previews painted by hand: MeasureRow gives each row's height
// for the width the list has, and is called only for rows that come on
// screen, so 100,000 messages cost no more than a screenful.
func ExampleList_MeasureRow() {
	type mail struct{ from, preview string }
	inbox := make([]mail, 100_000)
	inbox[0] = mail{"Ana", "The quarterly numbers are in, and they are better than we hoped."}

	layout := func(l *widget.List, i int, width float64) *text.Layout {
		t := l.Theme()
		return t.Body().Layout(inbox[i].preview, text.Options{MaxWidth: width - 2*t.Padding})
	}
	list := widget.NewList(len(inbox), nil)
	list.EstimatedRowHeight = 64
	list.MeasureRow = func(i int, width float64) float64 {
		t := list.Theme()
		return t.ControlHeight + layout(list, i, width).Height + t.Padding
	}
	list.PaintRow = func(p *widget.Painter, i int, r gfx.Rect, st widget.RowState) {
		t := p.Theme
		p.DrawText(t.Face(widget.Bold, 0), inbox[i].from, r.X+t.Padding, r.Y+t.Padding, t.Text)
		p.DrawLayout(layout(list, i, r.W), r.X+t.Padding, r.Y+t.ControlHeight, t.TextMuted)
	}
	list.SetVariableHeight(true)
	// After the data of a row changed, measure it again:
	inbox[0].preview = "Updated: the numbers are final."
	list.RefreshRow(0)
}
