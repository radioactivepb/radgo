package toml

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
)

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestDecoderMaxBytes(t *testing.T) {
	doc := "a = 1\nb = \"" + strings.Repeat("x", 100) + "\"\n"
	var v map[string]any

	// Exactly at the limit decodes.
	if err := NewDecoder(strings.NewReader(doc)).SetMaxBytes(int64(len(doc))).Decode(&v); err != nil {
		t.Fatalf("at limit: %v", err)
	}
	// One byte over fails with ErrTooLarge, reading at most limit+1 bytes.
	cr := &countingReader{r: strings.NewReader(doc + strings.Repeat(" ", 1000))}
	err := NewDecoder(cr).SetMaxBytes(int64(len(doc))).Decode(&v)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over limit: got %v, want ErrTooLarge", err)
	}
	if !strings.HasPrefix(err.Error(), "toml: ") {
		t.Errorf("error %q lacks the package prefix", err)
	}
	if cr.n > int64(len(doc))+1 {
		t.Errorf("read %d bytes, want at most %d", cr.n, len(doc)+1)
	}
	// Negative and MaxInt64 mean no limit.
	for _, n := range []int64{-1, math.MaxInt64} {
		if err := NewDecoder(strings.NewReader(doc)).SetMaxBytes(n).Decode(&v); err != nil {
			t.Errorf("SetMaxBytes(%d): %v", n, err)
		}
	}
}

func TestDecoderDefaultMaxBytes(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates DefaultMaxBytes")
	}
	// A comment just over the default limit: the zero Decoder refuses it.
	big := append([]byte("#"), bytes.Repeat([]byte("x"), DefaultMaxBytes)...)
	var v map[string]any
	if err := NewDecoder(bytes.NewReader(big)).Decode(&v); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("zero limit: got %v, want ErrTooLarge", err)
	}
	if err := NewDecoder(bytes.NewReader(big)).SetMaxBytes(-1).Decode(&v); err != nil {
		t.Fatalf("no limit: %v", err)
	}
}
