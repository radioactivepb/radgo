package odf

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.7 bug hunt: small files that cost seconds or
// hundreds of megabytes to read or convert.

const ampNS = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"`

// ampODF builds a package of the given kind ("text" or "spreadsheet").
func ampODF(t *testing.T, kind, styles, body string, extra map[string]string) []byte {
	t.Helper()
	parts := map[string]string{"content.xml": `<office:document-content ` + ampNS + `><office:automatic-styles>` + styles +
		`</office:automatic-styles><office:body><office:` + kind + `>` + body + `</office:` + kind + `></office:body></office:document-content>`}
	for k, v := range extra {
		parts[k] = v
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, data := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// ampCost runs f and fails if it allocates more than maxMB or takes much
// longer than maxTime.
func ampCost(t *testing.T, maxMB uint64, maxTime time.Duration, f func()) {
	t.Helper()
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	start := time.Now()
	f()
	d := time.Since(start)
	runtime.ReadMemStats(&b)
	if testutil.RaceEnabled {
		maxTime *= 10
		maxMB *= 2
	}
	if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > maxMB {
		t.Errorf("allocated %d MB, want at most %d", mb, maxMB)
	}
	if d > maxTime {
		t.Errorf("took %v, want at most %v", d, maxTime)
	}
}

func ampText(t *testing.T, b []byte, opt *Options) error {
	t.Helper()
	_, err := ReadText(bytes.NewReader(b), int64(len(b)), opt)
	return err
}

func ampSheet(t *testing.T, b []byte) error {
	t.Helper()
	_, err := ReadSpreadsheet(bytes.NewReader(b), int64(len(b)), nil)
	return err
}

func ampTooLarge(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("%s: %v, want ErrTooLarge", what, err)
	}
}

func TestRepeatedTextCopies(t *testing.T) {
	cell := `<table:table-cell table:number-columns-repeated="64"><text:p>` + strings.Repeat("a", 64<<10) + `</text:p></table:table-cell>`
	b := ampODF(t, "text", "", `<table:table><table:table-row table:number-rows-repeated="100">`+cell+`</table:table-row></table:table>`, nil)
	ampTooLarge(t, "64 KiB cell repeated 6400 times in text", ampText(t, b, nil))
	if err := ampText(t, b, &Options{MaxPartSize: -1}); err != nil {
		t.Errorf("repeated cells in text, no limit: %v", err)
	}

	cell = `<table:table-cell table:number-columns-repeated="16000" office:value-type="string"><text:p>` + strings.Repeat("a", 64<<10) + `</text:p></table:table-cell>`
	b = ampODF(t, "spreadsheet", "", `<table:table table:name="a"><table:table-row>`+cell+`</table:table-row></table:table>`, nil)
	ampTooLarge(t, "64 KiB cell repeated 16000 times in a sheet", ampSheet(t, b))
	if _, err := ReadSpreadsheet(bytes.NewReader(b), int64(len(b)), &Options{MaxPartSize: -1}); err != nil {
		t.Errorf("repeated cells in a sheet, no limit: %v", err)
	}
}

func TestSpannedColumnsCounted(t *testing.T) {
	cell := `<table:table-cell table:number-columns-repeated="64" table:number-columns-spanned="1000"/>`
	ampTooLarge(t, "4000 rows of 64000 columns", ampText(t,
		ampODF(t, "text", "", `<table:table>`+strings.Repeat(`<table:table-row>`+cell+`</table:table-row>`, 4000)+`</table:table>`, nil), nil))
}

func TestEmptyRowsCounted(t *testing.T) {
	ampTooLarge(t, "5 million empty rows", ampText(t,
		ampODF(t, "text", "", strings.Repeat(`<table:table><table:table-row table:number-rows-repeated="100"/></table:table>`, 50000), nil), nil))
}

func TestNestedSpansCost(t *testing.T) {
	b := ampODF(t, "text", "", `<text:p>`+strings.Repeat(`<text:span>`, 500)+strings.Repeat(`<text:tab/>`, 20000)+strings.Repeat(`</text:span>`, 500)+`</text:p>`, nil)
	ampCost(t, 200, 5*time.Second, func() {
		if err := ampText(t, b, nil); err != nil {
			t.Error(err)
		}
	})
}

func TestLongStyleNameCost(t *testing.T) {
	st := `<style:style style:name="P" style:family="paragraph" style:display-name="` + strings.Repeat("a", 4<<20) + `"/>`
	b := ampODF(t, "text", st, strings.Repeat(`<text:p text:style-name="P">a</text:p>`, 1000), nil)
	ampCost(t, 100, 5*time.Second, func() {
		d, err := ReadText(bytes.NewReader(b), int64(len(b)), nil)
		if err != nil {
			t.Fatal(err)
		}
		d.Markdown(nil)
	})
}

func TestRepeatedLinkTarget(t *testing.T) {
	url := "http://x/" + strings.Repeat("a", 1<<20)
	b := ampODF(t, "text", "",
		`<text:p><text:a xlink:href="`+url+`">`+strings.Repeat(`a<draw:frame><draw:image xlink:href="p.png"/></draw:frame>`, 100)+`</text:a></text:p>`,
		map[string]string{"p.png": "x"})
	ampTooLarge(t, "a 1 MiB link split by 100 pictures", ampText(t, b, nil))
	if err := ampText(t, b, &Options{MaxPartSize: -1}); err != nil {
		t.Errorf("no limit: %v", err)
	}
}

func ampPictures(n int, href string) string {
	return strings.Repeat(`<text:p><draw:frame><draw:image xlink:href="`+href+`"/></draw:frame></text:p>`, n)
}

// A part over MaxPartSize is read once, however often it is referred to.
func TestRepeatedTooLargeImageCost(t *testing.T) {
	b := ampODF(t, "text", "", ampPictures(100, "p.png"), map[string]string{"p.png": strings.Repeat("\x00", 8<<20)})
	ampCost(t, 100, 10*time.Second, func() { ampText(t, b, &Options{MaxPartSize: 4 << 20}) })
}

func TestImagesTotal(t *testing.T) {
	var body strings.Builder
	extra := map[string]string{}
	for i := range 10 {
		name := "p" + strconv.Itoa(i) + ".png"
		body.WriteString(ampPictures(1, name))
		extra[name] = strings.Repeat("\x00", 1<<20)
	}
	b := ampODF(t, "text", "", body.String(), extra)
	ampTooLarge(t, "10 MiB of pictures with MaxPartSize 4 MiB", ampText(t, b, &Options{MaxPartSize: 4 << 20}))
	if err := ampText(t, b, &Options{MaxPartSize: 16 << 20}); err != nil {
		t.Errorf("10 MiB of pictures with MaxPartSize 16 MiB: %v", err)
	}
}

func TestRepeatedImageCost(t *testing.T) {
	noise := make([]byte, 4<<20) // does not compress
	rand.NewChaCha8([32]byte{}).Read(noise)
	b := ampODF(t, "text", "", ampPictures(8000, "p.png"), map[string]string{"p.png": "\x89PNG\r\n\x1a\n" + string(noise)})
	d, err := ReadText(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ampCost(t, 200, 5*time.Second, func() {
		if err := WriteText(&out, d); err != nil {
			t.Error(err)
		}
	})
	if out.Len() > 8<<20 {
		t.Errorf("WriteText of one 4 MiB picture shown 8000 times: %d MiB", out.Len()>>20)
	}
}

func TestLongFrameSizeCost(t *testing.T) {
	b := ampODF(t, "text", "", `<text:p><draw:frame svg:width="`+strings.Repeat("1", 1<<20)+`cm">`+strings.Repeat(`<draw:image/>`, 100)+`</draw:frame></text:p>`, nil)
	ampCost(t, 100, 5*time.Second, func() {
		if err := ampText(t, b, nil); err != nil {
			t.Error(err)
		}
	})
}

func TestParseTreeAttributeBound(t *testing.T) {
	_, err := parseTree(strings.NewReader(`<a>`+strings.Repeat(`<b`+strings.Repeat(` c=""`, 1000)+`/>`, 10)+`</a>`), 100)
	if !errors.Is(err, errTooComplex) {
		t.Errorf("10000 attributes with a bound of 100 nodes: %v", err)
	}
}

func TestOneTagAttributesCost(t *testing.T) {
	b := ampODF(t, "text", "", `<text:p`+strings.Repeat(` a=""`, 2<<20)+`/>`, nil)
	ampCost(t, 300, 5*time.Second, func() {
		if err := ampText(t, b, nil); err == nil {
			t.Error("one tag with two million attributes was read")
		}
	})
}

// A document may hold any amount of pictures that take as much of the file.
func TestImagesTotalCountsInflation(t *testing.T) {
	noise := make([]byte, 1<<20) // does not compress
	rand.NewChaCha8([32]byte{}).Read(noise)
	var body strings.Builder
	extra := map[string]string{}
	for i := range 10 {
		name := "p" + strconv.Itoa(i) + ".png"
		body.WriteString(ampPictures(1, name))
		extra[name] = string(noise)
	}
	if err := ampText(t, ampODF(t, "text", "", body.String(), extra), &Options{MaxPartSize: 2 << 20}); err != nil {
		t.Error(err)
	}
}

// Four million cells of the same short text are a large sheet, not a
// hostile one.
func TestRepeatedShortCells(t *testing.T) {
	cell := `<table:table-cell table:number-columns-repeated="4" office:value-type="string"><text:p>` + strings.Repeat("a", 60) + `</text:p></table:table-cell>`
	if err := ampSheet(t, ampODF(t, "spreadsheet", "", `<table:table table:name="a"><table:table-row table:number-rows-repeated="1000000">`+cell+`</table:table-row></table:table>`, nil)); err != nil {
		t.Error(err)
	}
}

func TestOverlappingEntries(t *testing.T) {
	b := ampODF(t, "text", "", ampPictures(1, "p.png"), map[string]string{"p.png": "x"})
	// Point the last directory record at the first entry.
	binary.LittleEndian.PutUint32(b[bytes.LastIndex(b, []byte("PK\x01\x02"))+42:], 0)
	if err := ampText(t, b, nil); !errors.Is(err, ErrFormat) {
		t.Errorf("two entries over one: %v, want ErrFormat", err)
	}
}

// A few kilobytes can hold millions of elements: a file has as many nodes
// in all its parts as its size accounts for.
func TestNodesBoundedByFileSize(t *testing.T) {
	b := ampODF(t, "spreadsheet", "", strings.Repeat(`<a/>`, 2<<20), nil)
	ampCost(t, 700, 5*time.Second, func() {
		if err := ampSheet(t, b); !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) {
			t.Errorf("2M elements in %d bytes: %v", len(b), err)
		}
	})
	// The styles must not just go missing.
	styles := `<office:document-styles ` + ampNS + `>` + strings.Repeat(`<a/>`, 600000) + `</office:document-styles>`
	b = ampODF(t, "text", "", strings.Repeat(`<a/>`, 600000), map[string]string{"styles.xml": styles})
	if err := ampText(t, b, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("1,200,000 elements in %d bytes: %v", len(b), err)
	}
	if err := ampText(t, b, &Options{MaxPartSize: -1}); err != nil {
		t.Errorf("no limit: %v", err)
	}
}
