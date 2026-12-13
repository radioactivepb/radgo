package textenc

import (
	"errors"
	"fmt"
	"io"
)

// ErrUnknownLabel is returned, wrapped, by CharsetReader for a label that
// names no encoding.
var ErrUnknownLabel = errors.New("textenc: unknown encoding label")

// NewReader returns a reader that decodes r with e and yields UTF-8. It
// decodes in replacement mode, as DecodeString does: malformed input
// becomes U+FFFD, and the reader never fails on its own. It does not sniff
// a byte order mark (BOMSniff does; a UTF-8 BOM decoded with e is passed
// through as U+FEFF). Errors from r other than io.EOF are returned after
// the text decoded before them. The reader reads r in chunks of 4 KiB and
// is for one goroutine at a time.
func (e *Encoding) NewReader(r io.Reader) io.Reader {
	return &reader{r: r, d: e.NewDecoder()}
}

// CharsetReader returns NewReader(r) for the encoding label names, or an
// error wrapping ErrUnknownLabel. It has the signature of
// encoding/xml.Decoder.CharsetReader, so it can be assigned there:
//
//	dec := xml.NewDecoder(body)
//	dec.CharsetReader = textenc.CharsetReader
func CharsetReader(label string, r io.Reader) (io.Reader, error) {
	e := Lookup(label)
	if e == nil {
		return nil, fmt.Errorf("textenc: encoding %q: %w", label, ErrUnknownLabel)
	}
	return e.NewReader(r), nil
}

type reader struct {
	r   io.Reader
	d   *Decoder
	buf []byte // input chunk
	out []byte // decoded text not yet returned
	err error  // from r, returned once out is drained
}

func (z *reader) Read(p []byte) (int, error) {
	for len(z.out) == 0 && z.err == nil {
		if z.buf == nil {
			z.buf = make([]byte, 4<<10)
		}
		n, err := z.r.Read(z.buf)
		z.out = z.d.Decode(z.out[:0], z.buf[:n], err == io.EOF)
		if err != nil {
			z.err = err
		}
	}
	if len(p) == 0 {
		return 0, nil
	}
	if len(z.out) > 0 {
		n := copy(p, z.out)
		z.out = z.out[n:]
		return n, nil
	}
	return 0, z.err
}
