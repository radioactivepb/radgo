package docx

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.2.0 confirming review, pass 4 (#383, #385,
// #392, #399).

func f4Docx(body string) []byte { return f4DocxStyles(body, "") }

func f4DocxStyles(body, styles string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, s string) {
		w, _ := zw.Create(name)
		w.Write([]byte(s))
	}
	add("[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/></Types>`)
	add("_rels/.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`)
	add("word/document.xml", `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><w:body>`+body+`</w:body></w:document>`)
	if styles != "" {
		add("word/_rels/document.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`)
		add("word/styles.xml", `<?xml version="1.0"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`+styles+`</w:styles>`)
	}
	zw.Close()
	return buf.Bytes()
}

// #383: a run that holds mc:AlternateContent but no w:rPr panicked Read.
func TestAlternateContentRunWithoutRPr(t *testing.T) {
	for _, alt := range []string{
		`<mc:Choice Requires="wps"><w:t>a</w:t></mc:Choice><mc:Fallback><w:t>hello</w:t></mc:Fallback>`,
		`<mc:Choice Requires="wps"><w:t>hello</w:t></mc:Choice>`,
	} {
		b := f4Docx(`<w:p><w:r><mc:AlternateContent>` + alt + `</mc:AlternateContent></w:r></w:p>`)
		d, err := Read(bytes.NewReader(b), int64(len(b)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Text(); !strings.Contains(got, "hello") {
			t.Errorf("Text = %q, want hello", got)
		}
	}
}

// #385: isCodeFont runs for every run on a name that may come from one
// shared style, so it examines a bounded prefix of the name.
func TestCodeFontNameScanBound(t *testing.T) {
	if !isCodeFont("Courier New") || isCodeFont("Times New Roman") {
		t.Fatal("isCodeFont misclassifies ordinary names")
	}
	if isCodeFont(strings.Repeat("A", maxFontNameScan) + "Courier") {
		t.Fatal("isCodeFont examined past maxFontNameScan bytes")
	}
	// End to end: a long default font name and many runs.
	const n = 2000
	body := `<w:p>` + strings.Repeat(`<w:r><w:t>a</w:t></w:r>`, n) + `</w:p>`
	b := f4DocxStyles(body, `<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="`+strings.Repeat("A", 1<<20)+`Mono"/></w:rPr></w:rPrDefault></w:docDefaults>`)
	d, err := Read(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Text(); strings.Count(got, "a") != n {
		t.Fatalf("Text has %d letters, want %d", strings.Count(got, "a"), n)
	}
}

// #392: Markdown pads short table rows within a document-wide bound, so
// one wide row and many short ones do not give rows x columns of output.
func TestMarkdownTablePaddingBound(t *testing.T) {
	const k, rows = 500, 1000 // 32,000 columns
	body := `<w:tbl><w:tr>` + strings.Repeat(`<w:tc><w:tcPr><w:gridSpan w:val="64"/></w:tcPr></w:tc>`, k) + `</w:tr>` +
		strings.Repeat(`<w:tr><w:tc/></w:tr>`, rows) + `</w:tbl>`
	b := f4Docx(body)
	d, err := Read(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	md := d.Markdown(nil)
	// Header and rule are about 9 bytes a column, the padding 3 bytes a
	// cell; unbounded this was 96 MB.
	if limit := 9*k*64 + 3*maxPaddedCells + 64*rows; len(md) > limit {
		t.Fatalf("Markdown is %d bytes, want at most %d", len(md), limit)
	}
	if got := strings.Count(md, "\n|  |\n"); got == 0 {
		t.Error("rows past the bound were not written")
	}

	// Below the bound short rows are padded as before.
	small := Document{Blocks: []Block{&Table{Rows: []TableRow{
		{Cells: []TableCell{{Blocks: []Block{&Paragraph{Runs: []Run{{Text: "a"}}}}}, {Span: 2}}},
		{Cells: []TableCell{{Blocks: []Block{&Paragraph{Runs: []Run{{Text: "b"}}}}}}},
	}}}}
	want := "| a |  |  |\n| --- | --- | --- |\n| b |  |  |\n"
	if got := small.Markdown(nil); got != want {
		t.Errorf("Markdown = %q, want %q", got, want)
	}
}

// #399: the inline-code fence is one backtick longer than the longest run
// in the text, found in one pass.
func TestMarkdownFenceBacktickRun(t *testing.T) {
	if got, want := styled(Run{Text: "a``b`c", Code: true}), "```a``b`c```"; got != want {
		t.Errorf("styled = %q, want %q", got, want)
	}
	testutil.CheckGrowth(t, 4096, 32768, 1.6, func(n int) func() {
		r := Run{Text: strings.Repeat("`", n), Code: true}
		return func() { styled(r) }
	})
}
