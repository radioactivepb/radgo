// Package xz reads and writes the .xz file format
// (https://tukaani.org/xz/xz-file-format.txt): LZMA2 compression with
// optional BCJ and Delta filters, CRC32, CRC64 or SHA-256 integrity
// checks, multiple blocks and concatenated streams.
//
// The reader keeps an LZMA2 dictionary that grows with a block's output
// up to the size the block header declares, however fast the output is
// read. A block that needs more than DefaultMaxDictSize (128 MiB) is
// refused with an error wrapping ErrDictTooLarge;
// ReaderOptions.MaxDictSize raises or lowers that limit. xz -9 uses
// 64 MiB; only files made with a custom dictionary (xz --lzma2=dict=...)
// need more.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package xz

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"

	"git.radon.win/radon/radgo/radlib/compress/bcj"
	"git.radon.win/radon/radgo/radlib/compress/lzma"
)

// Errors returned by the reader.
var (
	ErrFormat   = errors.New("xz: not an xz stream")
	ErrCorrupt  = errors.New("xz: corrupt stream")
	ErrChecksum = errors.New("xz: checksum mismatch")
)

// DefaultMaxDictSize is the largest LZMA2 dictionary a block may need by
// default: 128 MiB, the default window limit of compress/zstd. xz -9
// uses 64 MiB.
const DefaultMaxDictSize = lzma.DefaultMaxDictSize

// ErrDictTooLarge reports a block that needs a larger dictionary than the
// reader accepts: DefaultMaxDictSize, or ReaderOptions.MaxDictSize when
// set. The block is refused from its header, before anything is
// allocated for the dictionary.
var ErrDictTooLarge = errors.New("xz: dictionary size too large")

// Check is an integrity check type.
type Check byte

// Check types.
const (
	CheckNone   Check = 0x00
	CheckCRC32  Check = 0x01
	CheckCRC64  Check = 0x04
	CheckSHA256 Check = 0x0A
)

var (
	headerMagic = []byte{0xFD, '7', 'z', 'X', 'Z', 0x00}
	footerMagic = []byte{'Y', 'Z'}
	crc64Table  = crc64.MakeTable(crc64.ECMA)
)

const (
	filterDelta = 0x03
	filterLZMA2 = 0x21
)

func checkSize(c Check) int {
	if c == 0 {
		return 0
	}
	return 4 << ((c - 1) / 3)
}

func newCheck(c Check) hash.Hash {
	switch c {
	case CheckCRC32:
		return crc32.NewIEEE()
	case CheckCRC64:
		return crc64.New(crc64Table)
	case CheckSHA256:
		return sha256.New()
	}
	return nil
}

// checkBytes returns the stored form of a check: CRCs little-endian.
func checkBytes(c Check, h hash.Hash) []byte {
	s := h.Sum(nil) // big-endian for CRCs
	if c == CheckCRC32 || c == CheckCRC64 {
		for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
			s[i], s[j] = s[j], s[i]
		}
	}
	return s
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

type record struct{ unpadded, uncompressed int64 }

// Reader decompresses an .xz file: every stream in it, in order.
type Reader struct {
	cr   *countReader
	br   *bufio.Reader
	err  error
	cur  io.Reader // current block's decoder chain
	lz   *lzma.Reader
	sum  hash.Hash
	chk  Check
	recs []record

	blockStart int64 // position of the block header
	hdrSize    int64
	dataStart  int64
	wantComp   int64 // -1 if not in header
	wantUnc    int64
	unc        int64

	// SingleStream makes the reader stop after the first stream, leaving
	// any following data unread in the underlying bufio.Reader.
	SingleStream bool

	oneBlock bool  // decode a single block, then report io.EOF
	maxDict  int64 // ReaderOptions.MaxDictSize, resolved
}

// NewReader reads the stream header from r and returns a reader for the
// decompressed data. A block that needs a dictionary over
// DefaultMaxDictSize makes Read fail with an error wrapping
// ErrDictTooLarge; NewReaderOptions sets another limit.
func NewReader(r io.Reader) (*Reader, error) { return NewReaderOptions(r, nil) }

// NewReaderOptions is NewReader with the limits in opt; a nil opt is the
// zero ReaderOptions. Only MaxDictSize applies to a streaming reader.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	z := &Reader{cr: &countReader{r: r}, maxDict: opt.maxDict()}
	z.br = bufio.NewReaderSize(z.cr, 64<<10)
	if err := z.streamHeader(); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return z, nil
}

func (z *Reader) pos() int64 { return z.cr.n - int64(z.br.Buffered()) }

func (z *Reader) streamHeader() error {
	var h [12]byte
	if _, err := io.ReadFull(z.br, h[:]); err != nil {
		return err
	}
	if !bytes.Equal(h[:6], headerMagic) {
		return ErrFormat
	}
	if crc32.ChecksumIEEE(h[6:8]) != binary.LittleEndian.Uint32(h[8:]) {
		return ErrCorrupt
	}
	if h[6] != 0 || h[7] > 0x0F {
		return fmt.Errorf("xz: unsupported stream flags %#x %#x", h[6], h[7])
	}
	z.chk = Check(h[7])
	z.recs = z.recs[:0]
	return nil
}

// Read implements io.Reader.
func (z *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		// The block reader gives (0, nil) for an empty buffer, and the
		// loop below would ask again for ever (#434).
		return 0, z.err
	}
	for {
		if z.err != nil {
			return 0, z.err
		}
		if z.cur == nil {
			z.err = z.next()
			continue
		}
		n, err := z.cur.Read(p)
		if n > 0 {
			z.unc += int64(n)
			if z.sum != nil {
				z.sum.Write(p[:n])
			}
			if z.wantUnc >= 0 && z.unc > z.wantUnc {
				z.err = ErrCorrupt
				return 0, z.err
			}
		}
		if err == io.EOF {
			if e := z.endBlock(); e != nil {
				z.err = e
				return n, nil
			}
			z.cur = nil
			if z.oneBlock {
				z.err = io.EOF
			}
		} else if err != nil {
			if err == lzma.ErrCorrupt || err == lzma.ErrProps {
				err = ErrCorrupt
			}
			z.err = err
		}
		if n > 0 {
			return n, nil
		}
	}
}

// next starts the next block, or reads the index, footer and following
// streams.
func (z *Reader) next() error {
	b, err := z.br.Peek(1)
	if err != nil {
		return unexpected(err)
	}
	if b[0] == 0 {
		if err := z.index(); err != nil {
			return err
		}
		if z.SingleStream {
			return io.EOF
		}
		return z.nextStream()
	}
	return z.blockHeader()
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func readVLI(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < len(b) && i < 9; i++ {
		v |= uint64(b[i]&0x7F) << (7 * i)
		if b[i]&0x80 == 0 {
			if b[i] == 0 && i > 0 {
				return 0, 0, ErrCorrupt
			}
			return v, i + 1, nil
		}
	}
	return 0, 0, ErrCorrupt
}

func (z *Reader) blockHeader() error {
	z.blockStart = z.pos()
	sz, _ := z.br.Peek(1)
	size := (int(sz[0]) + 1) * 4
	h := make([]byte, size)
	if _, err := io.ReadFull(z.br, h); err != nil {
		return unexpected(err)
	}
	if crc32.ChecksumIEEE(h[:size-4]) != binary.LittleEndian.Uint32(h[size-4:]) {
		return ErrCorrupt
	}
	flags := h[1]
	if flags&0x3C != 0 {
		return fmt.Errorf("xz: unsupported block flags %#x", flags)
	}
	nf := int(flags&3) + 1
	p := h[2 : size-4]
	z.wantComp, z.wantUnc = -1, -1
	if flags&0x40 != 0 {
		v, n, err := readVLI(p)
		if err != nil || v == 0 || v > 1<<62 {
			return ErrCorrupt
		}
		z.wantComp = int64(v)
		p = p[n:]
	}
	if flags&0x80 != 0 {
		v, n, err := readVLI(p)
		if err != nil || v > 1<<62 {
			return ErrCorrupt
		}
		z.wantUnc = int64(v)
		p = p[n:]
	}
	type filt struct {
		id    uint64
		props []byte
	}
	fs := make([]filt, nf)
	for i := range fs {
		id, n, err := readVLI(p)
		if err != nil {
			return ErrCorrupt
		}
		p = p[n:]
		ps, n, err := readVLI(p)
		if err != nil || ps > uint64(len(p)-n) {
			return ErrCorrupt
		}
		p = p[n:]
		fs[i] = filt{id, p[:ps]}
		p = p[ps:]
	}
	for _, c := range p {
		if c != 0 {
			return ErrCorrupt
		}
	}
	last := fs[nf-1]
	if last.id != filterLZMA2 || len(last.props) != 1 {
		return fmt.Errorf("xz: unsupported filter chain (last filter %#x)", last.id)
	}
	dict, err := lzma.DictSize2(last.props[0])
	if err != nil {
		return ErrCorrupt
	}
	// A block cannot use more history than it has output, so a block
	// that states a smaller size needs only that much.
	need := int64(dict)
	if z.wantUnc >= 0 && z.wantUnc < need {
		need = z.wantUnc
	}
	if need > z.maxDict {
		return fmt.Errorf("%w: a block needs %d bytes, more than MaxDictSize (%d)", ErrDictTooLarge, need, z.maxDict)
	}
	z.lz, err = lzma.NewReader2Options(z.br, uint32(need), &lzma.ReaderOptions{MaxDictSize: -1})
	if err != nil {
		return err
	}
	var r io.Reader = z.lz
	for i := nf - 2; i >= 0; i-- {
		f := fs[i]
		switch {
		case f.id == filterDelta:
			if len(f.props) != 1 {
				return ErrCorrupt
			}
			r, _ = bcj.NewDeltaReader(r, int(f.props[0])+1)
		case f.id >= 0x04 && f.id <= 0x0B:
			var start uint32
			switch len(f.props) {
			case 0:
			case 4:
				start = binary.LittleEndian.Uint32(f.props)
			default:
				return ErrCorrupt
			}
			br, err := bcj.NewReader(r, bcj.Kind(f.id), start)
			if err != nil {
				return err
			}
			r = br
		default:
			return fmt.Errorf("xz: unsupported filter %#x", f.id)
		}
	}
	z.cur = r
	z.hdrSize = int64(size)
	z.dataStart = z.pos()
	z.unc = 0
	z.sum = newCheck(z.chk)
	return nil
}

func (z *Reader) endBlock() error {
	comp := z.pos() - z.dataStart
	if z.wantComp >= 0 && comp != z.wantComp || z.wantUnc >= 0 && z.unc != z.wantUnc {
		return ErrCorrupt
	}
	pad := int((4 - comp%4) % 4)
	cs := checkSize(z.chk)
	b := make([]byte, pad+cs)
	if _, err := io.ReadFull(z.br, b); err != nil {
		return unexpected(err)
	}
	for _, c := range b[:pad] {
		if c != 0 {
			return ErrCorrupt
		}
	}
	if z.sum != nil && !bytes.Equal(checkBytes(z.chk, z.sum), b[pad:]) {
		return ErrChecksum
	}
	z.recs = append(z.recs, record{z.hdrSize + comp + int64(cs), z.unc})
	return nil
}

// index verifies the index and the stream footer.
func (z *Reader) index() error {
	start := z.pos()
	crc := crc32.NewIEEE()
	tr := io.TeeReader(z.br, crc)
	readV := func() (uint64, error) {
		var buf [9]byte
		for i := 0; i < 9; i++ {
			if _, err := io.ReadFull(tr, buf[i:i+1]); err != nil {
				return 0, unexpected(err)
			}
			if buf[i]&0x80 == 0 {
				v, _, err := readVLI(buf[:i+1])
				return v, err
			}
		}
		return 0, ErrCorrupt
	}
	if _, err := readV(); err != nil { // the 0x00 indicator
		return err
	}
	n, err := readV()
	if err != nil {
		return err
	}
	if n != uint64(len(z.recs)) {
		return ErrCorrupt
	}
	for _, rec := range z.recs {
		u, err := readV()
		if err != nil {
			return err
		}
		c, err := readV()
		if err != nil {
			return err
		}
		if int64(u) != rec.unpadded || int64(c) != rec.uncompressed {
			return ErrCorrupt
		}
	}
	size := z.pos() - start
	pad := int((4 - size%4) % 4)
	var b [4]byte
	if _, err := io.ReadFull(tr, b[:pad]); err != nil {
		return unexpected(err)
	}
	for _, c := range b[:pad] {
		if c != 0 {
			return ErrCorrupt
		}
	}
	size += int64(pad)
	sum := crc.Sum32()
	var f [16]byte
	if _, err := io.ReadFull(z.br, f[:]); err != nil {
		return unexpected(err)
	}
	if binary.LittleEndian.Uint32(f[:]) != sum {
		return ErrCorrupt
	}
	if crc32.ChecksumIEEE(f[8:14]) != binary.LittleEndian.Uint32(f[4:]) {
		return ErrCorrupt
	}
	if int64(binary.LittleEndian.Uint32(f[8:])+1)*4 != size+4 { // the index includes its CRC32
		return ErrCorrupt
	}
	if f[12] != 0 || Check(f[13]) != z.chk || !bytes.Equal(f[14:16], footerMagic) {
		return ErrCorrupt
	}
	return nil
}

// nextStream skips stream padding and starts the next stream, or returns
// io.EOF at the end of input.
func (z *Reader) nextStream() error {
	pad := 0
	for {
		b, err := z.br.Peek(1)
		if err == io.EOF {
			if pad%4 != 0 {
				return ErrCorrupt
			}
			return io.EOF
		}
		if err != nil {
			return err
		}
		if b[0] != 0 {
			break
		}
		z.br.Discard(1)
		pad++
	}
	if pad%4 != 0 {
		return ErrCorrupt
	}
	if err := z.streamHeader(); err != nil {
		return unexpected(err)
	}
	return nil
}

// Decode decompresses a complete .xz file held in memory.
func Decode(src []byte) ([]byte, error) {
	z, err := NewReader(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}
