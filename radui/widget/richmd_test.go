package widget

import (
	"strings"
	"testing"
)

// TestRichMarkdownNoLimit: the editor's own content is written whole, even
// past the default limit of RenderMarkdown; pasted Markdown is not.
func TestRichMarkdownNoLimit(t *testing.T) {
	src := "[a]: /" + strings.Repeat("u", 1<<20) + "\n\n" + strings.Repeat("[a] ", 33) + "\n"
	if got := safeMarkdown(src, nil, false); got != "" {
		t.Errorf("pasted: %d bytes", len(got))
	}
	if got := safeMarkdown(src, nil, true); len(got) < 33<<20 {
		t.Errorf("the editor's own copy: %d bytes", len(got))
	}
	e := NewRichEditor(nil)
	if err := e.SetMarkdown(src); err != nil {
		t.Fatal(err)
	}
	if got := e.Markdown(); len(got) < 33<<20 {
		t.Errorf("Markdown: %d bytes", len(got))
	}
}
