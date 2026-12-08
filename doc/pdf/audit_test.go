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
