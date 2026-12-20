package rtf

import (
	"strings"
	"testing"
)

// Issue #462: \page inside a paragraph must not join the words around it.
func TestIssue462PageInParagraph(t *testing.T) {
	d, err := Read(strings.NewReader(`{\rtf1\ansi page one\page page two\par}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Text(); strings.Contains(got, "onepage") || !strings.Contains(got, "one\npage two") {
		t.Errorf("Text() = %q", got)
	}
	if got := d.Markdown(nil); !strings.Contains(got, "one\\\npage two") {
		t.Errorf("Markdown() = %q", got)
	}
}
