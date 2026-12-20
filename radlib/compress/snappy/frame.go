package snappy

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

const (
	chunkCompressed   = 0x00
	chunkUncompressed = 0x01
	chunkPadding      = 0xfe
	chunkStreamID     = 0xff
	maxChunkData      = 1 << 16 // uncompressed bytes per chunk
	streamID          = "sNaPpY"
)

var (
	errChecksum = errors.New("snappy: checksum mismatch")
	errNoStream = errors.New("snappy: missing stream identifier")
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func maskedCRC(b []byte) uint32 {
	c := crc32.Checksum(b, castagnoli)
	return (c>>15 | c<<17) + 0xa282ead8
}

// Reader decompresses the Snappy framing format.
type Reader struct {
	r       *bufio.Reader
	buf     []byte
	out     []byte
	rd      int
	err     error
	started bool
}

// NewReader returns a reader for a Snappy framed stream. Concatenated
// streams are read as one.
func NewReader(r io.Reader) *Reader {
	z := new(Reader)
	z.Reset(r)
	return z
}

// Reset makes the reader read from r, keeping its buffers.
func (z *Reader) Reset(r io.Reader) {
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReaderSize(r, 64<<10)
	}
	*z = Reader{r: br, buf: z.buf, out: z.out[:0]}
}

// Read implements io.Reader.
func (z *Reader) Read(p []byte) (int, error) {
	for z.rd == len(z.out) {
		if z.err != nil {
			return 0, z.err
		}
		z.err = z.next()
	}
	n := copy(p, z.out[z.rd:])
	z.rd += n
	return n, nil
}

func (z *Reader) next() error {
	z.out, z.rd = z.out[:0], 0
	hdr, err := z.r.Peek(4)
	if err != nil {
		if err == io.EOF && len(hdr) == 0 {
			if !z.started {
				return io.ErrUnexpectedEOF
			}
			return io.EOF
		}
		return unexpected(err)
	}
	typ := hdr[0]
	n := int(hdr[1]) | int(hdr[2])<<8 | int(hdr[3])<<16
	z.r.Discard(4)
	if !z.started && typ != chunkStreamID {
		return errNoStream
	}
	if typ == chunkPadding || typ >= 0x80 && typ != chunkStreamID {
		if _, err := z.r.Discard(n); err != nil {
			return unexpected(err)
		}
		return nil
	}
	if cap(z.buf) < n {
		z.buf = make([]byte, n)
	}
	b := z.buf[:n]
	if _, err := io.ReadFull(z.r, b); err != nil {
		return unexpected(err)
	}
	switch typ {
	case chunkStreamID:
		if string(b) != streamID {
			return errNoStream
		}
		z.started = true
	case chunkCompressed, chunkUncompressed:
		if n < 4 {
			return ErrCorrupt
		}
		sum := binary.LittleEndian.Uint32(b)
		if typ == chunkUncompressed {
			if n-4 > maxChunkData {
				return ErrCorrupt
			}
			z.out = append(z.out, b[4:]...)
		} else {
			if cap(z.out) < maxChunkData {
				z.out = make([]byte, 0, maxChunkData)
			}
			out, err := DecodeLimit(z.out[:0], b[4:], maxChunkData)
			if err != nil {
				return err
			}
			z.out = out
		}
		if maskedCRC(z.out) != sum {
			z.out = z.out[:0]
			return errChecksum
		}
	default:
		return ErrCorrupt // reserved unskippable chunk
	}
	return nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Writer compresses data into the Snappy framing format.
type Writer struct {
	w       io.Writer
	buf     []byte
	out     []byte
	enc     Encoder
	started bool
	err     error
}

// NewWriter returns a Writer that writes a framed stream to w. Data is
// buffered into 64 KiB chunks; call Flush to emit a shorter one.
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w}
}

// Reset makes the writer start a new stream on w.
func (z *Writer) Reset(w io.Writer) {
	z.w, z.buf, z.started, z.err = w, z.buf[:0], false, nil
}

// Write implements io.Writer.
func (z *Writer) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 && z.err == nil {
		if len(z.buf) == 0 && len(p) >= maxChunkData {
			z.err = z.chunk(p[:maxChunkData])
			p = p[maxChunkData:]
			n += maxChunkData
			continue
		}
		c := min(maxChunkData-len(z.buf), len(p))
		z.buf = append(z.buf, p[:c]...)
		p = p[c:]
		n += c
		if len(z.buf) == maxChunkData {
			z.err = z.chunk(z.buf)
			z.buf = z.buf[:0]
		}
	}
	return n, z.err
}

func (z *Writer) chunk(p []byte) error {
	if !z.started {
		z.started = true
		if _, err := z.w.Write([]byte{chunkStreamID, 6, 0, 0, 's', 'N', 'a', 'P', 'p', 'Y'}); err != nil {
			return err
		}
	}
	z.out = z.enc.Encode(z.out, p)
	typ := byte(chunkCompressed)
	body := z.out
	if len(body) >= len(p)-len(p)/8 { // not worth it: store
		typ, body = chunkUncompressed, p
	}
	n := len(body) + 4
	hdr := [8]byte{typ, byte(n), byte(n >> 8), byte(n >> 16)}
	binary.LittleEndian.PutUint32(hdr[4:], maskedCRC(p))
	if _, err := z.w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := z.w.Write(body)
	return err
}

// Flush writes buffered data as a chunk.
func (z *Writer) Flush() error {
	if z.err == nil && (len(z.buf) > 0 || !z.started) {
		z.err = z.chunk(z.buf)
		z.buf = z.buf[:0]
	}
	return z.err
}

// Close flushes buffered data. It does not close the underlying writer.
func (z *Writer) Close() error { return z.Flush() }
