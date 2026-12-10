package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"testing"
)

// refusedFilterPDF builds a file whose object 4 lives in object stream 5,
// whose /Filter is object 7, which lives in object stream 8. Object 6
// decodes to big bytes, for spending the budget. Once the budget is
// spent, loading object 4 refuses object 7, so stream 5 is read without
// its filter and its header does not parse (issue #88).
func refusedFilterPDF(t *testing.T, big int, opt *Options) *Reader {
	t.Helper()
	member := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>"
	hdr := "4 0 "
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write([]byte(hdr + member))
	w.Close()
	stm5 := fmt.Sprintf("<< /Type /ObjStm /N 1 /First %d /Length %d /Filter 7 0 R >>\nstream\n%s\nendstream",
		len(hdr), z.Len(), z.String())
	hdr8 := "7 0 "
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"null",
		stm5,
		flateStream("", bytes.Repeat([]byte(" "), big)),
		"null",
		flateStream(fmt.Sprintf("/Type /ObjStm /N 1 /First %d", len(hdr8)), []byte(hdr8+"/FlateDecode")),
	)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), opt)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.xref[4] = xrefEntry{kind: 2, off: 5, idx: 0}
	r.xref[7] = xrefEntry{kind: 2, off: 8, idx: 0}
	r.mu.Unlock()
	return r
}

// A refusal inside a load (here the object stream's indirect /Filter)
// must not leave a cached nil behind: every later ObjectErr and
// ResolveErr call still reports the budget (issue #88).
func TestRefusalInsideLoadNotCached(t *testing.T) {
	r := refusedFilterPDF(t, 4096, &Options{MaxDecodeTotal: 1000})
	s, _ := r.Object(Ref{Num: 6}).(*Stream)
	if _, err := r.ReadStream(s); !errors.Is(err, ErrDecodeBudget) {
		t.Fatalf("ReadStream: err = %v, want ErrDecodeBudget", err)
	}
	for i := 0; i < 3; i++ {
		if o, err := r.ObjectErr(Ref{Num: 4}); o != nil || !errors.Is(err, ErrDecodeBudget) {
			t.Errorf("call %d: ObjectErr = %#v, %v; want nil, ErrDecodeBudget", i, o, err)
		}
		if o, err := r.ResolveErr(Ref{Num: 4}); o != nil || !errors.Is(err, ErrDecodeBudget) {
			t.Errorf("call %d: ResolveErr = %#v, %v; want nil, ErrDecodeBudget", i, o, err)
		}
	}
}

// With budget left the same file loads object 4 through the indirect
// filter.
func TestRefusedFilterPDFWithinBudget(t *testing.T) {
	r := refusedFilterPDF(t, 10, nil)
	if o, err := r.ObjectErr(Ref{Num: 4}); o == nil || err != nil {
		t.Fatalf("ObjectErr = %#v, %v; want the page", o, err)
	}
	if n := r.NumPages(); n != 2 {
		t.Errorf("NumPages = %d, want 2", n)
	}
}

// The same through an object stream that is itself refused: the xref puts
// object stream 5 inside stream 6 (whose decode spends the budget), so once the budget is spent
// stream 5 comes out missing (ErrMalformed), not refused. Neither the
// object nor the object stream may be cached as missing (issue #88).
func TestRefusedObjStreamNotCachedAsMissing(t *testing.T) {
	r := budgetObjStmPDF(t, 4096, &Options{MaxDecodeTotal: 1000})
	r.mu.Lock()
	r.xref[5] = xrefEntry{kind: 2, off: 6, idx: 0}
	r.mu.Unlock()
	s, _ := r.Object(Ref{Num: 6}).(*Stream)
	if _, err := r.ReadStream(s); !errors.Is(err, ErrDecodeBudget) {
		t.Fatalf("ReadStream: err = %v, want ErrDecodeBudget", err)
	}
	for i := 0; i < 3; i++ {
		if o, err := r.ObjectErr(Ref{Num: 4}); o != nil || !errors.Is(err, ErrDecodeBudget) {
			t.Errorf("call %d: ObjectErr = %#v, %v; want nil, ErrDecodeBudget", i, o, err)
		}
		if o, err := r.ResolveErr(Ref{Num: 4}); o != nil || !errors.Is(err, ErrDecodeBudget) {
			t.Errorf("call %d: ResolveErr = %#v, %v; want nil, ErrDecodeBudget", i, o, err)
		}
	}
}
