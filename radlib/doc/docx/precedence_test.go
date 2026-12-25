package docx

import "testing"

// An edit of a read document's Section.Page is written, though Read also
// filled PageSize and Margins from the same page.
func TestSectionPageEditedAfterRead(t *testing.T) {
	file := writeDoc(t, sampleDoc(t))

	d := readBytes(t, file)
	d.Section.Page.Size = PageSize{Width: 792, Height: 612}
	d.Section.Page.Landscape = true
	d.Section.Page.Margins.Left, d.Section.Page.Margins.Top = 36, 100
	m := d.Section.Page.Margins
	back := readBytes(t, writeDoc(t, d))
	if p := back.Section.Page; p.Size != d.Section.Page.Size || !p.Landscape || p.Margins != m {
		t.Errorf("page %+v, want %+v", p, d.Section.Page)
	}

	// The left margin alone leaves the other three as they are.
	d = readBytes(t, file)
	m = d.Section.Page.Margins
	m.Left = 18
	d.Section.Page.Margins = m
	if got := readBytes(t, writeDoc(t, d)).Section.Page.Margins; got != m {
		t.Errorf("margins %+v, want %+v", got, m)
	}

	// PageSize or Margins changed since Read still win over the page.
	d = readBytes(t, file)
	d.Section.Page.Size = PageSize{Width: 500, Height: 600}
	d.Section.Page.Margins.Left = 18
	d.PageSize, d.Margins = A4, 36
	back = readBytes(t, writeDoc(t, d))
	if p := back.Section.Page; back.PageSize != A4 || p.Margins.Left != 36 || p.Margins.Top != 36 {
		t.Errorf("page %v %+v", back.PageSize, p)
	}
}
