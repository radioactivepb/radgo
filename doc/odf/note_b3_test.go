package odf

import "testing"

func TestNoteWithoutBody(t *testing.T) {
	data := mfODT(t, "", `<text:p>a<text:note text:note-class="footnote"><text:note-citation>1</text:note-citation></text:note>b</text:p>`, nil)
	if _, err := mfRead(t, data); err != nil {
		t.Fatal(err)
	}
}
