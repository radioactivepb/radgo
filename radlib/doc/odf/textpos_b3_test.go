package odf

import "testing"

func TestTextPositionBlank(t *testing.T) {
	data := mfODT(t, `<style:style style:name="T1" style:family="text"><style:text-properties style:text-position=" "/></style:style>`,
		`<text:p>a<text:span text:style-name="T1">b</text:span></text:p>`, nil)
	d, err := mfRead(t, data)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Text(); got != "ab\n" && got != "ab" {
		t.Errorf("text %q", got)
	}
}
