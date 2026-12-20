package sqlite

import (
	"encoding/binary"
	"io"
)

// walIndex maps pages to the frames of a write-ahead log whose frames are
// committed and checksum-valid.
type walIndex struct {
	r        io.ReaderAt
	pageSize int
	dbPages  int // database size in pages after the last commit
	commit   map[uint32]int64
}

func (w *walIndex) frame(n uint32) (int64, bool) {
	if w == nil {
		return 0, false
	}
	off, ok := w.commit[n]
	return off, ok
}

func walChecksum(order binary.ByteOrder, b []byte, s0, s1 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(b); i += 8 {
		s0 += order.Uint32(b[i:]) + s1
		s1 += order.Uint32(b[i+4:]) + s0
	}
	return s0, s1
}

// readWAL indexes the log: frames count up to the last valid commit frame.
// A log with a bad header is treated as empty, as SQLite does.
func readWAL(r io.ReaderAt, size int64) (*walIndex, error) {
	w := &walIndex{r: r, commit: map[uint32]int64{}}
	if size < 32 {
		return w, nil
	}
	var h [32]byte
	if _, err := r.ReadAt(h[:], 0); err != nil && err != io.EOF {
		return nil, err
	}
	magic := binary.BigEndian.Uint32(h[0:])
	var order binary.ByteOrder = binary.LittleEndian
	switch magic {
	case 0x377f0682:
	case 0x377f0683:
		order = binary.BigEndian
	default:
		return w, nil
	}
	if binary.BigEndian.Uint32(h[4:]) != 3007000 {
		return w, nil
	}
	ps := int(binary.BigEndian.Uint32(h[8:]))
	if ps < 512 || ps > 65536 || ps&(ps-1) != 0 {
		return w, nil
	}
	s0, s1 := walChecksum(order, h[:24], 0, 0)
	if s0 != binary.BigEndian.Uint32(h[24:]) || s1 != binary.BigEndian.Uint32(h[28:]) {
		return w, nil
	}
	w.pageSize = ps
	salt := h[16:24]
	frame := make([]byte, 24+ps)
	pending := map[uint32]int64{}
	for off := int64(32); off+int64(len(frame)) <= size; off += int64(len(frame)) {
		if _, err := r.ReadAt(frame, off); err != nil && err != io.EOF {
			return nil, err
		}
		if string(frame[8:16]) != string(salt) {
			break
		}
		c0, c1 := walChecksum(order, frame[:8], s0, s1)
		c0, c1 = walChecksum(order, frame[24:], c0, c1)
		if c0 != binary.BigEndian.Uint32(frame[16:]) || c1 != binary.BigEndian.Uint32(frame[20:]) {
			break
		}
		s0, s1 = c0, c1
		pg := binary.BigEndian.Uint32(frame[0:])
		if pg == 0 {
			break
		}
		pending[pg] = off + 24
		if n := binary.BigEndian.Uint32(frame[4:]); n != 0 {
			for k, v := range pending {
				w.commit[k] = v
			}
			pending = map[uint32]int64{}
			w.dbPages = int(n)
		}
	}
	return w, nil
}
