package pdfexport

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"os"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radui-go/v2/internal/testfont/testtheme"
	"git.radon.win/radon/radui-go/v2/widget"
)

func longMarkdown() string {
	var sb strings.Builder
	sb.WriteString("# Report\n\nIntro with a [link](https://example.com/page) and **bold** text. Emoji 🎉.\n\n")
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&sb, "## Section %d\n\n", i)
		for j := 0; j < 3; j++ {
			sb.WriteString("A paragraph of ordinary prose that wraps over several lines so the page has realistic text on it, with *emphasis* and `code` here and there. ")
			sb.WriteString("It keeps going for a while to make the paragraph tall enough.\n\n")
		}
		sb.WriteString("- [x] done\n- [ ] todo\n\n| A | B |\n|---|--:|\n| one | 1 |\n\n```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```\n\n")
	}
	return sb.String()
}

func TestWriteMarkdown(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	view := widget.NewMarkdownView(longMarkdown())
	var buf bytes.Buffer
	if err := Write(&buf, view, &Options{Theme: th, PageNumbers: true, Info: pdf.Info{Title: "Report"}}); err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("RADUI_SNAP"); dir != "" {
		os.WriteFile(dir+"/export.pdf", buf.Bytes(), 0o644)
	}
	rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if rd.NumPages() < 3 {
		t.Fatalf("%d pages", rd.NumPages())
	}
	var all strings.Builder
	for i, p := range rd.Pages() {
		txt, err := p.Text()
		if err != nil {
			t.Fatal(err)
		}
		all.WriteString(txt)
		if !strings.Contains(txt, fmt.Sprintf("%d / %d", i+1, rd.NumPages())) {
			t.Errorf("page %d has no page number", i+1)
		}
	}
	text := all.String()
	for i := 1; i <= 12; i++ {
		if !strings.Contains(text, fmt.Sprintf("Section %d", i)) {
			t.Errorf("Section %d missing from the text", i)
		}
	}
	// Every heading is a bookmark, sections under the title.
	if n := strings.Count(buf.String(), "/Title"); n < 13 {
		t.Errorf("%d outline titles", n)
	}
	if !strings.Contains(buf.String(), "https://example.com/page") {
		t.Error("link annotation missing")
	}
}

func TestPageBreaksAvoidLines(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	view := widget.NewMarkdownView(longMarkdown())
	h := &host{w: 600, h: 1, scale: 1}
	root := widget.NewRoot(h, th)
	root.SetContent(view)
	root.Layout()
	sz := widget.MeasureChild(view, widget.Constraints{MinW: 600, MaxW: 600, MaxH: widget.Inf})
	h.h = int(sz.H) + 1
	root.Layout()
	breaks := pageBreaks(view, float64(h.h), 900)
	if len(breaks) < 3 {
		t.Fatalf("breaks %v", breaks)
	}
	// No break falls inside a line of text.
	widget.Walk(view, func(w widget.Widget) bool {
		rt, ok := w.(*widget.RichText)
		if !ok {
			return true
		}
		r := rt.WindowRect()
		edges := append([]float64{r.Y, r.Y + r.H}, rt.LineBreaks()...)
		for i := 2; i < len(edges); i++ {
			edges[i] += r.Y
		}
		for _, b := range breaks[1 : len(breaks)-1] {
			if b > r.Y+0.5 && b < r.Y+r.H-0.5 {
				ok := false
				for _, e := range edges {
					if e-0.5 < b && b < e+0.5 {
						ok = true
					}
				}
				if !ok {
					t.Errorf("break %v cuts through text at %v", b, r)
				}
			}
		}
		return false
	})
}

// TestInlineImage: a picture inside a paragraph is exported as an image
// in the text's flow, and the words around it are still text.
func TestInlineImage(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	view := widget.NewMarkdownView("")
	view.LoadImage = func(any) image.Image {
		m := image.NewRGBA(image.Rect(0, 0, 12, 12))
		for i := range m.Pix {
			m.Pix[i] = 0xff
		}
		return m
	}
	view.SetMarkdown("Before ![dot](dot.png) after.")
	var buf bytes.Buffer
	if err := Write(&buf, view, &Options{Theme: th}); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`/Subtype\s*/Image\b`).Match(buf.Bytes()) {
		t.Error("no image in the PDF")
	}
	rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	txt, err := rd.Pages()[0].Text()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(txt, "Before") || !strings.Contains(txt, "after.") {
		t.Errorf("page text %q", txt)
	}
}

// TestInlineImageAsyncKeepsLink: a paragraph whose inline image is
// loaded by LoadImageAsync is still a *widget.RichText in the tree, so
// its link becomes a PDF link annotation, whether the picture has come
// or not (#108 review).
func TestInlineImageAsyncKeepsLink(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	for _, answer := range []bool{false, true} {
		view := widget.NewMarkdownView("")
		view.LoadImageAsync = func(_ context.Context, _ any, done func(image.Image)) {
			if answer {
				done(image.NewRGBA(image.Rect(0, 0, 12, 12)))
			}
		}
		view.SetMarkdown("See [the site](https://example.com/x) and ![dot](dot.png) after.")
		found := false
		widget.Walk(view, func(w widget.Widget) bool {
			_, ok := w.(*widget.RichText)
			found = found || ok
			return !found
		})
		if !found {
			t.Fatalf("answer=%v: the paragraph is not a *widget.RichText", answer)
		}
		var buf bytes.Buffer
		if err := Write(&buf, view, &Options{Theme: th}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "https://example.com/x") {
			t.Errorf("answer=%v: link annotation missing", answer)
		}
	}
}

// TestOnlyWebLinksBecomeAnnotations: http, https and mailto links are
// written; javascript:, file: and Markdown's footnote: targets are not
// (#151).
func TestOnlyWebLinksBecomeAnnotations(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	view := widget.NewMarkdownView("")
	view.SetMarkdown("[a](https://example.com/ok) [b](mailto:x@example.com) [c](javascript:alert1) [d](file:///etc/passwd) [e](HTTP://example.com/up) note[^1]\n\n[^1]: the note\n")
	var buf bytes.Buffer
	if err := Write(&buf, view, &Options{Theme: th}); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	for _, want := range []string{"https://example.com/ok", "mailto:x@example.com", "HTTP://example.com/up"} {
		if !strings.Contains(s, want) {
			t.Errorf("link %q missing", want)
		}
	}
	for _, bad := range []string{"javascript:", "file:///", "footnote:"} {
		if strings.Contains(s, bad) {
			t.Errorf("link %q written", bad)
		}
	}
}
