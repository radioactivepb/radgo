package mailmsg

import (
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"strings"
)

// crlf turns every LF, CR and CRLF in s into CRLF.
func crlf(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + len(s)/32)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\r':
			b.WriteString("\r\n")
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
		case '\n':
			b.WriteString("\r\n")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// sevenBit reports whether s, with CRLF line ends, can be sent as 7bit:
// ASCII without NUL, and no line over 998 characters.
func sevenBit(s string) bool {
	line := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0 || c >= 0x80:
			return false
		case c == '\n':
			line = 0
		case c == '\r':
		default:
			if line++; line > maxLine {
				return false
			}
		}
	}
	return true
}

// writeQP writes s, with CRLF line ends, as quoted-printable.
func writeQP(w io.Writer, s string) error {
	q := quotedprintable.NewWriter(w)
	if _, err := io.WriteString(q, s); err != nil {
		return err
	}
	return q.Close()
}

// base64Writer writes base64 in lines of 76 characters with CRLF, the
// last line ended too (RFC 2045 section 6.8).
type base64Writer struct {
	w    io.Writer
	enc  io.WriteCloser
	line *lineWriter
}

func newBase64Writer(w io.Writer) *base64Writer {
	lw := &lineWriter{w: w}
	return &base64Writer{w: w, enc: base64.NewEncoder(base64.StdEncoding, lw), line: lw}
}

func (b *base64Writer) Write(p []byte) (int, error) { return b.enc.Write(p) }

// Close flushes the last characters and ends the last line.
func (b *base64Writer) Close() error {
	if err := b.enc.Close(); err != nil {
		return err
	}
	if b.line.col > 0 {
		if _, err := io.WriteString(b.w, "\r\n"); err != nil {
			return err
		}
	}
	return nil
}

// lineWriter breaks its input into lines of 76 characters.
type lineWriter struct {
	w   io.Writer
	col int
}

func (l *lineWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		k := min(76-l.col, len(p))
		if _, err := l.w.Write(p[:k]); err != nil {
			return n, err
		}
		n += k
		p = p[k:]
		if l.col += k; l.col == 76 {
			if _, err := io.WriteString(l.w, "\r\n"); err != nil {
				return n, err
			}
			l.col = 0
		}
	}
	return n, nil
}
