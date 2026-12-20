package widget

import (
	"strings"
	"testing"
)

func bigMarkdown() string {
	var sb strings.Builder
	for sb.Len() < 88<<10 {
		sb.WriteString(mdSample)
	}
	return sb.String()
}

// BenchmarkMarkdownEdit types one character into a large note shown in
// a MarkdownView, then lays it out and paints, as a live preview does.
func BenchmarkMarkdownEdit(b *testing.B) {
	src := bigMarkdown()
	v := NewMarkdownView(src)
	r, h := newTestRoot(b, 800, 600, NewScrollView(v))
	r.Frame()
	r.Layout()
	r.Paint(h.Framebuffer())
	at := len(src) / 2
	at += strings.IndexByte(src[at:], '\n')
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		src = src[:at] + "x" + src[at:]
		v.SetMarkdown(src)
		r.Frame()
		r.Layout()
		r.Paint(h.Framebuffer())
	}
}
