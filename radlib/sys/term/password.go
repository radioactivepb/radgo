package term

import (
	"errors"
	"io"
)

// readLine reads up to and including '\n' from r one byte at a time, so
// nothing after the line is taken from the terminal, and returns the line
// without "\n" or "\r\n". A line over max bytes is read to its end and
// dropped (the bytes kept so far are zeroed), and readLine returns
// ErrTooLarge. At end of input it returns what it has, or io.EOF if it
// has nothing.
func readLine(r io.Reader, max int) ([]byte, error) {
	b := make([]byte, 0, max+1) // never grown, so no copy of it is left behind
	var c [1]byte
	tooLarge := false
	for {
		n, err := r.Read(c[:])
		if n > 0 {
			if c[0] == '\n' {
				break
			}
			if !tooLarge {
				if len(b) >= max+1 { // one more for a '\r' before '\n'
					clear(b)
					b, tooLarge = b[:0], true
				} else {
					b = append(b, c[0])
				}
			}
			continue
		}
		if errors.Is(err, io.EOF) {
			if !tooLarge && len(b) == 0 {
				return nil, io.EOF
			}
			break
		}
		if err != nil {
			clear(b)
			return nil, err
		}
	}
	if tooLarge {
		return nil, ErrTooLarge
	}
	if len(b) > 0 && b[len(b)-1] == '\r' {
		b = b[:len(b)-1]
	}
	if len(b) > max {
		clear(b)
		return nil, ErrTooLarge
	}
	return b, nil
}
