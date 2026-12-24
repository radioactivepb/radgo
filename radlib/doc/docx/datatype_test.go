package docx

import (
	"strings"
	"testing"
)

// A content type out of a file cannot end the Markdown image link.
func TestMarkdownImageType(t *testing.T) {
	d := &Document{}
	d.Add(&Paragraph{Runs: []Run{{Image: &Image{Data: []byte("x"), ContentType: "image/png) [a](javascript:x", Width: 1, Height: 1}}}})
	if got := d.Markdown(nil); strings.Contains(got, "javascript") || !strings.Contains(got, "(data:application/octet-stream;base64,eA==)") {
		t.Errorf("Markdown: %q", got)
	}
}
