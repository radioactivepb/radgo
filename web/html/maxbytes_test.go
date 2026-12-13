package html

import (
	"errors"
	"io"
	"math"
	"strings"
	"testing"
)

// endless yields 'a' bytes forever and counts them.
type endless struct{ n int64 }

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	e.n += int64(len(p))
	return len(p), nil
}

// TestMaxBytes: Parse reads at most MaxBytes of r (zero means
// DefaultMaxBytes, negative no limit) and gives ErrTooLarge past it
// (api-review/radlib.md: Parse read all of r with no cap).
func TestMaxBytes(t *testing.T) {
	if DefaultMaxBytes != 256<<20 {
		t.Fatalf("DefaultMaxBytes = %d", DefaultMaxBytes)
	}
	doc := "<p>" + strings.Repeat("x", 997) // 1000 bytes
	for _, tc := range []struct {
		max int64
		ok  bool
	}{{1000, true}, {999, false}, {0, true}, {-1, true}} {
		p := Parser{MaxBytes: tc.max}
		n, err := p.Parse(strings.NewReader(doc))
		if tc.ok && (err != nil || n == nil) {
			t.Errorf("MaxBytes %d: %v", tc.max, err)
		}
		if !tc.ok && (!errors.Is(err, ErrTooLarge) || n != nil) {
			t.Errorf("MaxBytes %d: %v, %v; want ErrTooLarge", tc.max, n, err)
		}
	}
	// An endless body stops just past the limit.
	e := &endless{}
	p := Parser{MaxBytes: 1 << 20}
	if _, err := p.Parse(e); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("endless body: %v", err)
	}
	if e.n > 2<<20 {
		t.Fatalf("read %d bytes for a 1 MiB limit", e.n)
	}
	var _ io.Reader = e
}

// TestMaxBytesMaxInt64: MaxBytes of math.MaxInt64, the usual way to write
// "no limit", reads the whole input (it used to overflow max+1 and parse
// an empty document with a nil error; #97 comment 4237).
func TestMaxBytesMaxInt64(t *testing.T) {
	for _, max := range []int64{math.MaxInt64, math.MaxInt64 - 1, 12} {
		p := Parser{MaxBytes: max}
		n, err := p.Parse(strings.NewReader("<p>hello</p>"))
		if err != nil || n == nil || n.Text() != "hello" {
			var txt string
			if n != nil {
				txt = n.Text()
			}
			t.Errorf("MaxBytes %d: text %q, err %v; want \"hello\"", max, txt, err)
		}
	}
}
