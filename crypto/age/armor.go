package age

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
)

// ASCII armor (age spec, "ASCII armor"): strict PEM with no headers,
// standard padded base64 in 64-column lines, LF or CRLF line ends, and
// whitespace allowed only before and after.

const (
	armorHeader   = "-----BEGIN AGE ENCRYPTED FILE-----"
	armorFooter   = "-----END AGE ENCRYPTED FILE-----"
	armorBytes    = columns / 4 * 3 // bytes per full line
	maxWhitespace = 1024            // around an armored file
)

var armorB64 = base64.StdEncoding.Strict()

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// isArmored reports whether br starts, after whitespace, with "-----",
// as armor does and a binary age file cannot. A malformed armor line is
// then an armor error rather than a header error.
func isArmored(br *bufio.Reader) bool {
	b, _ := br.Peek(maxWhitespace + 5)
	b = bytes.TrimLeftFunc(b, func(r rune) bool { return r < 0x80 && isSpace(byte(r)) })
	return bytes.HasPrefix(b, []byte("-----"))
}

// NewArmorWriter returns a writer that writes the ASCII-armored form of
// what is written to it on dst. Close writes the last line and the
// footer; it does not close dst.
//
//	a := age.NewArmorWriter(dst)
//	w, _ := age.Encrypt(a, recipient)
//	// write plaintext to w, then
//	w.Close()
//	a.Close()
func NewArmorWriter(dst io.Writer) io.WriteCloser {
	return &armorWriter{dst: dst}
}

type armorWriter struct {
	dst     io.Writer
	started bool
	buf     []byte // fewer than armorBytes pending bytes
	line    [columns + 1]byte
	err     error
}

func (w *armorWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if !w.started {
		w.started = true
		if _, err := io.WriteString(w.dst, armorHeader+"\n"); err != nil {
			w.err = err
			return 0, err
		}
	}
	n := 0
	for len(p) > 0 {
		k := min(armorBytes-len(w.buf), len(p))
		w.buf = append(w.buf, p[:k]...)
		p = p[k:]
		n += k
		if len(w.buf) == armorBytes {
			if err := w.writeLine(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

func (w *armorWriter) writeLine() error {
	m := armorB64.EncodedLen(len(w.buf))
	armorB64.Encode(w.line[:], w.buf)
	w.line[m] = '\n'
	w.buf = w.buf[:0]
	if _, err := w.dst.Write(w.line[:m+1]); err != nil {
		w.err = err
		return err
	}
	return nil
}

func (w *armorWriter) Close() error {
	if w.err != nil {
		if w.err == errClosed {
			return nil
		}
		return w.err
	}
	if !w.started {
		w.started = true
		if _, err := io.WriteString(w.dst, armorHeader+"\n"); err != nil {
			w.err = err
			return err
		}
	}
	if len(w.buf) > 0 {
		if err := w.writeLine(); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w.dst, armorFooter+"\n"); err != nil {
		w.err = err
		return err
	}
	w.err = errClosed
	return nil
}

type armorReader struct {
	r       *bufio.Reader
	started bool
	buf     [armorBytes]byte
	unread  []byte
	err     error
}

func armorErr(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidArmor}, args...)...)
}

// line reads one line, without its LF or CRLF.
func (r *armorReader) line() ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.r.ReadSlice('\n')
		if len(line)+len(chunk) > columns+2 {
			return nil, armorErr("line too long")
		}
		line = append(line, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			if len(line) == 0 {
				return nil, armorErr("missing footer")
			}
			return line, nil
		}
		if err != nil {
			return nil, err
		}
		break
	}
	line = bytes.TrimSuffix(line, []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	return line, nil
}

func (r *armorReader) Read(p []byte) (int, error) {
	if len(r.unread) == 0 && r.err == nil {
		r.err = r.next()
	}
	if len(r.unread) > 0 {
		n := copy(p, r.unread)
		r.unread = r.unread[n:]
		return n, nil
	}
	return 0, r.err
}

// next decodes the next line into unread. It returns io.EOF after the
// footer and any trailing whitespace.
func (r *armorReader) next() error {
	if !r.started {
		for i := 0; ; i++ {
			c, err := r.r.ReadByte()
			if err != nil {
				return armorErr("missing header")
			}
			if !isSpace(c) {
				r.r.UnreadByte()
				break
			}
			if i == maxWhitespace {
				return armorErr("too much leading whitespace")
			}
		}
		line, err := r.line()
		if err != nil {
			return err
		}
		if string(line) != armorHeader {
			return armorErr("invalid first line")
		}
		r.started = true
	}
	line, err := r.line()
	if err != nil {
		return err
	}
	if string(line) == armorFooter {
		return r.trailing()
	}
	if len(line) == 0 || len(line) > columns || len(line)%4 != 0 {
		return armorErr("invalid line length %d", len(line))
	}
	for _, c := range line {
		if !(c == '=' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '+' || c == '/') {
			return armorErr("invalid character %q", c)
		}
	}
	n, err := armorB64.Decode(r.buf[:], line)
	if err != nil {
		return armorErr("%v", err)
	}
	r.unread = r.buf[:n]
	if n < armorBytes {
		line, err := r.line()
		if err != nil {
			return err
		}
		if string(line) != armorFooter {
			return armorErr("short line not followed by footer")
		}
		// The data of this line is returned before the io.EOF.
		return r.trailing()
	}
	return nil
}

func (r *armorReader) trailing() error {
	b, err := io.ReadAll(io.LimitReader(r.r, maxWhitespace+1))
	if err != nil {
		return err
	}
	if len(b) > maxWhitespace {
		return armorErr("too much trailing data")
	}
	for _, c := range b {
		if !isSpace(c) {
			return armorErr("trailing data after footer")
		}
	}
	return io.EOF
}
