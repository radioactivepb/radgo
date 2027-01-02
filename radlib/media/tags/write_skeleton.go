package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// An Ogg Skeleton stream (Skeleton 3.0 and 4.0) describes the other
// streams of a file. It can say where data is: version 4.0 gives the
// length of the file and where the first data page is, and an index of
// pages to seek to. When the header pages of a stream change size, these
// are corrected, as are the header counts. The edits keep every Skeleton
// page at its size.

// maxSkeletonBytes bounds the page data read in search of the Skeleton
// headers.
const maxSkeletonBytes = 16 << 20

// skeletonChange is what a rewrite of the header pages changes.
type skeletonChange struct {
	start, end int64  // the replaced pages
	shift      int64  // by how much what follows them moves
	serial     uint32 // the stream they are of
	old, count int    // its header packets before and after
}

type skeletonPage struct {
	pg    ogg.Page // with its own copy of Segments and Data
	dirty bool
}

// skeletonPart is a piece of a packet on a page.
type skeletonPart struct {
	page *skeletonPage
	b    []byte // of the page's Data
}

// skeleton returns the edits of the Skeleton headers for c: none when
// the file has no Skeleton stream.
func (w *writer) skeleton(c skeletonChange) ([]edit, error) {
	if c.shift == 0 && c.count == c.old {
		return nil, nil
	}
	pr := ogg.NewPageReader(io.NewSectionReader(w.r, 0, w.size))
	var (
		serial    uint32
		found     bool
		segment   int64 // where the Skeleton's offsets count from
		pages     []*skeletonPage
		parts     []skeletonPart // of the packet being collected
		bos       = true         // in the BOS pages
		read      int64
		edits     []edit
		lastDirty int
	)
	flush := func() error {
		for ; lastDirty < len(pages); lastDirty++ {
			p := pages[lastDirty]
			if !p.dirty {
				continue
			}
			var buf bytes.Buffer
			if err := ogg.NewPageWriter(&buf).WritePage(&p.pg); err != nil {
				return err
			}
			n := int64(27 + len(p.pg.Segments) + len(p.pg.Data))
			if p.pg.Pos < c.end && p.pg.Pos+n > c.start {
				return fmt.Errorf("%w: Ogg Skeleton page among the comment pages", ErrWriteUnsupported)
			}
			edits = append(edits, edit{off: p.pg.Pos, n: n, data: buf.Bytes()})
		}
		return nil
	}
	for n := 0; n < maxOggHeaderPages && read <= maxSkeletonBytes; n++ {
		pg, err := pr.ReadPage()
		if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		read += int64(len(pg.Data))
		if n == 0 {
			segment = pg.Pos
		}
		if pg.Flags&ogg.FlagBOS == 0 {
			if !found {
				return nil, nil // past the BOS pages: no Skeleton
			}
			bos = false
		} else if !bos {
			break // the next link of a chain
		} else if !found && pg.Serial != c.serial && bytes.HasPrefix(pg.Data, []byte("fishead\x00")) {
			found, serial = true, pg.Serial
		}
		if !found || pg.Serial != serial {
			if !bos && pg.Granule > 0 {
				break // data pages: the headers are over
			}
			continue
		}
		p := &skeletonPage{pg: *pg}
		p.pg.Segments = slices.Clone(pg.Segments)
		p.pg.Data = slices.Clone(pg.Data)
		pages = append(pages, p)
		if pg.Flags&ogg.FlagContinued == 0 {
			parts = parts[:0]
		} else if len(parts) == 0 {
			continue // the end of a packet whose start is lost
		}
		frags, complete := p.pg.Packets()
		for i, f := range frags {
			parts = append(parts, skeletonPart{p, f})
			if i == len(frags)-1 && !complete {
				break
			}
			skeletonPacket(parts, segment, c)
			parts = parts[:0]
		}
		if pg.Flags&ogg.FlagEOS != 0 {
			break
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return edits, nil
}

// skeletonPacket corrects one packet, spread over parts, and marks the
// pages it changes.
func skeletonPacket(parts []skeletonPart, segment int64, c skeletonChange) {
	var b []byte
	for _, p := range parts {
		b = append(b, p.b...)
	}
	old := slices.Clone(b)
	switch {
	case bytes.HasPrefix(b, []byte("fishead\x00")):
		// Version 4.0: the segment's length and the offset of its
		// first data page, 0 when unknown.
		if len(b) >= 80 && binary.LittleEndian.Uint16(b[8:]) >= 4 {
			for _, at := range []int{64, 72} {
				v := binary.LittleEndian.Uint64(b[at:])
				if v != 0 && v < 1<<62 && segment+int64(v) >= c.end {
					binary.LittleEndian.PutUint64(b[at:], uint64(int64(v)+c.shift))
				}
			}
		}
	case bytes.HasPrefix(b, []byte("fisbone\x00")):
		if len(b) >= 20 && binary.LittleEndian.Uint32(b[12:]) == c.serial &&
			binary.LittleEndian.Uint32(b[16:]) == uint32(c.old) {
			binary.LittleEndian.PutUint32(b[16:], uint32(c.count))
		}
	case bytes.HasPrefix(b, []byte("index\x00")):
		skeletonIndex(b, segment, c)
	}
	if bytes.Equal(old, b) {
		return
	}
	for _, p := range parts {
		n := len(p.b)
		if !bytes.Equal(p.b, b[:n]) {
			copy(p.b, b[:n])
			p.page.dirty = true
		}
		b = b[n:]
	}
}

// skeletonIndex moves the key points of an index packet: pairs of
// numbers, each the difference from the pair before, of a page's offset
// and of a time. Only the first offset behind the replaced pages changes,
// as the rest count from it. The packet keeps its length: a number that
// needs one byte more takes it from the packet's unused end, and where
// there is none the last key point goes, which leaves a sparser index.
func skeletonIndex(b []byte, segment int64, c skeletonChange) {
	const head = 42
	if len(b) < head {
		return
	}
	count := binary.LittleEndian.Uint64(b[10:])
	if count > uint64(len(b)-head)/2 {
		return // not a readable index
	}
	// ends[i] is where key point i ends.
	ends := make([]int, 0, count)
	p, offset := head, segment
	first, firstAt, firstLen, firstDelta := -1, 0, 0, int64(0)
	for i := range int(count) {
		d, n := skeletonNumber(b[p:])
		_, m := skeletonNumber(b[p+n:])
		if n == 0 || m == 0 || d > int64(len(b))<<32 || offset > 1<<62 {
			return
		}
		offset += d
		if first < 0 && offset >= c.end {
			first, firstAt, firstLen, firstDelta = i, p, n, d
		}
		p += n + m
		ends = append(ends, p)
	}
	if first < 0 || firstDelta+c.shift < 0 {
		return
	}
	enc := skeletonAppendNumber(nil, firstDelta+c.shift)
	kept := int(count)
	for kept > first && ends[kept-1]+len(enc)-firstLen > len(b) {
		kept--
	}
	out := append([]byte(nil), b[:firstAt]...)
	if kept > first {
		out = append(out, enc...)
		out = append(out, b[firstAt+firstLen:ends[kept-1]]...)
	}
	binary.LittleEndian.PutUint64(out[10:], uint64(kept))
	if n := copy(b, out); n < p {
		clear(b[n:p])
	}
}

// skeletonNumber reads a variable byte number: 7 bits a byte, the lowest
// first, the last byte marked by its high bit. It returns the number and
// its length, 0 when b holds none.
func skeletonNumber(b []byte) (int64, int) {
	var v int64
	for i := 0; i < len(b) && i < 9; i++ {
		v |= int64(b[i]&0x7F) << (7 * i)
		if b[i]&0x80 != 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// skeletonAppendNumber appends v, which is not negative, as
// skeletonNumber reads it.
func skeletonAppendNumber(b []byte, v int64) []byte {
	for ; v >= 0x80; v >>= 7 {
		b = append(b, byte(v&0x7F))
	}
	return append(b, byte(v)|0x80)
}
