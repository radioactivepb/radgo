package pdf_test

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
)

// Open a file, read its metadata and extract the text of every page.
func Example() {
	r, err := pdf.OpenFile("testdata/text/lo-writer.pdf", nil) // or &pdf.Options{Password: "..."}
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	fmt.Println(r.NumPages(), "page")
	p, err := r.Page(0) // pages count from 0
	if err != nil {
		log.Fatal(err)
	}
	w, h := p.Size() // points (1/72 inch), as displayed
	fmt.Printf("%.0f x %.0f points\n", w, h)
	text, err := p.Text()
	if err != nil {
		log.Fatal(err)
	}
	first, _, _ := strings.Cut(text, "\n")
	fmt.Println(first)
	// Output:
	// 1 page
	// 612 x 792 points
	// Quarterly report
}

// Open an encrypted file with its password.
func ExampleOpenFile_password() {
	r, err := pdf.OpenFile("testdata/enc/r6.pdf", &pdf.Options{Password: "user"})
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	fmt.Println(r.Encrypted(), pdf.TextString(r.Info()["Title"]))
	// Output: true Secret title
}

// Find where a word is on a page, for highlighting search results.
func ExamplePage_Chars() {
	r, err := pdf.OpenFile("testdata/text/lo-writer.pdf", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	p, _ := r.Page(0)
	chars, _ := p.Chars()
	for _, c := range chars {
		if c.Text == "Q" {
			fmt.Printf("%q at x=%.0f y=%.0f, %.0fpt %s\n", c.Text, c.X0, c.Y0, c.Size, c.Font)
			break
		}
	}
	// Output: "Q" at x=90 y=72, 26pt Carlito-Regular
}

// Read a page's raw drawing operators and its font resources, the way a
// converter that interprets page content starts.
func ExamplePage_Contents() {
	r, err := pdf.OpenFile("testdata/text/lo-writer.pdf", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	p, err := r.Page(0)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("MediaBox %v, rotated %d\n", p.MediaBox, p.Rotate)

	// Contents decodes and joins the page's content streams. It returns an
	// error only when nothing could be decoded.
	content, err := p.Contents()
	if err != nil {
		log.Fatal(err)
	}
	ops := pdf.ParseContent(content)
	count := map[string]int{}
	for _, op := range ops {
		count[op.Name]++
	}
	fmt.Println(len(ops), "operators;", count["re"], "rectangles,", count["TJ"], "text arrays")

	// Resources may be inherited from the page tree; Resolve follows
	// indirect references. The dictionaries are shared: do not modify them.
	fonts, _ := r.Resolve(p.Resources["Font"]).(pdf.Dict)
	var names []string
	for key, ref := range fonts {
		fd, _ := r.Resolve(ref).(pdf.Dict)
		base, _ := fd["BaseFont"].(pdf.Name)
		names = append(names, string(key)+"="+string(base))
	}
	sort.Strings(names)
	fmt.Println(strings.Join(names, " "))
	// Output:
	// MediaBox {0 0 612 792}, rotated 0
	// 220 operators; 1 rectangles, 10 text arrays
	// F1=BAAAAA+Carlito-Regular F2=CAAAAA+Caladea-Regular F3=DAAAAA+Caladea-Bold F4=EAAAAA+Caladea-Italic F5=FAAAAA+DejaVuSans F6=GAAAAA+DejaVuSerif
}

// Decode a stream object: here the ToUnicode CMap of a page's font.
// ReadStream applies every filter; streams that hold encoded images
// (JPEG and the like) give ErrImageFilter: DecodeImage decodes them, and
// RawStream returns their bytes.
func ExampleReader_ReadStream() {
	r, err := pdf.OpenFile("testdata/text/lo-writer.pdf", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	p, err := r.Page(0)
	if err != nil {
		log.Fatal(err)
	}
	fonts, _ := r.Resolve(p.Resources["Font"]).(pdf.Dict)
	font, _ := r.Resolve(fonts["F1"]).(pdf.Dict)
	s, ok := r.Resolve(font["ToUnicode"]).(*pdf.Stream)
	if !ok {
		log.Fatal("no ToUnicode stream")
	}
	data, err := r.ReadStream(s)
	if errors.Is(err, pdf.ErrImageFilter) {
		data, err = r.RawStream(s) // encoded image bytes
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(s.Dict["Filter"], strings.Contains(string(data), "beginbfchar"))
	// Output: FlateDecode true
}

// Decode every image that a file holds.
func ExampleReader_DecodeImage() {
	r, err := pdf.OpenFile("testdata/images/images.pdf", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	types := map[string]int{}
	for _, num := range r.Objects() {
		s, ok := r.Object(pdf.Ref{Num: num}).(*pdf.Stream)
		if !ok || r.Resolve(s.Dict["Subtype"]) != pdf.Name("Image") {
			continue
		}
		m, err := r.DecodeImage(s, nil)
		if errors.Is(err, errors.ErrUnsupported) {
			continue // a Separation colour space, for example
		}
		if err != nil {
			log.Fatal(err)
		}
		types[fmt.Sprintf("%T", m)]++ // or png.Encode(w, m)
	}
	fmt.Println(types["*image.Gray"] > 0, types["*image.RGBA"] > 0, types["*image.NRGBA"] > 0, types["*image.Alpha"] > 0)
	// Output: true true true true
}
