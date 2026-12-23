package term

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadLine(t *testing.T) {
	long := strings.Repeat("a", 10)
	for _, c := range []struct {
		in   string
		want string
		err  error
	}{
		{"pw\n", "pw", nil},
		{"pw\r\n", "pw", nil},
		{"pw\nrest", "pw", nil},
		{"pw", "pw", nil},
		{"\n", "", nil},
		{"", "", io.EOF},
		{"a\rb\n", "a\rb", nil},
		{long + "\n", long, nil},
		{long + "\r\n", long, nil},
		{long + "a\n", "", ErrTooLarge},
		{long + "a\r\n", "", ErrTooLarge},
		{long + long + long + "\n", "", ErrTooLarge},
		{long + "a", "", ErrTooLarge},
	} {
		r := strings.NewReader(c.in)
		b, err := readLine(iotest.OneByteReader(r), len(long))
		if string(b) != c.want || !errors.Is(err, c.err) && err != c.err {
			t.Errorf("%q: %q, %v; want %q, %v", c.in, b, err, c.want, c.err)
		}
		// Nothing past the line is taken.
		if c.err == nil && strings.Contains(c.in, "\n") {
			rest, _ := io.ReadAll(r)
			if want := c.in[strings.IndexByte(c.in, '\n')+1:]; string(rest) != want {
				t.Errorf("%q: left %q, want %q", c.in, rest, want)
			}
		}
	}
	// A read error is returned, and nothing with it.
	boom := errors.New("boom")
	b, err := readLine(io.MultiReader(bytes.NewReader([]byte("par")), iotest.ErrReader(boom)), 10)
	if err != boom || b != nil {
		t.Errorf("read error: %q, %v", b, err)
	}
}
