package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.7 bug hunt: small files that cost seconds or
// hundreds of megabytes to read or convert.

const (
	ampW = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"`
	ampT = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

// ampDoc builds a file with the given body; extra parts are added as they
// are, and word/_rels/document.xml.rels holds rels.
func ampDoc(t *testing.T, body, rels string, extra map[string]string) []byte {
	t.Helper()
	parts := map[string]string{
		"_rels/.rels":                  `<Relationships><Relationship Id="r" Type="` + ampT + `officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":            `<w:document ` + ampW + `><w:body>` + body + `</w:body></w:document>`,
		"word/_rels/document.xml.rels": `<Relationships>` + rels + `</Relationships>`,
	}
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

func ampRel(id, typ, target, mode string) string {
	return `<Relationship Id="` + id + `" Type="` + ampT + typ + `" Target="` + target + `" TargetMode="` + mode + `"/>`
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

func ampRead(b []byte, opt *Options) (*Document, error) {
	return Read(bytes.NewReader(b), int64(len(b)), opt)
}

func ampMustRead(t *testing.T, b []byte) *Document {
	t.Helper()
	d, err := ampRead(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLongStyleNameCost(t *testing.T) {
	styles := `<w:styles ` + ampW + `><w:style w:type="paragraph" w:styleId="s"><w:name w:val="heading ` + strings.Repeat("9", 4<<20) + `"/></w:style></w:styles>`
	b := ampDoc(t, strings.Repeat(`<w:p><w:pPr><w:pStyle w:val="s"/></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`, 200),
		ampRel("s", "styles", "styles.xml", ""), map[string]string{"word/styles.xml": styles})
	ampCost(t, 100, 5*time.Second, func() { ampMustRead(t, b).Markdown(nil) })
}

func TestRepeatedLinkTarget(t *testing.T) {
	b := ampDoc(t, strings.Repeat(`<w:p><w:hyperlink r:id="h"><w:r><w:t>x</w:t></w:r></w:hyperlink></w:p>`, 200),
		ampRel("h", "hyperlink", "http://e/"+strings.Repeat("a", 1<<20), "External"), nil)
	if _, err := ampRead(b, nil); !errors.Is(err, ErrFormat) {
		t.Errorf("200 links with a 1 MiB target: %v, want ErrFormat", err)
	}
	if _, err := ampRead(b, &Options{MaxPartSize: -1}); err != nil {
		t.Errorf("200 links with a 1 MiB target, no limit: %v", err)
	}
}

func TestDocDefaultsJunkCost(t *testing.T) {
	styles := `<w:styles ` + ampW + `><w:docDefaults><w:rPrDefault><w:rPr>` + strings.Repeat(`<w:x/>`, 200000) +
		`<w:highlight w:val="` + strings.Repeat("y", 1<<20) + `"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`
	b := ampDoc(t, `<w:p>`+strings.Repeat(`<w:r><w:t>x</w:t></w:r>`, 2000)+`</w:p>`,
		ampRel("s", "styles", "styles.xml", ""), map[string]string{"word/styles.xml": styles})
	ampCost(t, 200, 5*time.Second, func() {
		var out bytes.Buffer
		if err := ampMustRead(t, b).Write(&out); err != nil {
			t.Error(err)
		}
	})
}

func TestManyAlternateContentCost(t *testing.T) {
	b := ampDoc(t, `<w:p><w:r>`+
		strings.Repeat(`<mc:AlternateContent><mc:Fallback><w:t>x</w:t></mc:Fallback></mc:AlternateContent>`, 60000)+
		`</w:r></w:p>`, "", nil)
	ampCost(t, 500, 5*time.Second, func() { ampMustRead(t, b) })
}

func TestRepeatedFieldSeparateCost(t *testing.T) {
	b := ampDoc(t, `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>HYPERLINK "`+strings.Repeat("a ", 1<<19)+
		`"</w:instrText></w:r>`+strings.Repeat(`<w:r><w:fldChar w:fldCharType="separate"/></w:r>`, 200)+`</w:p>`, "", nil)
	ampCost(t, 100, 5*time.Second, func() { ampRead(b, nil) })
}

func ampDrawing(n int) string {
	return strings.Repeat(`<w:p><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><a:blip r:embed="i"/></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`, n)
}

func TestRepeatedImageCost(t *testing.T) {
	noise := make([]byte, 1<<20) // does not compress
	rand.NewChaCha8([32]byte{}).Read(noise)
	png := "\x89PNG\r\n\x1a\n" + string(noise)
	b := ampDoc(t, ampDrawing(200), ampRel("i", "image", "media/i.png", ""), map[string]string{"word/media/i.png": png})
	d := ampMustRead(t, b)
	ampCost(t, 2000, 20*time.Second, func() {
		if n := len(d.Markdown(nil)); n > 100<<20 {
			t.Errorf("Markdown of one 1 MiB picture shown 200 times: %d MiB", n>>20)
		}
	})
	var out bytes.Buffer
	if err := d.Write(&out); err != nil {
		t.Fatal(err)
	}
	if out.Len() > 4<<20 {
		t.Errorf("Write of one 1 MiB picture shown 200 times: %d MiB", out.Len()>>20)
	}
}

// A part over MaxPartSize is read once, however often it is referred to.
func TestRepeatedTooLargeImageCost(t *testing.T) {
	b := ampDoc(t, ampDrawing(100), ampRel("i", "image", "media/i.png", ""),
		map[string]string{"word/media/i.png": strings.Repeat("\x00", 8<<20)})
	ampCost(t, 100, 10*time.Second, func() {
		if _, err := ampRead(b, &Options{MaxPartSize: 4 << 20}); err != nil {
			t.Error(err)
		}
	})
}

func TestImagesTotal(t *testing.T) {
	var body, rels strings.Builder
	extra := map[string]string{}
	for i := range 10 {
		id := "i" + string(rune('a'+i))
		body.WriteString(strings.Replace(ampDrawing(1), `"i"`, `"`+id+`"`, 1))
		rels.WriteString(ampRel(id, "image", "media/"+id+".png", ""))
		extra["word/media/"+id+".png"] = "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 1<<20)
	}
	b := ampDoc(t, body.String(), rels.String(), extra)
	if _, err := ampRead(b, &Options{MaxPartSize: 4 << 20}); !errors.Is(err, ErrFormat) {
		t.Errorf("10 MiB of pictures with MaxPartSize 4 MiB: %v, want ErrFormat", err)
	}
	if _, err := ampRead(b, &Options{MaxPartSize: 16 << 20}); err != nil {
		t.Errorf("10 MiB of pictures with MaxPartSize 16 MiB: %v", err)
	}
}

func TestRepeatedHeaderRelCost(t *testing.T) {
	b := ampDoc(t, strings.Repeat(`<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="h"/></w:sectPr></w:pPr></w:p>`, 300),
		ampRel("h", "header", strings.Repeat("h", 1<<20)+".xml", ""), nil)
	ampCost(t, 100, 5*time.Second, func() { ampRead(b, nil) })
}

func TestLongImageTargetCost(t *testing.T) {
	b := ampDoc(t, ampDrawing(200), ampRel("i", "image", "media/"+strings.Repeat("a", 1<<20)+".png", ""), nil)
	ampCost(t, 100, 5*time.Second, func() { ampRead(b, nil) })
}

// Header and footer parts share MaxPartSize bytes.
func TestHeaderPartsTotal(t *testing.T) {
	var body, rels strings.Builder
	extra := map[string]string{}
	for i := range 5 {
		id := "h" + string(rune('a'+i))
		body.WriteString(`<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="` + id + `"/></w:sectPr></w:pPr></w:p>`)
		rels.WriteString(ampRel(id, "header", id+".xml", ""))
		extra["word/"+id+".xml"] = `<w:hdr ` + ampW + `><w:p><w:r><w:t>` + strings.Repeat("x", 1<<20) + `</w:t></w:r></w:p></w:hdr>`
	}
	d, err := ampRead(ampDoc(t, body.String(), rels.String(), extra), &Options{MaxPartSize: 3 << 20})
	if err != nil {
		t.Fatal(err)
	}
	text := 0
	for _, blk := range d.Blocks {
		if p, ok := blk.(*Paragraph); ok && p.SectionEnd != nil {
			for _, h := range p.SectionEnd.Header.Default {
				if p, ok := h.(*Paragraph); ok {
					for _, r := range p.Runs {
						text += len(r.Text)
					}
				}
			}
		}
	}
	if text > 3<<20 {
		t.Errorf("headers hold %d bytes with MaxPartSize 3 MiB", text)
	}
}

func TestGridSpanTotal(t *testing.T) {
	d := ampMustRead(t, ampDoc(t, `<w:tbl><w:tr>`+strings.Repeat(`<w:tc><w:tcPr><w:gridSpan w:val="64"/></w:tcPr><w:p/></w:tc>`, 40000)+`</w:tr></w:tbl>`, "", nil))
	extra := 0 // columns beyond one a cell
	for _, c := range d.Blocks[0].(*Table).Rows[0].Cells {
		extra += max(c.Span-1, 0)
	}
	if extra > 1<<20 {
		t.Errorf("40000 cells span %d columns more than their number", extra)
	}
}

func TestParseTreeAttributeBound(t *testing.T) {
	_, err := parseTree(strings.NewReader(`<a>`+strings.Repeat(`<b`+strings.Repeat(` c=""`, 1000)+`/>`, 10)+`</a>`), 100)
	if !errors.Is(err, errTooComplex) {
		t.Errorf("10000 attributes with a bound of 100 nodes: %v", err)
	}
}

func TestOneTagAttributesCost(t *testing.T) {
	b := ampDoc(t, `<w:p`+strings.Repeat(` a=""`, 2<<20)+`/>`, "", nil)
	ampCost(t, 300, 5*time.Second, func() {
		if _, err := ampRead(b, nil); err == nil {
			t.Error("one tag with two million attributes was read")
		}
	})
}

func TestDeepWrappersCost(t *testing.T) {
	b := ampDoc(t, strings.Repeat(`<w:customXml>`, 250)+strings.Repeat(`<w:p/>`, 100000)+strings.Repeat(`</w:customXml>`, 250), "", nil)
	ampCost(t, 200, 10*time.Second, func() { ampMustRead(t, b) })
}

// A document may hold any amount of pictures that take as much of the file.
func TestImagesTotalCountsInflation(t *testing.T) {
	noise := make([]byte, 1<<20) // does not compress
	rand.NewChaCha8([32]byte{}).Read(noise)
	var body, rels strings.Builder
	extra := map[string]string{}
	for i := range 10 {
		id := "i" + string(rune('a'+i))
		body.WriteString(strings.Replace(ampDrawing(1), `"i"`, `"`+id+`"`, 1))
		rels.WriteString(ampRel(id, "image", "media/"+id+".png", ""))
		extra["word/media/"+id+".png"] = "\x89PNG\r\n\x1a\n" + string(noise)
	}
	d, err := ampRead(ampDoc(t, body.String(), rels.String(), extra), &Options{MaxPartSize: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range d.Blocks {
		if r := b.(*Paragraph).Runs; len(r) != 1 || r[0].Image == nil || len(r[0].Image.Data) < 1<<20 {
			t.Error("a picture is missing")
		}
	}
}

// Word allows 253 characters in a style name, 759 bytes in Chinese.
func TestLongestStyleNameKept(t *testing.T) {
	name := strings.Repeat("样", 253)
	styles := `<w:styles ` + ampW + `><w:style w:type="paragraph" w:styleId="s"><w:name w:val="` + name + `"/></w:style></w:styles>`
	d := ampMustRead(t, ampDoc(t, `<w:p><w:pPr><w:pStyle w:val="s"/></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`,
		ampRel("s", "styles", "styles.xml", ""), map[string]string{"word/styles.xml": styles}))
	if got := d.Blocks[0].(*Paragraph).StyleName; got != name {
		t.Errorf("a style name of %d bytes came back with %d", len(name), len(got))
	}
}

// Word gives each plain paragraph eight attributes in three elements.
func TestAttributeBoundAllowsRevisionIDs(t *testing.T) {
	p := `<p a="" b="" c="" d="" e="" f=""><r a=""><t a="">x</t></r></p>`
	if _, err := parseTree(strings.NewReader(`<b>`+strings.Repeat(p, 10000)+`</b>`), 30001); err != nil {
		t.Error(err)
	}
}

// A few kilobytes can hold millions of elements: a document has as many
// nodes in all as its size accounts for.
func TestNodesBoundedByFileSize(t *testing.T) {
	b := ampDoc(t, strings.Repeat(`<w:p/>`, 2<<20), "", nil)
	ampCost(t, 700, 5*time.Second, func() {
		if _, err := ampRead(b, nil); !errors.Is(err, ErrFormat) {
			t.Errorf("2M paragraphs in %d bytes: %v", len(b), err)
		}
	})
	// The parts share the budget, and one past it fails the document:
	// the styles must not just go missing.
	styles := `<w:styles ` + ampW + `>` + strings.Repeat(`<w:x/>`, 400000) + `</w:styles>`
	b = ampDoc(t, strings.Repeat(`<w:p/>`, 400000), ampRel("s", "styles", "styles.xml", ""), map[string]string{"word/styles.xml": styles})
	if _, err := ampRead(b, nil); !errors.Is(err, ErrFormat) {
		t.Errorf("800,000 elements in %d bytes: %v", len(b), err)
	}
	// Trusted files have no such limit.
	d, err := ampRead(b, &Options{MaxPartSize: -1})
	if err != nil || len(d.Blocks) != 400000 {
		t.Fatalf("no limit: %v", err)
	}
}

func TestXMLPartsTotal(t *testing.T) {
	space := strings.Repeat(" ", 900<<10)
	b := ampDoc(t, `<w:p/>`+space, ampRel("s", "styles", "styles.xml", ""),
		map[string]string{"word/styles.xml": `<w:styles ` + ampW + `>` + space + `</w:styles>`})
	if _, err := ampRead(b, &Options{MaxPartSize: 1 << 20}); !errors.Is(err, ErrFormat) {
		t.Errorf("1.8 MiB from nothing with a limit of 1 MiB: %v", err)
	}
	ampMustRead(t, b)
}
