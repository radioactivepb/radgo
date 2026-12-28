package opc

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestTotal(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range []string{"a", "b"} {
		w, _ := z.Create(name)
		w.Write([]byte(strings.Repeat(name, 10000)))
	}
	z.Close()
	for _, limit := range []int64{0, 20000, 19999, 15000, 10000, 1} {
		r, err := NewReaderTotal(bytes.NewReader(b.Bytes()), int64(b.Len()), 10000, limit)
		if err != nil {
			t.Fatal(err)
		}
		// Half of a, all of it twice, then b.
		n := min(5000, cmpMax(limit))
		rc, err := r.Open("a")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := io.Copy(io.Discard, io.LimitReader(rc, 5000)); got != n {
			t.Errorf("limit %d: read %d, want %d", limit, got, n)
		}
		rc.Close()
		for range 2 {
			got, err := r.Read("a")
			if want := min(10000, cmpMax(limit)); int64(len(got)) != want || (err != nil) != (want < 10000) {
				t.Errorf("limit %d: a gives %d bytes, %v", limit, len(got), err)
			}
		}
		got, err := r.Read("b")
		want := min(10000, max(cmpMax(limit)-10000, 0))
		if int64(len(got)) != want || errors.Is(err, ErrTotal) != (want < 10000) {
			t.Errorf("limit %d: b gives %d bytes, %v, want %d", limit, len(got), err, want)
		}
		if err := r.TotalErr(); errors.Is(err, ErrTooLarge) != (want < 10000) {
			t.Errorf("limit %d: TotalErr %v", limit, err)
		}
	}
}

// cmpMax is a total limit as a number to compare with.
func cmpMax(n int64) int64 {
	if n <= 0 {
		return 1 << 62
	}
	return n
}
