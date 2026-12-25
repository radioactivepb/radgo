// Package ogg reads and writes Ogg files (RFC 3533) with the Opus
// (RFC 7845), Vorbis, FLAC and Theora mappings.
//
// The page layer (Page, PageReader, PageWriter) works with any Ogg
// stream; Reader and Writer add packets, codec headers and timestamps
// on top and implement media.Demuxer and media.Muxer.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package ogg

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

// Header type flags.
const (
	FlagContinued = 1 // first packet on the page continues one from the previous page
	FlagBOS       = 2 // first page of a logical stream
	FlagEOS       = 4 // last page of a logical stream
)

// MaxPageSize is the largest possible page: 27 header bytes, 255 lacing
// values and 255*255 data bytes.
const MaxPageSize = 27 + 255 + 255*255

// Errors returned, possibly wrapped, for damaged, unsupported or
// oversized data.
var (
	ErrCRC     = errors.New("ogg: page CRC mismatch")
	ErrVersion = errors.New("ogg: unsupported stream structure version")
	ErrFormat  = errors.New("ogg: malformed page")
	// ErrTooLarge is wrapped by the error for a packet over
	// Reader.MaxPacket.
	ErrTooLarge = errs.Kind("ogg: packet too large", media.ErrTooLarge)
)

// Page is one Ogg page.
type Page struct {
	Flags    uint8
	Granule  int64 // -1 when no packet ends on the page
	Serial   uint32
	Sequence uint32
	// Segments is the lacing table; Data is the page body.
	Segments []uint8
	Data     []byte
	// Pos is the page's byte offset in the stream.
	Pos int64
}

// Packets splits the page body by its lacing table. The last element is
// incomplete (continued on the next page) when the final lacing value is
// 255; lastComplete reports whether it ended on this page.
func (p *Page) Packets() (parts [][]byte, lastComplete bool) {
	off, start := 0, 0
	lastComplete = true
	for i, s := range p.Segments {
		off += int(s)
		if s < 255 {
			parts = append(parts, p.Data[start:off])
			start = off
		} else if i == len(p.Segments)-1 {
			parts = append(parts, p.Data[start:off])
			lastComplete = false
		}
	}
	return parts, lastComplete
}

var crcTable = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return
}()

func crcUpdate(c uint32, b []byte) uint32 {
	for _, v := range b {
		c = c<<8 ^ crcTable[byte(c>>24)^v]
	}
	return c
}

// PageReader reads pages from a byte stream, resynchronising past
// garbage and pages with bad checksums.
type PageReader struct {
	r   *bufio.Reader
	pos int64
	buf []byte
	// Strict makes ReadPage return ErrCRC instead of skipping damaged pages.
	Strict bool
	// Skipped counts bytes skipped while resynchronising.
	Skipped int64
}

// NewPageReader returns a PageReader that reads from r.
func NewPageReader(r io.Reader) *PageReader {
	return &PageReader{r: bufio.NewReaderSize(r, 64<<10), buf: make([]byte, MaxPageSize)}
}

// Reset makes the reader read from r, counting positions from pos.
func (pr *PageReader) Reset(r io.Reader, pos int64) {
	pr.r.Reset(r)
	pr.pos = pos
}

// ReadPage returns the next page. The returned Data and Segments are
// valid until the next call.
func (pr *PageReader) ReadPage() (*Page, error) {
	for {
		hdr, err := pr.r.Peek(27)
		if len(hdr) < 4 {
			if err == nil || err == io.EOF {
				if len(hdr) > 0 {
					pr.Skipped += int64(len(hdr))
				}
				return nil, io.EOF
			}
			return nil, err
		}
		if string(hdr[:4]) != "OggS" {
			if !pr.skip(hdr) {
				continue
			}
		}
		if len(hdr) < 27 {
			if err == io.EOF && !pr.Strict {
				// Truncated final page: skip what is there.
				pr.Skipped += int64(len(hdr))
				return nil, io.EOF
			}
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if hdr[4] != 0 {
			if pr.Strict {
				return nil, ErrVersion
			}
			pr.discard(1)
			continue
		}
		nseg := int(hdr[26])
		full, err := pr.r.Peek(27 + nseg)
		if len(full) < 27+nseg {
			if err == io.EOF && !pr.Strict {
				pr.discard(1) // the same
				continue
			}
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		body := 0
		for _, s := range full[27:] {
			body += int(s)
		}
		n := 27 + nseg + body
		full, err = pr.r.Peek(n)
		if len(full) < n {
			if err == io.EOF {
				if pr.Strict {
					return nil, io.ErrUnexpectedEOF
				}
				// Truncated final page: skip what is there.
				pr.discard(1)
				continue
			}
			return nil, err
		}
		want := binary.LittleEndian.Uint32(full[22:])
		c := crcUpdate(0, full[:22])
		c = crcUpdate(c, []byte{0, 0, 0, 0})
		c = crcUpdate(c, full[26:])
		if c != want {
			if pr.Strict {
				return nil, ErrCRC
			}
			pr.discard(1)
			continue
		}
		buf := pr.buf[:n]
		copy(buf, full)
		p := &Page{
			Flags:    buf[5],
			Granule:  int64(binary.LittleEndian.Uint64(buf[6:])),
			Serial:   binary.LittleEndian.Uint32(buf[14:]),
			Sequence: binary.LittleEndian.Uint32(buf[18:]),
			Segments: buf[27 : 27+nseg],
			Data:     buf[27+nseg:],
			Pos:      pr.pos,
		}
		pr.discard(n)
		pr.Skipped -= 0
		return p, nil
	}
}

// skip discards bytes up to the next "OggS" candidate. It reports
// whether hdr (re-peeked) now starts with the capture pattern.
func (pr *PageReader) skip(hdr []byte) bool {
	i := 1
	for ; i < len(hdr); i++ {
		if hdr[i] == 'O' {
			break
		}
	}
	pr.discard(i)
	pr.Skipped += int64(i)
	return false
}

func (pr *PageReader) discard(n int) {
	m, _ := pr.r.Discard(n)
	pr.pos += int64(m)
}

// Pos returns the offset of the next byte to be read.
func (pr *PageReader) Pos() int64 { return pr.pos }

// PageWriter writes pages.
type PageWriter struct {
	w   io.Writer
	buf []byte
	// N counts bytes written.
	N int64
}

// NewPageWriter returns a PageWriter that writes to w.
func NewPageWriter(w io.Writer) *PageWriter {
	return &PageWriter{w: w, buf: make([]byte, 0, MaxPageSize)}
}

// WritePage writes p, computing its checksum. len(p.Segments) must be at
// most 255 and the lacing values must add up to len(p.Data).
func (pw *PageWriter) WritePage(p *Page) error {
	if len(p.Segments) > 255 {
		return fmt.Errorf("ogg: %d segments on one page", len(p.Segments))
	}
	sum := 0
	for _, s := range p.Segments {
		sum += int(s)
	}
	if sum != len(p.Data) {
		return errors.New("ogg: lacing values do not match the page body")
	}
	b := pw.buf[:0]
	b = append(b, 'O', 'g', 'g', 'S', 0, p.Flags)
	b = binary.LittleEndian.AppendUint64(b, uint64(p.Granule))
	b = binary.LittleEndian.AppendUint32(b, p.Serial)
	b = binary.LittleEndian.AppendUint32(b, p.Sequence)
	b = append(b, 0, 0, 0, 0, byte(len(p.Segments)))
	b = append(b, p.Segments...)
	b = append(b, p.Data...)
	binary.LittleEndian.PutUint32(b[22:], crcUpdate(0, b))
	pw.buf = b
	n, err := pw.w.Write(b)
	pw.N += int64(n)
	return err
}
