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
// refuse headers that declare more than DefaultMaxFiles entries (or
// more entries of all kinds together than its memory budget allows) or
// unpack to more than DefaultMaxHeaderSize bytes, with an error wrapping
// ErrTooLarge. Folders have at most 32 coders, and each header section
// may appear once. For untrusted archives, use NewReaderOptions or
// OpenReaderOptions with the limits the application needs; for very large
// trusted archives, raise them.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package sevenzip

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe" // Sizeof only, to charge header structures to the budget
)

// maxCoders is the most coders a folder may have. 7-Zip writes at most
// four (BCJ2 with LZMA streams) and allows 64; 32 leaves room.
const maxCoders = 32

// Errors.
var (
	ErrFormat   = errors.New("sevenzip: not a valid 7z archive")
	ErrChecksum = errors.New("sevenzip: checksum mismatch")
	ErrPassword = errors.New("sevenzip: wrong password or corrupt data")
	ErrNeedPass = errors.New("sevenzip: archive is encrypted; a password is needed")
	// ErrTooLarge is wrapped by the error NewReader returns when the
	// header is larger than ReaderOptions.MaxHeaderSize or declares more
	// than ReaderOptions.MaxFiles allows (then the error also wraps
	// ErrTooManyEntries), and by the error File.Open (or NewReader, for
	// a packed header) returns when a PPMd coder asks for more model
	// memory than ReaderOptions.MaxPPMdMemory.
	ErrTooLarge = errors.New("sevenzip: archive header exceeds a limit")
	// ErrTooManyEntries is wrapped by the error NewReader returns when the
	// header declares more entries than ReaderOptions.MaxFiles, or more
	// entries of all kinds together (folders, coders, streams) than the
	// memory budget MaxFiles sets (see ReaderOptions). It wraps
	// ErrTooLarge.
	ErrTooManyEntries = fmt.Errorf("%w: too many entries", ErrTooLarge)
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
	lim *limits
}

// limits are the header limits of one NewReader call, shared by every
// buf it parses with.
type limits struct {
	max     int    // most elements any one count may give (MaxFiles)
	budget  int64  // bytes of header structures still allowed
	header  uint64 // largest header in bytes (MaxHeaderSize)
	ppmdMem uint64 // largest PPMd model in bytes (MaxPPMdMemory)
	total   int64  // the whole budget, for the error message
}

// charge accounts for n elements of size bytes each against the shared
// budget, failing the parse once the budget is spent.
func (p *buf) charge(n int, size uintptr) bool {
	if p.err != nil {
		return false
	}
	c := int64(n) * int64(size) // n <= 1<<28 and size is small: no overflow
	if n < 0 || c > p.lim.budget {
		p.err = fmt.Errorf("%w: the header's entries need more than the %d bytes MaxFiles allows", ErrTooManyEntries, p.lim.total)
		return false
	}
	p.lim.budget -= c
	return true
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
	if int(n) > p.lim.max {
		p.tooMany(int(n))
		return 0
	}
	return int(n)
}

// tooMany fails the parse with ErrTooManyEntries for a count of n.
func (p *buf) tooMany(n int) {
	if p.err == nil {
		p.err = fmt.Errorf("%w: %d entries, more than MaxFiles (%d)", ErrTooManyEntries, n, p.lim.max)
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
	if !p.charge(n, 1) {
		return nil // p.err is set; callers check it before indexing
	}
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
		if !p.charge(n, 1) {
			return nil
		}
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
	if !p.charge(n, 4) {
		return digests{} // p.err is set; callers check it before indexing
	}
	d := digests{defined: p.definedBits(n), crc: make([]uint32, n)}
	if p.err != nil {
		return digests{}
	}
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
	if !p.charge(n, 16) { // packSizes and Reader.packOff
		return
	}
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
	if nc == 0 || nc > maxCoders {
		p.fail()
		return f
	}
	if !p.charge(nc, unsafe.Sizeof(coder{})) {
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
	if !p.charge(f.numOut-1, unsafe.Sizeof(bindPair{})) {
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
		if !p.charge(1, 8) {
			return f
		}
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
		if !p.charge(np, 8) {
			return f
		}
		f.packed = make([]int, np)
		for i := range f.packed {
			f.packed[i] = int(p.number())
			if f.packed[i] >= f.numIn {
				p.fail()
			}
		}
	}
	if p.err == nil && !f.wellFormed() {
		p.fail()
	}
	return f
}

// wellFormed reports whether every in stream of f is bound or packed
// exactly once and every out stream is bound at most once, as 7-Zip's
// CheckStructure requires. Without it, binds that reuse one out stream
// make outStream build a reader tree exponential in the coder count.
func (f *folder) wellFormed() bool {
	inUsed := make([]bool, f.numIn)
	outUsed := make([]bool, f.numOut)
	use := func(used []bool, i int) bool {
		if i < 0 || i >= len(used) || used[i] {
			return false
		}
		used[i] = true
		return true
	}
	for _, b := range f.binds {
		if !use(inUsed, b.in) || !use(outUsed, b.out) {
			return false
		}
	}
	for _, pi := range f.packed {
		if !use(inUsed, pi) {
			return false
		}
	}
	return true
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
	if !p.charge(n, unsafe.Sizeof(folder{})) {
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
		if !p.charge(f.numOut, 8) {
			return
		}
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
			if p.err != nil {
				return
			}
			for i := range s.folders {
				s.folders[i].hasCRC, s.folders[i].crc = d.defined[i], d.crc[i]
			}
			continue
		}
		p.skipProperty()
	}
}

func (p *buf) subStreamsInfo(s *streams) {
	if !p.charge(len(s.folders), 8) {
		return
	}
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
		total += n // each n <= p.lim.max, so checking every step cannot overflow
		if total > p.lim.max {
			p.tooMany(total)
			return
		}
	}
	if !p.charge(total, 13) { // subSizes, subCRC, subHasCRC
		return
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
			if p.err != nil {
				return
			}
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
	var seen [idSubStreamsInfo + 1]bool // each part may appear once
	for {
		id := p.byte()
		if p.err != nil {
			return s
		}
		if int(id) < len(seen) && id != idEnd {
			if seen[id] {
				p.fail()
				return s
			}
			seen[id] = true
		}
		switch id {
		case idEnd:
			if s.numSub == nil {
				// No substreams info: one stream per folder.
				if !p.charge(len(s.folders), 8+13) {
					return s
				}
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
			// The substreams info counts the folders, so it comes after.
			if seen[idSubStreamsInfo] {
				p.fail()
				return s
			}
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
	// Each file becomes a fileInfo here and a *File in Reader.File.
	if !p.charge(n, unsafe.Sizeof(fileInfo{})+unsafe.Sizeof(File{})+8) {
		return nil
	}
	files := make([]fileInfo, n)
	for i := range files {
		files[i].hasStream = true
	}
	var emptyStream, emptyFile []bool
	var seen [idWinAttributes + 1]bool
	numEmpty := 0
	for {
		id := p.byte()
		if p.err != nil || id == idEnd {
			break
		}
		size := p.number()
		data := &buf{b: p.bytes(size), lim: p.lim}
		if p.err != nil {
			break
		}
		if id >= idEmptyStream && id <= idWinAttributes {
			if seen[id] { // each property may be given once
				p.fail()
				break
			}
			seen[id] = true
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
			if data.err != nil {
				break
			}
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
				end := -1
				for j := 0; j+1 < len(b); j += 2 {
					if b[j] == 0 && b[j+1] == 0 {
						end = j
						break
					}
				}
				if end < 0 {
					p.fail()
					break
				}
				// Names are charged to the header budget at their
				// UTF-8 size before they are built.
				if !p.charge(utf8Len(b[:end]), 1) {
					break
				}
				files[i].name = decodeName(b[:end])
				b = b[end+2:]
			}
		case idCTime, idATime, idMTime:
			def := data.definedBits(n)
			if data.byte() != 0 || data.err != nil {
				data.fail()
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
			if data.byte() != 0 || data.err != nil {
				data.fail()
				break
			}
			for i := range files {
				if def[i] {
					files[i].attrib, files[i].hasAttrib = data.uint32(), true
				}
			}
		}
		if data.err != nil && p.err == nil {
			p.err = data.err // ErrFormat, or the budget's ErrTooManyEntries
		}
	}
	if p.err != nil {
		return nil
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

// utf8Len returns the length in UTF-8 of the UTF-16LE text u, decoded as
// decodeName decodes it.
func utf8Len(u []byte) int {
	n := 0
	for i := 0; i+1 < len(u); {
		r, w := utf16At(u, i)
		n += utf8.RuneLen(r)
		i += w
	}
	return n
}

// decodeName decodes the UTF-16LE text u (no terminator); unpaired
// surrogates become U+FFFD.
func decodeName(u []byte) string {
	var sb strings.Builder
	sb.Grow(utf8Len(u))
	for i := 0; i+1 < len(u); {
		r, w := utf16At(u, i)
		sb.WriteRune(r)
		i += w
	}
	return sb.String()
}

// utf16At decodes the rune at byte offset i of the UTF-16LE text u and
// returns it with the bytes it used.
func utf16At(u []byte, i int) (rune, int) {
	c := rune(binary.LittleEndian.Uint16(u[i:]))
	if utf16.IsSurrogate(c) && c < 0xDC00 && i+3 < len(u) {
		if r := utf16.DecodeRune(c, rune(binary.LittleEndian.Uint16(u[i+2:]))); r != utf8.RuneError {
			return r, 4
		}
	}
	if utf16.IsSurrogate(c) {
		return utf8.RuneError, 2
	}
	return c, 2
}
