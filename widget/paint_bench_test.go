package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
)

// BenchmarkRootPaint times a full repaint of a busy window, to weigh
// what painting in columns (stripCanvas) costs.
func BenchmarkRootPaint(b *testing.B) {
	for _, scale := range []float64{1, 2} {
		b.Run(fmt.Sprint(scale), func(b *testing.B) {
			host := newTestHost(1440, 900)
			host.scale = scale
			r := NewRoot(host, testTheme(b, Light))
			list := NewList(500, func(i int) string { return fmt.Sprint("row ", i, " some text to paint in the list") })
			list.Grow = 1
			area := NewTextArea()
			var long string
			for i := 0; i < 200; i++ {
				long += fmt.Sprintf("line %d of the text area with a good deal more text on it to fill its width\n", i)
			}
			area.SetText(long)
			area.Grow = 1
			var btns []Widget
			for i := 0; i < 12; i++ {
				btns = append(btns, NewButton(fmt.Sprint("Button ", i), nil))
			}
			row := Row(list, area)
			row.Grow = 1
			r.SetContent(Column(Row(btns...), row).WithPadding(Pad(8)))
			s := gfx.NewSurface(int(1440*scale), int(900*scale))
			r.Paint(s)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r.Paint(s)
			}
		})
	}
}
