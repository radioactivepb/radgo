package odf

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// flatODT is a flat XML text document; unlike mfODT it declares fo.
func flatODT(styles, body string) []byte {
	return []byte(`<office:document ` + mfNS + ` xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0" office:mimetype="application/vnd.oasis.opendocument.text"><office:automatic-styles>` +
		styles + `</office:automatic-styles><office:body><office:text>` + body + `</office:text></office:body></office:document>`)
}

// A style's text properties and a list style's levels are parsed once, not
// for each paragraph: one long attribute, or many, compress to nothing.
func TestLongSharedStyles(t *testing.T) {
	const n = 1 << 20
	var attrs, levels strings.Builder
	for i := range 200000 {
		fmt.Fprintf(&attrs, ` a%d=""`, i)
		levels.WriteString(`<text:list-level-style-bullet text:level="9"/>`)
	}
	number := `<text:list-level-style-number text:level="1" style:num-format="1" text:start-value="4"/>`
	for _, c := range []struct{ name, para, text, levels string }{
		{"text-position", `style:text-position="` + strings.Repeat("a ", n) + `"`, "", ""},
		{"font-family", "", `fo:font-family="` + strings.Repeat("'", 12*n) + `"`, ""},
		{"many attributes", "", attrs.String(), ""},
		{"many list levels", "", "", levels.String()},
	} {
		t.Run(c.name, func(t *testing.T) {
			styles := `<style:style style:name="p" style:family="paragraph" style:list-style-name="L"><style:text-properties fo:font-weight="bold" ` + c.para + `/></style:style>` +
				`<style:style style:name="s" style:family="text"><style:text-properties fo:font-style="italic" ` + c.text + `/></style:style>` +
				`<text:list-style style:name="L">` + c.levels + number + `</text:list-style>`
			const items = 5000
			body := `<text:list>` + strings.Repeat(`<text:list-item><text:p text:style-name="p"><text:span text:style-name="s">x</text:span></text:p></text:list-item>`, items) + `</text:list>`
			data := flatODT(styles, body)
			start := time.Now()
			d, err := mfRead(t, data)
			if err != nil {
				t.Fatal(err)
			}
			// Parsing them each time takes half a minute or more.
			if took := time.Since(start); took > testutil.Scale(8*time.Second) {
				t.Errorf("reading took %v", took)
			}
			if len(d.Blocks) != items {
				t.Fatalf("%d blocks", len(d.Blocks))
			}
			p := d.Blocks[items-1].(*docx.Paragraph)
			if r := p.Runs[0]; !r.Bold || !r.Italic || r.Superscript || p.List == nil || !p.List.Ordered || p.List.Start != 4 {
				t.Errorf("%+v, list %+v", r, p.List)
			}
		})
	}
}

// A long parent style name is looked up once, not copied for each
// paragraph.
func TestLongParentStyleName(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	styles := `<style:style style:name="` + long + `" style:family="paragraph"><style:text-properties fo:font-weight="bold"/></style:style>` +
		`<style:style style:name="p" style:family="paragraph" style:parent-style-name="` + long + `"/>`
	const n = 1000
	data := flatODT(styles, strings.Repeat(`<text:p text:style-name="p">x</text:p>`, n))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	d, err := mfRead(t, data)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	// Copying the name for each paragraph allocates over 1 GiB.
	if got := after.TotalAlloc - before.TotalAlloc; got > 200<<20 {
		t.Errorf("reading allocated %d MiB", got>>20)
	}
	if len(d.Blocks) != n || !d.Blocks[n-1].(*docx.Paragraph).Runs[0].Bold {
		t.Errorf("%d blocks", len(d.Blocks))
	}
}
