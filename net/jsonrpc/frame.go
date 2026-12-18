package jsonrpc

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// Header block limits for HeaderFraming. LSP sends two short fields.
const (
	maxHeaderLine  = 1024
	maxHeaderLines = 32
)

// frameReader reads whole messages from the stream.
type frameReader struct {
	br      *bufio.Reader
	framing Framing
	max     int
}

func newFrameReader(r io.Reader, framing Framing, max int) *frameReader {
	return &frameReader{br: bufio.NewReaderSize(r, 4096), framing: framing, max: max}
}

// readLine reads one line of at most limit bytes (not counting the line
// end), without the line end. At EOF with no data it returns io.EOF.
func (f *frameReader) readLine(limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := f.br.ReadSlice('\n')
		if len(buf)+len(chunk) > limit+2 { // room for "\r\n"
			return nil, ErrTooLarge
		}
		buf = append(buf, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if err == io.EOF && len(buf) > 0 {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		buf = bytes.TrimSuffix(buf[:len(buf)-1], []byte{'\r'})
		if len(buf) > limit {
			return nil, ErrTooLarge
		}
		return buf, nil
	}
}

// next returns the next message body. The caller owns it.
func (f *frameReader) next() ([]byte, error) {
	if f.framing == LineFraming {
		for {
			line, err := f.readLine(f.max)
			if err != nil {
				return nil, err
			}
			if len(bytes.TrimSpace(line)) > 0 {
				return line, nil
			}
		}
	}
	length := int64(-1)
	for i := 0; ; i++ {
		if i == maxHeaderLines {
			return nil, fmt.Errorf("%w: more than %d header lines", ErrTooLarge, maxHeaderLines)
		}
		line, err := f.readLine(maxHeaderLine)
		if err != nil {
			if err == io.EOF && i > 0 {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if len(line) == 0 {
			if i == 0 {
				// Tolerate stray blank lines between messages.
				i--
				continue
			}
			break
		}
		name, value, ok := bytes.Cut(line, []byte{':'})
		if !ok {
			return nil, fmt.Errorf("jsonrpc: malformed header line %q", line)
		}
		if !bytes.EqualFold(bytes.TrimSpace(name), []byte("Content-Length")) {
			continue
		}
		n, err := strconv.ParseInt(string(bytes.TrimSpace(value)), 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("jsonrpc: bad Content-Length %q", bytes.TrimSpace(value))
		}
		length = n
	}
	if length < 0 {
		return nil, errors.New("jsonrpc: header without Content-Length")
	}
	if length > int64(f.max) {
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrTooLarge, length, f.max)
	}
	// Read progressively rather than trusting the declared length for
	// one allocation.
	body, err := io.ReadAll(io.LimitReader(f.br, length))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) != length {
		return nil, io.ErrUnexpectedEOF
	}
	return body, nil
}

// appendFrame appends msg framed for f to dst.
func appendFrame(dst []byte, f Framing, msg []byte) []byte {
	if f == LineFraming {
		dst = append(dst, msg...)
		return append(dst, '\n')
	}
	dst = append(dst, "Content-Length: "...)
	dst = strconv.AppendInt(dst, int64(len(msg)), 10)
	dst = append(dst, "\r\n\r\n"...)
	return append(dst, msg...)
}
