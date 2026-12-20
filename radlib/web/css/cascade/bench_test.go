package cascade

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// benchDoc returns a style sheet of about 3,000 rules and a document of
// about 1,000 elements.
func benchDoc() (string, *html.Node) {
	var css, body strings.Builder
	for i := 0; i < 1000; i++ {
		n := itoa(i)
		css.WriteString(".c" + n + " { color: red; margin: 1px 2px; --v" + n + ": " + n + "px }\n")
		css.WriteString("div.c" + n + " > p { padding-inline: var(--v" + n + ", 0) }\n")
		css.WriteString("#i" + n + ":hover, x-" + n + " { font: 12px serif; border: 1px solid }\n")
	}
	css.WriteString("@layer base { * { box-sizing: border-box } p { margin-block: 1em } }\n")
	for i := 0; i < 250; i++ {
		n := itoa(i * 4)
		body.WriteString(`<div class="c` + n + ` x" id=i` + n + `><p>a</p><p class=c1>b</p><span>c</span></div>`)
	}
	return css.String(), html.ParseString("<!DOCTYPE html><style>" + css.String() + "</style>" + body.String())
}

func BenchmarkStyleDocument(b *testing.B) {
	_, doc := benchDoc()
	c := New(nil)
	c.Add(DocumentSheets(doc, "", nil)...)
	c.StyleDocument(doc)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, s := range c.StyleDocument(doc) {
			s.Value("color")
			s.Value("padding-left")
		}
	}
}

func BenchmarkIndex(b *testing.B) {
	src, _ := benchDoc()
	for i := 0; i < b.N; i++ {
		c := New(nil)
		c.Add(NewSheet(src, Author))
		c.index()
	}
}
