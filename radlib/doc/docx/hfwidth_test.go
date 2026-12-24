package docx

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
)

// A header or footer is fitted to the text width of its own section, not
// of the last one.
func TestHeaderWidthPerSection(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	part := func() []Block {
		return []Block{
			Para(Picture(png, "image/png", 640, 72, "banner")),
			&Table{Rows: []TableRow{{Cells: []TableCell{{Blocks: []Block{Para(Run{Text: "a"})}}}}}},
		}
	}
	// Letter with 1 inch margins: 648 pt of text in landscape, 468 in
	// portrait.
	landscape := &Section{Page: PageSetup{Landscape: true}}
	portrait := &Section{}
	const wide = `<wp:extent cx="8128000" cy="914400"/>` // 640x72 pt
	const narrow = `<wp:extent cx="5943600" `            // 468 pt
	for _, c := range []struct {
		name        string
		first, last *Section
		want        [2]string // the extent and grid column of each
		grid        [2]string
	}{
		{"landscape first", landscape, portrait, [2]string{wide, narrow}, [2]string{`w:w="12960"`, `w:w="9360"`}},
		{"portrait first", portrait, landscape, [2]string{narrow, wide}, [2]string{`w:w="9360"`, `w:w="12960"`}},
	} {
		first, last := *c.first, *c.last
		first.Header.Default, first.Footer.Default = part(), part()
		last.Header.Default, last.Footer.Default = part(), part()
		p := Para(Run{Text: "one"})
		p.SectionEnd = &first
		var buf bytes.Buffer
		if err := (&Document{Blocks: []Block{p, Para(Run{Text: "two"})}, Section: &last}).Write(&buf); err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		// Parts are numbered in the order written: the first section's
		// header and footer, then the last's.
		for i, name := range []string{"header1", "footer2", "header3", "footer4"} {
			f, err := z.Open("word/" + name + ".xml")
			if err != nil {
				t.Fatal(err)
			}
			x, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{c.want[i/2], `<w:gridCol ` + c.grid[i/2]} {
				if !strings.Contains(string(x), want) {
					t.Errorf("%s: %s: no %s in %s", c.name, name, want, x)
				}
			}
		}
	}
}
