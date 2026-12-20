package pdf_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"
	"strings"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radlib-go/v2/font/sfnt"
	"git.radon.win/radon/radlib-go/v2/font/shape"
)

// readBack opens a written PDF and prints its pages' text.
func readBack(b []byte) {
	r, err := pdf.Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		log.Fatal(err)
	}
	for i, p := range r.Pages() {
		text, _ := p.Text()
		fmt.Printf("page %d: %q\n", i+1, strings.TrimSpace(text))
	}
}

// Write a small document with a standard font, shapes, a link and an
// outline entry.
func ExampleNewWriter() {
	var buf bytes.Buffer // or an *os.File
	w := pdf.NewWriter(&buf, &pdf.WriterOptions{Info: pdf.Info{Title: "Report", Author: "Ann"}})
	bold := w.StandardFont(pdf.HelveticaBold)
	body := w.StandardFont(pdf.TimesRoman)

	page := w.NewPage(pdf.A4)
	page.Text(bold, 20, 72, 90, "Quarterly report")
	page.SetFillColor(color.RGBA{0x20, 0x60, 0xC0, 0xFF})
	page.RoundedRect(72, 110, 200, 40, 6)
	page.Fill()
	page.SetFillColor(color.Black)
	width := page.Text(body, 12, 72, 180, "See example.com")
	page.Link(72, 170, width, 14, "https://example.com/")
	w.AddOutline("Quarterly report", pdf.Dest{Page: page, Y: 70})

	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	readBack(buf.Bytes())
	// Output: page 1: "Quarterly report\n\nSee example.com"
}

// Embed a TrueType or OpenType font: only the glyphs drawn are stored.
// Width measures text for layout, here to center a line.
func ExampleWriter_LoadFont() {
	data, err := os.ReadFile("../../font/sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		log.Fatal(err)
	}
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	font, err := w.LoadFont(data)
	if err != nil {
		log.Fatal(err)
	}
	page := w.NewPage(pdf.Letter)
	text := "Straße für Ølpris: €42"
	x := (pdf.Letter.Width - font.Width(text, 14)) / 2
	page.Text(font, 14, x, 100, text)
	w.Close()
	readBack(buf.Bytes())
	// Output: page 1: "Straße für Ølpris: €42"
}

// Pages stay open until Close, so footers that need the page count can
// be drawn at the end.
func ExampleWriter_NewPage() {
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	f := w.StandardFont(pdf.Helvetica)
	var pages []*pdf.Canvas
	for i := 0; i < 3; i++ {
		p := w.NewPage(pdf.A5)
		p.Text(f, 12, 40, 60, fmt.Sprintf("Chapter %d", i+1))
		pages = append(pages, p)
	}
	for _, p := range pages {
		p.Text(f, 9, 40, pdf.A5.Height-30, fmt.Sprintf("Page %d of %d", p.PageIndex()+1, w.PageCount()))
	}
	w.Close()
	readBack(buf.Bytes())
	// Output:
	// page 1: "Chapter 1\n\nPage 1 of 3"
	// page 2: "Chapter 2\n\nPage 2 of 3"
	// page 3: "Chapter 3\n\nPage 3 of 3"
}

// Shape text with font/shape (ligatures, marks, complex scripts) and
// draw the glyphs; ShapedGlyphs keeps the text for copying and search.
func ExampleCanvas_Glyphs() {
	data, err := os.ReadFile("../../font/sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		log.Fatal(err)
	}
	sf, err := sfnt.Parse(data)
	if err != nil {
		log.Fatal(err)
	}
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	font, err := w.AddFont(sf)
	if err != nil {
		log.Fatal(err)
	}
	text := "fit offer"
	glyphs := pdf.ShapedGlyphs(text, shape.ShapeString(shape.NewFont(sf), text, nil))
	w.NewPage(pdf.A4).Glyphs(font, 12, 72, 72, glyphs)
	w.Close()
	readBack(buf.Bytes())
	// Output: page 1: "fit offer"
}

// Draw an image; transparency is kept.
func ExampleWriter_Image() {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := range img.Pix {
		img.Pix[i] = uint8(i)
	}
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	m, err := w.Image(img) // w.JPEG(data) stores a JPEG file as is
	if err != nil {
		log.Fatal(err)
	}
	page := w.NewPage(pdf.A4)
	// Keep the aspect ratio: 2 inches wide.
	page.DrawImage(m, 72, 72, 144, 144*float64(m.Height())/float64(m.Width()))
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Println(m.Width(), m.Height())
	// Output: 32 32
}

// Build a nested outline (bookmarks) for headings.
func ExampleWriter_AddOutline() {
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	p1, p2 := w.NewPage(pdf.A4), w.NewPage(pdf.A4)
	intro := w.AddOutline("Introduction", pdf.Dest{Page: p1})
	intro.Add("Background", pdf.Dest{Page: p1, Y: 400})
	methods := w.AddOutline("Methods", pdf.Dest{Page: p2})
	methods.Closed = true // collapsed when the document opens
	methods.Add("Data", pdf.Dest{Page: p2, Y: 300})
	w.Close()

	r, _ := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	root := r.Resolve(r.Catalog()["Outlines"]).(pdf.Dict)
	first := r.Resolve(root["First"]).(pdf.Dict)
	fmt.Println(pdf.TextString(first["Title"]), root["Count"])
	// Output: Introduction 3
}
