// Package mp4 reads and writes MP4 files (ISO/IEC 14496-12 ISOBMFF and
// 14496-14), including QuickTime .mov files and fragmented MP4 as used by
// DASH, HLS and Media Source Extensions.
//
// Reader implements media.Demuxer and media.Seeker. It reads progressive
// files (moov before or after mdat) and fragmented ones (moof/mdat
// pairs, also from a plain io.Reader as a live stream), applies the
// edit list, and returns samples in file order; uncompressed sound, of which
// a file counts every frame as a sample, comes up to 1,024 frames to a
// packet. Codec setup records are
// returned in the form media.Track documents: avcC, hvcC, av1C and vpcC
// payloads, the AAC AudioSpecificConfig from esds, an OpusHead rebuilt
// from dOps, and a "fLaC" header rebuilt from dfLa.
//
// Writer implements media.Muxer. Given an io.WriteSeeker it writes a
// progressive file (mdat, then moov); with Fragmented set, or given a
// plain io.Writer, it writes a fragmented file whose fragments can be
// sent as they are produced.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package mp4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

// Errors the reader returns (possibly wrapped): ErrFormat for malformed
// data, ErrTooLarge for data over the reader's limits (ReaderOptions; by
// default a moov box over 256 MiB, a moof box over 64 MiB, a sample over
// 256 MiB, or more than 2^26 samples in one track). ErrTooLarge matches
// media.ErrTooLarge.
var (
	ErrFormat   = errors.New("mp4: malformed file")
	ErrTooLarge = errs.Kind("mp4: box too large", media.ErrTooLarge)
)

// box is a parsed box header.
type box struct {
	typ   string
	start int64 // offset of the header
	data  int64 // offset of the payload
	size  int64 // payload size; -1 means "to end of file"
}

// readBoxHeader reads a box header from r at offset off.
func readBoxHeader(r io.Reader, off int64) (box, error) {
	var h [16]byte
	if _, err := io.ReadFull(r, h[:8]); err != nil {
		return box{}, err
	}
	b := box{typ: string(h[4:8]), start: off}
	sz := int64(binary.BigEndian.Uint32(h[:4]))
	hl := int64(8)
	switch sz {
	case 0:
		b.size = -1
	case 1:
		if _, err := io.ReadFull(r, h[8:16]); err != nil {
			return box{}, unexpected(err)
		}
		u := binary.BigEndian.Uint64(h[8:16])
		if u > 1<<62 {
			return box{}, ErrFormat
		}
		sz = int64(u)
		hl = 16
		fallthrough
	default:
		if sz < hl {
			return box{}, ErrFormat
		}
		b.size = sz - hl
	}
	if b.typ == "uuid" {
		var u [16]byte
		if _, err := io.ReadFull(r, u[:]); err != nil {
			return box{}, unexpected(err)
		}
		hl += 16
		if b.size >= 0 {
			b.size -= 16
			if b.size < 0 {
				return box{}, ErrFormat
			}
		}
	}
	b.data = off + hl
	return b, nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// bits is a big-endian reader over a byte slice. Reads past the end
// return zeros and set err.
type bits struct {
	b   []byte
	off int
	err bool
}

func (r *bits) need(n int) bool {
	if n < 0 || r.off+n > len(r.b) {
		r.err = true
		r.off = len(r.b)
		return false
	}
	return true
}

func (r *bits) u8() uint8 {
	if !r.need(1) {
		return 0
	}
	v := r.b[r.off]
	r.off++
	return v
}

func (r *bits) u16() uint16 {
	if !r.need(2) {
		return 0
	}
	v := binary.BigEndian.Uint16(r.b[r.off:])
	r.off += 2
	return v
}

func (r *bits) u24() uint32 {
	if !r.need(3) {
		return 0
	}
	v := uint32(r.b[r.off])<<16 | uint32(r.b[r.off+1])<<8 | uint32(r.b[r.off+2])
	r.off += 3
	return v
}

func (r *bits) u32() uint32 {
	if !r.need(4) {
		return 0
	}
	v := binary.BigEndian.Uint32(r.b[r.off:])
	r.off += 4
	return v
}

func (r *bits) u64() uint64 {
	if !r.need(8) {
		return 0
	}
	v := binary.BigEndian.Uint64(r.b[r.off:])
	r.off += 8
	return v
}

func (r *bits) bytes(n int) []byte {
	if !r.need(n) {
		return nil
	}
	v := r.b[r.off : r.off+n]
	r.off += n
	return v
}

func (r *bits) skip(n int) { r.bytes(n) }

func (r *bits) left() int { return len(r.b) - r.off }

// fullBox reads a FullBox version and flags.
func (r *bits) fullBox() (uint8, uint32) {
	v := r.u32()
	return uint8(v >> 24), v & 0xffffff
}

// child is a box inside a buffer.
type child struct {
	typ  string
	data []byte
}

// children splits a buffer into boxes.
func children(b []byte) ([]child, error) {
	var out []child
	for len(b) > 0 {
		if len(b) < 8 {
			if len(b) == 4 && binary.BigEndian.Uint32(b) == 0 {
				break // QuickTime terminator
			}
			return out, ErrFormat
		}
		sz := int64(binary.BigEndian.Uint32(b))
		typ := string(b[4:8])
		hl := int64(8)
		switch sz {
		case 0:
			sz = int64(len(b))
		case 1:
			if len(b) < 16 {
				return out, ErrFormat
			}
			u := binary.BigEndian.Uint64(b[8:])
			if u > uint64(len(b)) {
				return out, ErrFormat
			}
			sz, hl = int64(u), 16
		}
		if sz < hl || sz > int64(len(b)) {
			return out, ErrFormat
		}
		data := b[hl:sz]
		if typ == "uuid" {
			if len(data) < 16 {
				return out, ErrFormat
			}
			typ = "uuid" + string(data[:16])
			data = data[16:]
		}
		out = append(out, child{typ, data})
		b = b[sz:]
	}
	return out, nil
}

func find(cs []child, typ string) []byte {
	for _, c := range cs {
		if c.typ == typ {
			return c.data
		}
	}
	return nil
}

// writer helpers

type buf struct{ b []byte }

func (w *buf) u8(v uint8)   { w.b = append(w.b, v) }
func (w *buf) u16(v uint16) { w.b = binary.BigEndian.AppendUint16(w.b, v) }
func (w *buf) u24(v uint32) { w.b = append(w.b, byte(v>>16), byte(v>>8), byte(v)) }
func (w *buf) u32(v uint32) { w.b = binary.BigEndian.AppendUint32(w.b, v) }
func (w *buf) u64(v uint64) { w.b = binary.BigEndian.AppendUint64(w.b, v) }
func (w *buf) raw(p []byte) { w.b = append(w.b, p...) }
func (w *buf) str(s string) { w.b = append(w.b, s...) }
func (w *buf) zeros(n int)  { w.b = append(w.b, make([]byte, n)...) }

// box appends a box whose body is written by fn.
func (w *buf) box(typ string, fn func(w *buf)) {
	start := len(w.b)
	w.u32(0)
	w.str(typ)
	fn(w)
	binary.BigEndian.PutUint32(w.b[start:], uint32(len(w.b)-start))
}

// full appends a FullBox.
func (w *buf) full(typ string, version uint8, flags uint32, fn func(w *buf)) {
	w.box(typ, func(w *buf) {
		w.u32(uint32(version)<<24 | flags)
		fn(w)
	})
}

func fourcc(s string) error {
	if len(s) != 4 {
		return fmt.Errorf("mp4: bad box type %q", s)
	}
	return nil
}
