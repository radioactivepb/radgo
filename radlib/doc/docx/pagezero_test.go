package docx_test

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// A caller can ask for margins and header distances of 0, and a page
// copied field by field keeps them.
func TestZeroPageDistances(t *testing.T) {
	d := &docx.Document{Blocks: []docx.Block{docx.Para(docx.Text("x"))}}
	d.Section = &docx.Section{Page: docx.PageSetup{ZeroMargins: true, ZeroHeader: true, ZeroFooter: true}}
	var out bytes.Buffer
	if err := d.Write(&out); err != nil {
		t.Fatal(err)
	}
	got, err := docx.Read(bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := docx.PageSetup{ZeroMargins: true, ZeroHeader: true, ZeroFooter: true}
	want.Size = got.Section.Page.Size
	if got.Section.Page != want {
		t.Errorf("read %+v, want %+v", got.Section.Page, want)
	}
}
