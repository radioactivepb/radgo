package flac

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	maxBlocks = 1 << 16 // metadata blocks
	maxPoints = 1 << 16 // seek points that are kept
)

// streamInfo is the STREAMINFO block and the channel mask.
type streamInfo struct {
	minBlock, maxBlock int
	rate               int
	channels, bits     int
	total              int64 // samples per channel, 0 when unknown
	md5                [16]byte
	mask               uint32
	hasMask            bool
}

// seekPoint is an entry of the SEEKTABLE.
type seekPoint struct {
	sample int64
	offset int64 // from the first frame
}

// meta reads what comes before the first frame.
type meta struct {
	r   io.Reader
	rs  io.ReadSeeker // nil when r cannot seek
	pos int64
	end int64 // size of rs
}

func (m *meta) full(b []byte) error {
	n, err := io.ReadFull(m.r, b)
	m.pos += int64(n)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("%w: it ends in the header", ErrFormat)
	}
	if err != nil {
		return fmt.Errorf("flac: %w", err)
	}
	return nil
}

func (m *meta) skip(n int64) error {
	if n == 0 {
		return nil
	}
	var err error
	if m.rs != nil {
		if n > m.end-m.pos {
			err = io.EOF
		} else {
			_, err = m.rs.Seek(n, io.SeekCurrent)
		}
	} else {
		_, err = io.CopyN(io.Discard, m.r, n)
	}
	if err == io.EOF {
		return fmt.Errorf("%w: it ends in the header", ErrFormat)
	}
	if err != nil {
		return fmt.Errorf("flac: %w", err)
	}
	m.pos += n
	return nil
}

// start skips ID3v2 tags and reads the magic of the file, "fLaC" or
// "OggS".
func (m *meta) start() (string, error) {
	for range 16 {
		var b [10]byte
		if err := m.full(b[:4]); err != nil {
			return "", err
		}
		if magic := string(b[:4]); magic == "fLaC" || magic == "OggS" {
			return magic, nil
		}
		if string(b[:3]) != "ID3" {
			return "", ErrFormat
		}
		if err := m.full(b[4:]); err != nil {
			return "", err
		}
		size := int64(b[6]&127)<<21 | int64(b[7]&127)<<14 | int64(b[8]&127)<<7 | int64(b[9]&127)
		if b[5]&0x10 != 0 {
			size += 10 // footer
		}
		if err := m.skip(size); err != nil {
			return "", err
		}
	}
	return "", ErrFormat
}

// blocks reads the metadata blocks after the magic. short allows them to
// end without a block marked as the last.
func (m *meta) blocks(d *Reader, short bool) error {
	for i := range maxBlocks {
		var b [34]byte
		if err := m.full(b[:4]); err != nil {
			if short && i > 0 {
				return nil
			}
			return err
		}
		last, kind := b[0]&0x80 != 0, b[0]&0x7f
		size := int64(binary.BigEndian.Uint32(b[:]) & 0xffffff)
		if i == 0 && (kind != 0 || size < 34) {
			return fmt.Errorf("%w: no STREAMINFO", ErrFormat)
		}
		body := &io.LimitedReader{R: m.r, N: size}
		switch {
		case i == 0:
			if err := m.full(b[:]); err != nil {
				return err
			}
			body.N -= 34
			if err := d.info.parse(b[:]); err != nil {
				return err
			}
		case kind == 3:
			d.table = readTable(bufio.NewReader(body))
		case kind == 4:
			if mask, ok := readMask(bufio.NewReader(body)); ok {
				d.info.mask, d.info.hasMask = mask, true
			}
		}
		// The readers above may stop early. An error of the input comes
		// up again when the rest is skipped or the next block is read.
		if i > 0 {
			m.pos += size - body.N
		}
		if err := m.skip(body.N); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
	return fmt.Errorf("%w: more than %d metadata blocks", ErrTooLarge, maxBlocks)
}

func (s *streamInfo) parse(b []byte) error {
	be := binary.BigEndian
	s.minBlock, s.maxBlock = int(be.Uint16(b)), int(be.Uint16(b[2:]))
	v := be.Uint64(b[10:])
	s.rate = int(v >> 44)
	s.channels = int(v>>41&7) + 1
	s.bits = int(v>>36&31) + 1
	s.total = int64(v & (1<<36 - 1))
	s.md5 = [16]byte(b[18:])
	if s.rate == 0 {
		return fmt.Errorf("%w: no sample rate", ErrFormat)
	}
	if s.bits < 4 {
		return fmt.Errorf("%w: %d bits per sample", ErrFormat, s.bits)
	}
	return nil
}

// readTable reads a SEEKTABLE without its placeholders.
func readTable(r io.Reader) []seekPoint {
	var t []seekPoint
	var b [18]byte
	for len(t) < maxPoints {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			break
		}
		p := seekPoint{int64(binary.BigEndian.Uint64(b[:])), int64(binary.BigEndian.Uint64(b[8:]))}
		if p.sample >= 0 && p.offset >= 0 { // a placeholder is all ones
			t = append(t, p)
		}
	}
	return t
}

// readMask finds WAVEFORMATEXTENSIBLE_CHANNEL_MASK (RFC 9639 section
// 8.6.2) in a block of Vorbis comments. The comments are not kept, since
// pictures in them can be large.
func readMask(r *bufio.Reader) (mask uint32, ok bool) {
	var b [4]byte
	var err error // the first one; everything stops there
	size := func() int64 {
		if err == nil {
			_, err = io.ReadFull(r, b[:])
		}
		return int64(binary.LittleEndian.Uint32(b[:]))
	}
	skip := func(n int64) {
		if err == nil {
			_, err = io.CopyN(io.Discard, r, n)
		}
	}
	skip(size()) // the vendor string
	for left := size(); left > 0 && err == nil; left-- {
		n := size()
		if n > 64 {
			skip(n)
			continue
		}
		var c [64]byte
		if err == nil {
			_, err = io.ReadFull(r, c[:n])
		}
		if err != nil {
			break
		}
		key, value, _ := strings.Cut(string(bytes.TrimSpace(c[:n])), "=")
		if strings.EqualFold(key, "WAVEFORMATEXTENSIBLE_CHANNEL_MASK") {
			v, err := strconv.ParseUint(value, 0, 32)
			return uint32(v), err == nil
		}
	}
	return 0, false
}
