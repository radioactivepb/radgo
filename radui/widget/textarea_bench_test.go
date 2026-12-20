package widget

import "testing"

// BenchmarkTextAreaType types one character into a large text in a
// TextArea, then lays it out and paints.
func BenchmarkTextAreaType(b *testing.B) {
	src := bigMarkdown()
	ta := NewTextArea()
	ta.SetText(src)
	r, h := newTestRoot(b, 800, 600, ta)
	ta.Focus()
	at := len(src) / 2
	ta.Select(at, at)
	r.Frame()
	r.Layout()
	r.Paint(h.Framebuffer())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		typeText(r, "x")
		r.Frame()
		r.Layout()
		r.Paint(h.Framebuffer())
	}
}
