package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestTextLibreOffice(t *testing.T) {
	r, err := OpenFile("testdata/text/lo-writer.pdf", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Text()
	if err != nil {
		t.Fatal(err)
	}
	want := `Quarterly report

The office moved to a new building in March. Everyone helped carry the boxes, and the coffee
machine survived the trip.

Some words are bold and some are italic. Ligatures: office, fluffy, affirm.

Item Count Price

Apples 12 3.50

Pears 7 2.25

שלום עולם

Unicode: naïve café, Straße, Ελληνικά, Русский.
` + "\f"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTextColumns(t *testing.T) {
	r, err := OpenFile("testdata/text/columns.pdf", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := r.Text()
	last := -1
	for i := 1; i <= 14; i++ {
		at := strings.Index(got, fmt.Sprintf("Paragraph %d:", i))
		if at < 0 || at < last {
			t.Fatalf("paragraph %d out of order in\n%s", i, got)
		}
		last = at
	}
}

func TestTextMinimal(t *testing.T) {
	doc := minimalPDF("BT /F1 12 Tf 10 50 Td (Hello) Tj 30 0 Td [(W) 80 (orld)] TJ ET")
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := r.Page(0)
	got, _ := p.Text()
	if got != "Hello World\n" {
		t.Errorf("got %q", got)
	}
	chars, _ := p.Chars()
	if len(chars) != 10 || chars[0].Text != "H" || chars[0].X0 != 10 || chars[0].Size != 12 {
		t.Errorf("chars %+v", chars)
	}
}

func TestVisualToLogical(t *testing.T) {
	for in, want := range map[string]string{
		"abc":          "abc",
		"םולש":         "שלום",
		"םלוע םולש":    "שלום עולם",
		"123 םולש":     "שלום 123",
		"(15)ב":        "ב(15)",
		"hello םולש x": "hello שלום x",
	} {
		if got := visualToLogical(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestTextString(t *testing.T) {
	for in, want := range map[String]string{
		"plain":                           "plain",
		"\xfe\xff\x00A\x00\xe9":           "Aé",
		"\x80\x93":                        "•ﬁ",
		"\xef\xbb\xbfutf8 \xc3\xa9":       "utf8 é",
		"\xfe\xff\x00\x1bfr\x00\x1b\x00B": "B",
	} {
		if got := TextString(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestGlyphUnicode(t *testing.T) {
	for in, want := range map[string]string{
		"A": "A", "fi": "ﬁ", "uni0041": "A", "uni00410042": "AB", "u1F600": "😀",
		"f_f_i": "fffi"[:0] + "ffi", "A.sc": "A", "Lcommaaccent": "Ļ", "nonsense": "",
	} {
		if got := glyphUnicode(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}
