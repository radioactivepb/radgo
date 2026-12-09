// Package sevenzip reads and writes 7z archives.
//
// The reader handles solid and non-solid archives, encryption (AES-256,
// including encrypted headers), the LZMA, LZMA2, PPMd, Deflate, Deflate64,
// BZip2 and Copy methods and the BCJ, BCJ2, ARM, ARM64, RISC-V and other
// branch filters and Delta.
//
// The writer makes solid or non-solid archives with LZMA2 (the default),
// LZMA, PPMd, BZip2, Deflate or Copy, an optional branch-converter or
// Delta filter, optional AES-256 encryption of contents and header, and an
// LZMA-compressed header, laid out the way 7-Zip lays them out.
//
// # Limits
//
// A 7z header can declare millions of entries, or be packed so that a
// few kilobytes unpack to a gigabyte, and the reader must hold it all
// before the first entry can be read. NewReader and OpenReader therefore
// refuse headers that declare more than DefaultMaxFiles entries or
// unpack to more than DefaultMaxHeaderSize bytes, with an error wrapping
// ErrTooLarge. For untrusted archives, use NewReaderOptions or
// OpenReaderOptions with the limits the application needs; for very large
// trusted archives, raise them.
package sevenzip

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"time"
	"unicode/utf16"
)

// Errors.
var (
	ErrFormat   = errors.New("sevenzip: not a valid 7z archive")
	ErrChecksum = errors.New("sevenzip: checksum mismatch")
	ErrPassword = errors.New("sevenzip: wrong password or corrupt data")
	ErrNeedPass = errors.New("sevenzip: archive is encrypted; a password is needed")
	// ErrTooLarge is wrapped by the error NewReader returns when the
	// header declares more entries than ReaderOptions.MaxFiles or is
	// larger than ReaderOptions.MaxHeaderSize.
	ErrTooLarge = errors.New("sevenzip: archive header exceeds a limit")
)

var signature = []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C}

const (
	idEnd               = 0x00
	idHeader            = 0x01
	idArchiveProperties = 0x02
	idAdditionalStreams = 0x03
	idMainStreamsInfo   = 0x04
	idFilesInfo         = 0x05
	idPackInfo          = 0x06
	idUnpackInfo        = 0x07
	idSubStreamsInfo    = 0x08
	idSize              = 0x09
	idCRC               = 0x0A
	idFolder            = 0x0B
	idCodersUnpackSize  = 0x0C
	idNumUnpackStream   = 0x0D
	idEmptyStream       = 0x0E
	idEmptyFile         = 0x0F
	idAnti              = 0x10
	idName              = 0x11
	idCTime             = 0x12
	idATime             = 0x13
	idMTime             = 0x14
	idWinAttributes     = 0x15
	idEncodedHeader     = 0x17
	idDummy             = 0x19
)

// buf is a header parser over a byte slice; errors are sticky.
type buf struct {
	b   []byte
	err error
	max int // most elements any count may give (ReaderOptions.MaxFiles)
}

func (p *buf) fail() {
	if p.err == nil {
		p.err = ErrFormat
	}
}

func (p *buf) byte() byte {
	if len(p.b) == 0 {
		p.fail()
		return 0
	}
	c := p.b[0]
	p.b = p.b[1:]
	return c
}

func (p *buf) bytes(n uint64) []byte {
	if n > uint64(len(p.b)) {
		p.fail()
		p.b = nil
		return nil
	}
	r := p.b[:n]
	p.b = p.b[n:]
	return r
}

func (p *buf) number() uint64 {
	first := p.byte()
	mask := byte(0x80)
	var v uint64
	for i := 0; i < 8; i++ {
		if first&mask == 0 {
			return v | uint64(first&(mask-1))<<(8*i)
		}
		v |= uint64(p.byte()) << (8 * i)
		mask >>= 1
	}
	return v
}

// count reads a number used as an element count, bounded by the bytes
// left (every element takes at least min bytes, or one bit if min is 0).
func (p *buf) count(min int) int {
	n := p.number()
	limit := uint64(len(p.b))
	if min > 0 {
		limit /= uint64(min)
	} else {
		limit *= 8
	}
	if n > limit || n > 1<<28 {
		p.fail()
		return 0
	}
	if int(n) > p.max {
		p.tooMany(int(n))
		return 0
	}
	return int(n)
}

// tooMany fails the parse with ErrTooLarge for a count of n elements.
func (p *buf) tooMany(n int) {
	if p.err == nil {
		p.err = fmt.Errorf("%w: %d entries, more than MaxFiles (%d)", ErrTooLarge, n, p.max)
	}
}

func (p *buf) uint32() uint32 {
	b := p.bytes(4)
	if b == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(b)
}

func (p *buf) uint64() uint64 {
	b := p.bytes(8)
	if b == nil {
		return 0
	}
	return binary.LittleEndian.Uint64(b)
}

func (p *buf) bits(n int) []bool {
	v := make([]bool, n)
	var cur byte
	for i := 0; i < n; i++ {
		if i%8 == 0 {
			cur = p.byte()
		}
		v[i] = cur&(0x80>>(i%8)) != 0
	}
	return v
}

// definedBits reads the "all defined" byte and, if zero, a bit vector.
func (p *buf) definedBits(n int) []bool {
	if p.byte() != 0 {
		v := make([]bool, n)
		for i := range v {
			v[i] = true
		}
		return v
	}
	return p.bits(n)
}

type digests struct {
	defined []bool
	crc     []uint32
}

func (p *buf) digests(n int) digests {
	d := digests{defined: p.definedBits(n), crc: make([]uint32, n)}
	for i := 0; i < n && p.err == nil; i++ {
		if d.defined[i] {
			d.crc[i] = p.uint32()
		}
	}
	return d
}

type coder struct {
	id       []byte
	numIn    int
	numOut   int
	props    []byte
	firstIn  int // index of the coder's first in stream within the folder
	firstOut int
}

type bindPair struct{ in, out int }

type folder struct {
	coders      []coder
	binds       []bindPair
	packed      []int    // folder in-stream index of each packed stream
	unpackSizes []uint64 // per out stream
	crc         uint32
	hasCRC      bool
	firstPack   int // index into streams.packSizes
	numIn       int
	numOut      int
}

// mainOut returns the out stream not consumed by a bind pair.
func (f *folder) mainOut() int {
	for o := 0; o < f.numOut; o++ {
		bound := false
		for _, b := range f.binds {
			if b.out == o {
				bound = true
				break
			}
		}
		if !bound {
			return o
		}
	}
	return -1
}

func (f *folder) unpackSize() uint64 {
	if o := f.mainOut(); o >= 0 && o < len(f.unpackSizes) {
		return f.unpackSizes[o]
	}
	return 0
}

type streams struct {
	packPos   uint64
	packSizes []uint64
	folders   []folder
	// Substreams, flattened across folders.
	subSizes  []uint64
	subCRC    []uint32
	subHasCRC []bool
	numSub    []int // per folder
}

func (p *buf) packInfo(s *streams) {
	s.packPos = p.number()
	n := p.count(1)
	s.packSizes = make([]uint64, n)
	for {
		id := p.byte()
		if p.err != nil || id == idEnd {
			return
		}
		switch id {
		case idSize:
			for i := range s.packSizes {
				s.packSizes[i] = p.number()
			}
		case idCRC:
			p.digests(n)
		default:
			p.skipProperty()
		}
	}
}

func (p *buf) skipProperty() {
	p.bytes(p.number())
}

func (p *buf) folder() folder {
	var f folder
	nc := p.count(1)
	if nc == 0 || nc > 64 {
		p.fail()
		return f
	}
	f.coders = make([]coder, nc)
	for i := range f.coders {
		flag := p.byte()
		c := &f.coders[i]
		c.id = p.bytes(uint64(flag & 0x0F))
		c.numIn, c.numOut = 1, 1
		if flag&0x10 != 0 {
			c.numIn, c.numOut = p.count(0), p.count(0)
			if c.numIn > 32 || c.numOut > 32 || c.numOut == 0 {
				p.fail()
			}
		}
		if flag&0x20 != 0 {
			c.props = p.bytes(p.number())
		}
		if flag&0x80 != 0 {
			p.fail() // alternative methods: never used
		}
		c.firstIn, c.firstOut = f.numIn, f.numOut
		f.numIn += c.numIn
		f.numOut += c.numOut
	}
	if p.err != nil || f.numOut == 0 {
		p.fail()
		return f
	}
	f.binds = make([]bindPair, f.numOut-1)
	for i := range f.binds {
		f.binds[i] = bindPair{int(p.number()), int(p.number())}
		if f.binds[i].in >= f.numIn || f.binds[i].out >= f.numOut {
			p.fail()
		}
	}
	np := f.numIn - len(f.binds)
	if np < 1 {
		p.fail()
		return f
	}
	if np == 1 {
		for i := 0; i < f.numIn; i++ {
			bound := false
			for _, b := range f.binds {
				if b.in == i {
					bound = true
				}
			}
			if !bound {
				f.packed = []int{i}
				break
			}
		}
		if f.packed == nil {
			p.fail()
		}
	} else {
		f.packed = make([]int, np)
		for i := range f.packed {
			f.packed[i] = int(p.number())
			if f.packed[i] >= f.numIn {
				p.fail()
			}
		}
	}
	return f
}

func (p *buf) unpackInfo(s *streams) {
	if p.byte() != idFolder {
		p.fail()
		return
	}
	n := p.count(1)
	if p.byte() != 0 { // external
		p.fail()
		return
	}
	s.folders = make([]folder, n)
	pack := 0
	for i := range s.folders {
		s.folders[i] = p.folder()
		s.folders[i].firstPack = pack
		pack += len(s.folders[i].packed)
		if p.err != nil {
			return
		}
	}
	if p.byte() != idCodersUnpackSize {
		p.fail()
		return
	}
	for i := range s.folders {
		f := &s.folders[i]
		f.unpackSizes = make([]uint64, f.numOut)
		for j := range f.unpackSizes {
			f.unpackSizes[j] = p.number()
		}
	}
	for {
		id := p.byte()
		if p.err != nil || id == idEnd {
			return
		}
		if id == idCRC {
			d := p.digests(n)
			for i := range s.folders {
				s.folders[i].hasCRC, s.folders[i].crc = d.defined[i], d.crc[i]
			}
			continue
		}
		p.skipProperty()
	}
}

func (p *buf) subStreamsInfo(s *streams) {
	s.numSub = make([]int, len(s.folders))
	for i := range s.numSub {
		s.numSub[i] = 1
	}
	id := p.byte()
	if id == idNumUnpackStream {
		for i := range s.numSub {
			s.numSub[i] = p.count(0)
		}
		id = p.byte()
	}
	total := 0
	for _, n := range s.numSub {
		total += n // each n <= p.max, so checking every step cannot overflow
		if total > p.max {
			p.tooMany(total)
			return
		}
	}
	hasSizes := id == idSize
	// Every substream but the last of each folder needs a size byte.
	if total > len(p.b)+len(s.folders) {
		p.fail()
		return
	}
	s.subSizes = make([]uint64, 0, total)
	for i, f := range s.folders {
		n := s.numSub[i]
		if n == 0 {
			continue
		}
		if n > 1 && !hasSizes {
			p.fail()
			return
		}
		var sum uint64
		for j := 0; j < n-1 && hasSizes; j++ {
			v := p.number()
			s.subSizes = append(s.subSizes, v)
			sum += v
		}
		if sum > f.unpackSize() {
			p.fail()
			return
		}
		s.subSizes = append(s.subSizes, f.unpackSize()-sum)
	}
	if hasSizes {
		id = p.byte()
	}
	s.subCRC = make([]uint32, total)
	s.subHasCRC = make([]bool, total)
	// Streams whose CRC is already known from a one-substream folder.
	unknown := 0
	k := 0
	for i, f := range s.folders {
		n := s.numSub[i]
		if n == 1 && f.hasCRC {
			s.subCRC[k], s.subHasCRC[k] = f.crc, true
		} else {
			unknown += n
		}
		k += n
	}
	for p.err == nil && id != idEnd {
		if id == idCRC {
			d := p.digests(unknown)
			k, u := 0, 0
			for i, f := range s.folders {
				n := s.numSub[i]
				if n == 1 && f.hasCRC {
					k++
					continue
				}
				for j := 0; j < n; j++ {
					s.subCRC[k], s.subHasCRC[k] = d.crc[u], d.defined[u]
					k++
					u++
				}
			}
		} else {
			p.skipProperty()
		}
		id = p.byte()
	}
}

func (p *buf) streamsInfo() *streams {
	s := &streams{}
	for {
		id := p.byte()
		if p.err != nil {
			return s
		}
		switch id {
		case idEnd:
			if s.numSub == nil {
				// No substreams info: one stream per folder.
				s.numSub = make([]int, len(s.folders))
				for i, f := range s.folders {
					s.numSub[i] = 1
					s.subSizes = append(s.subSizes, f.unpackSize())
					s.subCRC = append(s.subCRC, f.crc)
					s.subHasCRC = append(s.subHasCRC, f.hasCRC)
				}
			}
			return s
		case idPackInfo:
			p.packInfo(s)
		case idUnpackInfo:
			p.unpackInfo(s)
		case idSubStreamsInfo:
			p.subStreamsInfo(s)
		default:
			p.fail()
			return s
		}
	}
}

// fileInfo is a parsed FilesInfo entry.
type fileInfo struct {
	name      string
	hasStream bool
	isDir     bool
	isAnti    bool
	mtime     time.Time
	ctime     time.Time
	atime     time.Time
	attrib    uint32
	hasAttrib bool
}

func filetime(v uint64) time.Time {
	// 100 ns intervals since 1601-01-01.
	const delta = 116444736000000000
	return time.Unix(0, 0).Add(time.Duration(int64(v)-delta) * 100).UTC()
}

func (p *buf) filesInfo() []fileInfo {
	n := p.count(1) // real archives spend at least a name per file
	files := make([]fileInfo, n)
	for i := range files {
		files[i].hasStream = true
	}
	var emptyStream, emptyFile []bool
	numEmpty := 0
	for {
		id := p.byte()
		if p.err != nil || id == idEnd {
			break
		}
		size := p.number()
		data := &buf{b: p.bytes(size), max: p.max}
		if p.err != nil {
			break
		}
		switch id {
		case idEmptyStream:
			emptyStream = data.bits(n)
			numEmpty = 0
			for i, e := range emptyStream {
				files[i].hasStream = !e
				if e {
					numEmpty++
				}
			}
		case idEmptyFile, idAnti:
			v := data.bits(numEmpty)
			if id == idEmptyFile {
				emptyFile = v
			} else {
				k := 0
				for i := range files {
					if !files[i].hasStream {
						files[i].isAnti = v[k]
						k++
					}
				}
			}
		case idName:
			if data.byte() != 0 {
				p.fail()
				break
			}
			b := data.b
			for i := range files {
				var u []uint16
				for {
					if len(b) < 2 {
						p.fail()
						break
					}
					c := binary.LittleEndian.Uint16(b)
					b = b[2:]
					if c == 0 {
						break
					}
					u = append(u, c)
				}
				files[i].name = string(utf16.Decode(u))
			}
		case idCTime, idATime, idMTime:
			def := data.definedBits(n)
			if data.byte() != 0 {
				p.fail()
				break
			}
			for i := range files {
				if !def[i] {
					continue
				}
				t := filetime(data.uint64())
				switch id {
				case idCTime:
					files[i].ctime = t
				case idATime:
					files[i].atime = t
				default:
					files[i].mtime = t
				}
			}
		case idWinAttributes:
			def := data.definedBits(n)
			if data.byte() != 0 {
				p.fail()
				break
			}
			for i := range files {
				if def[i] {
					files[i].attrib, files[i].hasAttrib = data.uint32(), true
				}
			}
		}
		if data.err != nil {
			p.fail()
		}
	}
	k := 0
	for i := range files {
		if !files[i].hasStream {
			files[i].isDir = emptyFile == nil || k >= len(emptyFile) || !emptyFile[k]
			k++
		}
	}
	return files
}

func checkCRC(b []byte, want uint32) error {
	if crc32.ChecksumIEEE(b) != want {
		return ErrChecksum
	}
	return nil
}

func methodName(id []byte) string {
	switch string(id) {
	case "\x03\x04\x01":
		return "PPMd"
	case "\x06\xf1\x07\x01":
		return "AES"
	}
	return fmt.Sprintf("%x", id)
}
