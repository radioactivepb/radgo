package avi

import (
	"encoding/binary"
	"fmt"
	"io"
	"slices"

	"git.radon.win/radon/radgo/radlib/media"
)

// superIndex reads an OpenDML "indx" chunk that lists the "ix" chunks of a
// stream.
func superIndex(b []byte) (out []uint64) {
	le := binary.LittleEndian
	if len(b) < 24 || le.Uint16(b) != 4 || b[3] != 0 {
		return nil
	}
	n := int(min(le.Uint32(b[4:]), 1<<16))
	for p := b[24:]; len(p) >= 16 && len(out) < n; p = p[16:] {
		out = append(out, le.Uint64(p))
	}
	return out
}

// add puts a chunk into its stream's index; units are counted afterwards.
func (rd *Reader) add(s *stream, off int64, size uint32, key bool) error {
	if rd.chunks >= rd.maxChunks {
		return fmt.Errorf("%w: over %d chunks", ErrTooLarge, rd.maxChunks)
	}
	rd.chunks++
	if s.track >= 0 && rd.tracks[s.track].Codec == media.CodecMJPEG {
		key = true // whatever the file says
	}
	s.index = append(s.index, entry{off: off, size: size, key: key})
	return nil
}

// readIndex reads the OpenDML index, or else the old one at the end. A file
// with neither, or with a damaged one, is indexed when it is first needed.
func (rd *Reader) readIndex() error {
	open := false
	// The list of index chunks can name the same one again and again.
	left := int64(rd.maxChunks)*16 + 1<<20
	for _, s := range rd.streams {
		for _, off := range s.super {
			open = true
			if err := rd.standardIndex(off, &left); err != nil {
				return err
			}
		}
	}
	if !open {
		if err := rd.oldIndex(); err != nil {
			return err
		}
	}
	rd.finishIndex()
	return nil
}

// standardIndex reads one "ix" chunk. left is how many bytes of them may still
// be read.
func (rd *Reader) standardIndex(off uint64, left *int64) error {
	if off > uint64(rd.size) || rd.goTo(int64(off)) != nil {
		return nil
	}
	_, size, err := rd.chunk()
	if err != nil || size < 24 {
		return nil
	}
	if *left -= size + 256; *left < 0 {
		return fmt.Errorf("%w: the index", ErrTooLarge)
	}
	b, err := rd.load(size, rd.maxHeader)
	if err != nil {
		return nil
	}
	le := binary.LittleEndian
	if le.Uint16(b) != 2 || b[3] != 1 {
		return nil // a field index, or not one of chunks
	}
	s := rd.streamOf(string(b[8:12]))
	if s == nil {
		return nil
	}
	base := le.Uint64(b[12:])
	n := int(min(le.Uint32(b[4:]), uint32((len(b)-24)/8)))
	for i := range n {
		e := b[24+8*i:]
		at := base + uint64(le.Uint32(e))
		v := le.Uint32(e[4:])
		n := v &^ (1 << 31)
		if at < 8 || at+uint64(n) > uint64(rd.size) {
			continue
		}
		if err := rd.add(s, int64(at), n, v&(1<<31) == 0); err != nil {
			return err
		}
	}
	return nil
}

// oldIndex reads "idx1", which follows the "movi" list.
func (rd *Reader) oldIndex() error {
	if rd.moviEnd < 0 || rd.goTo(rd.moviEnd+rd.moviEnd&1) != nil {
		return nil
	}
	var size int64
	for range 16 {
		id, n, err := rd.chunk()
		if err != nil {
			return nil
		}
		if id == "idx1" {
			size = n
			break
		}
		if id == "RIFF" || rd.goTo(rd.pos+n+n&1) != nil {
			return nil
		}
	}
	if size < 16 {
		return nil
	}
	b, err := rd.load(min(size, rd.size-rd.pos)&^15, int64(rd.maxChunks)*16)
	if err != nil {
		if err == io.ErrUnexpectedEOF || err == io.EOF {
			return nil
		}
		return err
	}
	le := binary.LittleEndian
	// Offsets count from the "movi" word, or in some files from the start
	// of the file: the first entry of a stream tells which.
	base := int64(-1)
	for e := b; len(e) >= 16; e = e[16:] {
		s := rd.streamOf(string(e[:4]))
		if s == nil {
			continue
		}
		off := int64(le.Uint32(e[8:]))
		if base < 0 {
			for _, try := range []int64{rd.movi - 4, 0} {
				var id [4]byte
				if rd.goTo(try+off) == nil && rd.read(id[:]) == nil && string(id[:]) == string(e[:4]) {
					base = try
					break
				}
			}
			if base < 0 {
				return nil // an index that does not fit the file
			}
		}
		n := le.Uint32(e[12:])
		at := base + off + 8
		if at+int64(n) > rd.size {
			continue
		}
		if err := rd.add(s, at, n, le.Uint32(e[4:])&0x10 != 0); err != nil {
			return err
		}
	}
	return nil
}

// finishIndex orders the indexes and counts the units before each chunk.
func (rd *Reader) finishIndex() {
	for _, s := range rd.streams {
		if len(s.index) == 0 {
			continue
		}
		slices.SortStableFunc(s.index, func(a, b entry) int { return int(min(max(a.off-b.off, -1), 1)) })
		units := int64(s.start)
		for i := range s.index {
			s.index[i].units = units
			units += s.unitsOf(s.index[i].size)
		}
		rd.indexed = true
	}
}

// scanIndex makes the index from the chunks, for a file without one.
func (rd *Reader) scanIndex() error {
	for _, s := range rd.streams {
		s.index = nil
	}
	rd.chunks = 0
	if err := rd.goTo(rd.movi); err != nil {
		return err
	}
	for {
		s, _, at, size, err := rd.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		t := rd.tracks[s.track]
		key := t.Kind != media.KindVideo
		if !key && size > 0 {
			// Enough of a picture to see what kind it is.
			head := make([]byte, min(size, 4<<10))
			if err := rd.read(head); err != nil {
				break
			}
			if s.annex != nil {
				_, key = s.annex.Convert(head)
			} else {
				key = keyPicture(t.Codec, head)
			}
		}
		if err := rd.add(s, at, uint32(size), key); err != nil {
			return err
		}
		if rd.goTo(at+size+size&1) != nil {
			break
		}
	}
	rd.finishIndex()
	rd.indexed = true
	return nil
}
