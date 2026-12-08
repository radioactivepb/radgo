package pdf

import (
	"bytes"
	"testing"
)

// A run of stray ')' or '>' bytes was skipped by recursing once per byte,
// so a small compressed content stream overflowed the goroutine stack,
// which is fatal and cannot be recovered.
func TestLexerStrayCloseRun(t *testing.T) {
	for _, c := range []byte{')', '>'} {
		run := bytes.Repeat([]byte{c}, 24<<20)
		if c == '>' {
			run = append([]byte(" "), bytes.Repeat([]byte("> "), 12<<20)...)
		}
		l := newMemLexer(append(run, " 5 "...))
		var last token
		for {
			tk := l.token()
			if tk.kind == tEOF {
				break
			}
			last = tk
		}
		if last.kind != tInt || last.i != 5 {
			t.Errorf("%q: last token %+v, want 5", c, last)
		}
	}
}

// An /ICCBased colour space array with no stream indexed past its end.
func TestICCBasedShortArray(t *testing.T) {
	doc := minimalPDF("/CS0 cs 0 0 m 1 1 l S")
	doc = bytes.Replace(doc, []byte("/Font<<"), []byte("/ColorSpace<</CS0[/ICCBased]>>/Font<<"), 1)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	p.Text()
}

// An RC4 /Length of 256 bits asked for a key longer than the 16 bytes an
// MD5 sum holds, and slicing it panicked.
func TestEncryptOversizedKeyLength(t *testing.T) {
	hex32 := "<" + string(bytes.Repeat([]byte("00"), 32)) + ">"
	for _, enc := range []string{
		"<</Filter/Standard/V 2/R 3/Length 256/P -4/O " + hex32 + "/U " + hex32 + ">>",
		"<</Filter/Standard/V 5/R 3/P -4/O " + hex32 + "/U " + hex32 + ">>",
		"<</Filter/Standard/V 3/R 2/Length 256/P -4/O " + hex32 + "/U " + hex32 + ">>",
	} {
		doc := minimalPDF("")
		doc = bytes.Replace(doc, []byte("/Root 1 0 R"), []byte("/Root 1 0 R/Encrypt "+enc+"/ID[<00><00>]"), 1)
		_, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
		if err == nil {
			t.Logf("%s: opened", enc)
		}
	}
}
