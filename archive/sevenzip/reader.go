package sevenzip

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"os"
	"time"

	"git.radon.win/radon/radlib-go/v2/compress/bcj"
	"git.radon.win/radon/radlib-go/v2/compress/deflate64"
	"git.radon.win/radon/radlib-go/v2/compress/lzma"
	"git.radon.win/radon/radlib-go/v2/compress/ppmd"
)

// File is one entry of an archive.
type File struct {
	Name     string
	Size     uint64
	Modified time.Time // zero if not stored
	Created  time.Time
	Accessed time.Time
	// Attributes are the Windows file attributes; the high 16 bits hold
	// Unix mode bits when the archive was made by p7zip or 7-Zip on Unix
	// (bit 15 set).
	Attributes uint32
	CRC32      uint32
	HasCRC     bool
	IsDir      bool
	IsAnti     bool // an "anti" item: marks a deletion in an update archive

	r      *Reader
	folder int    // -1 for files without data
	offset uint64 // offset of the file's data within its folder's output
}

// Mode returns the file's mode bits, from Unix attributes when present.
func (f *File) Mode() fs.FileMode {
	var m fs.FileMode
	if f.Attributes&0x8000 != 0 {
		unix := f.Attributes >> 16
		m = fs.FileMode(unix & 0o777)
		switch unix & 0o170000 {
		case 0o040000:
			m |= fs.ModeDir
		case 0o120000:
			m |= fs.ModeSymlink
		}
	} else if f.IsDir {
		m = fs.ModeDir | 0o755
	} else {
		m = 0o644
		if f.Attributes&1 != 0 { // read-only
			m = 0o444
		}
	}
	if f.IsDir {
		m |= fs.ModeDir
	}
	return m
}

// Reader reads a 7z archive. A Reader and its Files are for use by one
// goroutine at a time: File.Open shares the Reader's decoder for the
// folder read last, so read or close one file before opening the next
// (open a second Reader on the same io.ReaderAt to read files in
// parallel).
type Reader struct {
	File []*File

	ra       io.ReaderAt
	password string
	s        *streams
	dataPos  int64 // absolute offset of the first pack stream
	packOff  []int64
	maxPPMd  uint64 // ReaderOptions.MaxPPMdMemory, resolved

	// Cached decoder for the folder read most recently, so that reading
	// the files of a solid folder in order decodes it once.
	cacheFolder int
	cacheReader io.Reader
	cachePos    uint64
	closer      io.Closer
}

// Default limits, used when a ReaderOptions field is zero.
const (
	// DefaultMaxFiles is the default ReaderOptions.MaxFiles: 262,144.
	DefaultMaxFiles = 1 << 18
	// DefaultMaxHeaderSize is the default ReaderOptions.MaxHeaderSize:
	// 64 MiB. 7-Zip's header for a million files is tens of MiB.
	DefaultMaxHeaderSize = 64 << 20
	// DefaultMaxPPMdMemory is the default ReaderOptions.MaxPPMdMemory:
	// 256 MiB. 7-Zip's PPMd levels use at most 256 MiB (level 9,
	// 1 << (level+19) in PpmdEncoder.cpp CEncProps::Normalize; older
	// versions 192 MiB), and the limit is inclusive, so every level
	// default opens; it must never go below that. ZIP's PPMd framing
	// cannot ask for more than 256 MiB; the 7z format allows almost
	// 4 GiB (mem=4g minus 36 bytes).
	DefaultMaxPPMdMemory = 256 << 20
	// maxHeaderSize is the format's own limit on a header, in bytes.
	maxHeaderSize = 1 << 30
)

// ReaderOptions configures NewReaderOptions and OpenReaderOptions. A nil
// *ReaderOptions and the zero value mean no password and the default
// limits.
//
// The limits bound the memory NewReader spends on the header before any
// entry is read: an archive of a few kilobytes can otherwise declare
// millions of entries or a header that unpacks to a gigabyte. A file
// entry takes about 270 bytes in a solid archive and up to about 1 KB in
// a non-solid one (its own folder, coders and streams). The reader
// allows at most 1 KiB of header structures per MaxFiles, shared by all
// kinds of entry and names included. Reading the header therefore takes
// at most MaxFiles x 1 KiB plus twice MaxHeaderSize (the unpacked header
// and, for a packed one, the decoder's buffers): 384 MiB with the
// defaults and 192 MiB with MaxFiles 65,536 (the archive/extract
// default), even for a hostile archive of a few kilobytes. The worst
// cases measured on linux/amd64 peak at 350 MiB and 190 MiB.
type ReaderOptions struct {
	// Password decrypts an encrypted header and encrypted files. Empty
	// means none.
	Password string
	// MaxFiles is the most entries of each kind the header may declare:
	// files (directories and anti-items included), folders, pack streams
	// or substreams. It also sets the shared memory budget for all of
	// them together (1 KiB per MaxFiles, see above). An archive over
	// either fails with an error wrapping ErrTooManyEntries and
	// ErrTooLarge. Zero means DefaultMaxFiles; a negative value means no
	// limit beyond what the header's size allows.
	MaxFiles int
	// MaxHeaderSize is the largest header, in bytes after unpacking and
	// decryption, the reader accepts; a larger one fails with an error
	// wrapping ErrTooLarge before it is read. Zero means
	// DefaultMaxHeaderSize; a negative value means the format's limit,
	// 1 GiB.
	MaxHeaderSize int64
	// MaxPPMdMemory is the largest PPMd model, in bytes, File.Open
	// accepts. PPMd allocates the model memory the archive asks for in
	// full before decoding anything, so an archive of a few kilobytes
	// can otherwise ask for almost 4 GiB. A file whose folder asks for
	// more fails to open with an error wrapping ErrTooLarge. Zero means
	// DefaultMaxPPMdMemory; a negative value means the format's limit,
	// 4 GiB minus 36 bytes. On 32-bit platforms compress/ppmd refuses
	// models over 1 GiB, and such a file fails with ErrFormat.
	MaxPPMdMemory int64
}

// bytesPerEntry is the header memory budget per entry MaxFiles allows:
// what a real non-solid, encrypted archive's header structures take per
// file (its own folder, coder, streams and sizes), with room to spare.
// Solid archives take less.
const bytesPerEntry = 1024

// headerBudget returns the bytes of header structures a NewReader call
// may allocate for maxFiles: one budget shared by files, folders,
// coders, pack streams and substreams, so that a header cannot spend
// MaxFiles on each kind in turn.
func headerBudget(maxFiles int) int64 {
	return max(int64(maxFiles)*bytesPerEntry, 64<<10)
}

// limits returns the resolved MaxFiles, MaxHeaderSize and MaxPPMdMemory.
func (o *ReaderOptions) limits() (files int, header, ppmdMem uint64) {
	files, header, ppmdMem = DefaultMaxFiles, DefaultMaxHeaderSize, DefaultMaxPPMdMemory
	if o == nil {
		return files, header, ppmdMem
	}
	switch {
	case o.MaxFiles < 0:
		files = 1 << 28 // count's own cap
	case o.MaxFiles > 0:
		files = o.MaxFiles
	}
	switch {
	case o.MaxHeaderSize < 0 || o.MaxHeaderSize > maxHeaderSize:
		header = maxHeaderSize
	case o.MaxHeaderSize > 0:
		header = uint64(o.MaxHeaderSize)
	}
	switch {
	case o.MaxPPMdMemory < 0:
		ppmdMem = math.MaxUint32
	case o.MaxPPMdMemory > 0:
		ppmdMem = uint64(o.MaxPPMdMemory)
	}
	return files, header, ppmdMem
}

// OpenReader opens the archive at path. password may be empty. It uses
// the default limits; see OpenReaderOptions.
func OpenReader(path, password string) (*Reader, error) {
	return OpenReaderOptions(path, &ReaderOptions{Password: password})
}

// OpenReaderOptions opens the archive at path, as NewReaderOptions reads
// it. Close closes the file.
func OpenReaderOptions(path string, opt *ReaderOptions) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	r, err := NewReaderOptions(f, st.Size(), opt)
	if err != nil {
		f.Close()
		return nil, err
	}
	r.closer = f
	return r, nil
}

// Close closes the file opened by OpenReader.
func (r *Reader) Close() error {
	if r.closer != nil {
		return r.closer.Close()
	}
	return nil
}

// NewReader reads the archive's header from ra, which holds size bytes.
// The password is needed when the header or any file is encrypted. It
// uses the default limits; see NewReaderOptions.
func NewReader(ra io.ReaderAt, size int64, password string) (*Reader, error) {
	return NewReaderOptions(ra, size, &ReaderOptions{Password: password})
}

// NewReaderOptions reads the archive's header from ra, which holds size
// bytes, within the limits of opt (nil means the defaults). It returns
// an error wrapping ErrTooLarge for a header over a limit, ErrFormat for
// a malformed archive, ErrNeedPass or ErrPassword for an encrypted header
// without the right password, or ErrChecksum.
func NewReaderOptions(ra io.ReaderAt, size int64, opt *ReaderOptions) (*Reader, error) {
	maxFiles, maxHeader, maxPPMd := opt.limits()
	password := ""
	if opt != nil {
		password = opt.Password
	}
	b := headerBudget(maxFiles)
	return newReader(ra, size, password, &limits{max: maxFiles, budget: b, total: b, header: maxHeader, ppmdMem: maxPPMd})
}

func newReader(ra io.ReaderAt, size int64, password string, lim *limits) (*Reader, error) {
	maxHeader := lim.header
	var sh [32]byte
	if _, err := ra.ReadAt(sh[:], 0); err != nil {
		return nil, ErrFormat
	}
	if !bytes.Equal(sh[:6], signature) || sh[6] != 0 {
		return nil, ErrFormat
	}
	if crc32.ChecksumIEEE(sh[12:32]) != binary.LittleEndian.Uint32(sh[8:]) {
		return nil, ErrFormat
	}
	nextOff := binary.LittleEndian.Uint64(sh[12:])
	nextSize := binary.LittleEndian.Uint64(sh[20:])
	nextCRC := binary.LittleEndian.Uint32(sh[28:])
	r := &Reader{ra: ra, password: password, dataPos: 32, cacheFolder: -1, maxPPMd: lim.ppmdMem}
	if nextSize == 0 {
		return r, nil // empty archive
	}
	if nextOff > uint64(size) || nextSize > uint64(size)-32-nextOff || nextSize > maxHeaderSize {
		return nil, ErrFormat
	}
	if nextSize > maxHeader {
		return nil, fmt.Errorf("%w: header of %d bytes, more than MaxHeaderSize (%d)", ErrTooLarge, nextSize, maxHeader)
	}
	hdr := make([]byte, nextSize)
	if _, err := ra.ReadAt(hdr, int64(32+nextOff)); err != nil {
		return nil, ErrFormat
	}
	if err := checkCRC(hdr, nextCRC); err != nil {
		return nil, err
	}
	for depth := 0; ; depth++ {
		p := &buf{b: hdr, lim: lim}
		id := p.byte()
		if id == idHeader {
			if err := r.parseHeader(p, size); err != nil {
				return nil, err
			}
			return r, nil
		}
		if id != idEncodedHeader || depth > 4 {
			return nil, ErrFormat
		}
		// The header is itself packed (and maybe encrypted).
		s := p.streamsInfo()
		if p.err != nil {
			return nil, p.err
		}
		if len(s.folders) == 0 {
			return nil, ErrFormat
		}
		if err := r.setStreams(s, size); err != nil {
			return nil, err
		}
		f := &s.folders[0]
		if f.unpackSize() > maxHeaderSize {
			return nil, ErrFormat
		}
		if f.unpackSize() > maxHeader {
			return nil, fmt.Errorf("%w: packed header unpacks to %d bytes, more than MaxHeaderSize (%d)", ErrTooLarge, f.unpackSize(), maxHeader)
		}
		rd, err := r.folderReader(0)
		if err != nil {
			return nil, err
		}
		hdr = make([]byte, f.unpackSize())
		if _, err := io.ReadFull(rd, hdr); err != nil {
			if err == io.ErrUnexpectedEOF || err == io.EOF {
				return nil, ErrFormat
			}
			return nil, r.decodeErr(err)
		}
		if f.hasCRC && crc32.ChecksumIEEE(hdr) != f.crc {
			if r.encrypted(0) {
				return nil, ErrPassword
			}
			return nil, ErrChecksum
		}
	}
}

// setStreams records pack stream offsets after checking they fit.
func (r *Reader) setStreams(s *streams, size int64) error {
	r.s = s
	r.packOff = make([]int64, len(s.packSizes))
	off := uint64(32) + s.packPos
	for i, n := range s.packSizes {
		if off > uint64(size) || n > uint64(size)-off {
			return ErrFormat
		}
		r.packOff[i] = int64(off)
		off += n
	}
	for _, f := range s.folders {
		if f.firstPack+len(f.packed) > len(s.packSizes) {
			return ErrFormat
		}
		if len(f.unpackSizes) != f.numOut {
			return ErrFormat
		}
	}
	r.cacheFolder, r.cacheReader = -1, nil
	return nil
}

func (r *Reader) parseHeader(p *buf, size int64) error {
	s := &streams{}
	var files []fileInfo
	var seen [idDummy + 1]bool // sections already read: each may appear once
	for {
		id := p.byte()
		if p.err != nil {
			return p.err
		}
		if int(id) < len(seen) {
			if seen[id] {
				return ErrFormat
			}
			seen[id] = true
		}
		switch id {
		case idEnd:
			return r.build(s, files, size)
		case idArchiveProperties:
			for {
				t := p.byte()
				if t == 0 || p.err != nil {
					break
				}
				p.skipProperty()
			}
		case idAdditionalStreams:
			p.streamsInfo()
		case idMainStreamsInfo:
			s = p.streamsInfo()
		case idFilesInfo:
			files = p.filesInfo()
		default:
			return ErrFormat
		}
		if p.err != nil {
			return p.err
		}
	}
}

func (r *Reader) build(s *streams, files []fileInfo, size int64) error {
	if err := r.setStreams(s, size); err != nil {
		return err
	}
	folder, sub, inFolder := 0, 0, 0
	var off uint64
	for _, fi := range files {
		f := &File{
			Name: fi.name, Modified: fi.mtime, Created: fi.ctime, Accessed: fi.atime,
			Attributes: fi.attrib, IsDir: fi.isDir, IsAnti: fi.isAnti, r: r, folder: -1,
		}
		if fi.hasAttrib && fi.attrib&0x10 != 0 {
			f.IsDir = true
		}
		if fi.hasStream {
			for folder < len(s.folders) && inFolder >= s.numSub[folder] {
				folder++
				inFolder = 0
				off = 0
			}
			if folder >= len(s.folders) || sub >= len(s.subSizes) {
				return ErrFormat
			}
			f.folder = folder
			f.offset = off
			f.Size = s.subSizes[sub]
			f.CRC32, f.HasCRC = s.subCRC[sub], s.subHasCRC[sub]
			off += f.Size
			sub++
			inFolder++
		}
		r.File = append(r.File, f)
	}
	return nil
}

func (r *Reader) encrypted(folder int) bool {
	for _, c := range r.s.folders[folder].coders {
		if string(c.id) == "\x06\xf1\x07\x01" {
			return true
		}
	}
	return false
}

func (r *Reader) decodeErr(err error) error {
	if err == lzma.ErrCorrupt || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("sevenzip: corrupt data: %w", err)
	}
	return err
}

// folderReader returns a reader for folder fi's main output.
func (r *Reader) folderReader(fi int) (io.Reader, error) {
	f := &r.s.folders[fi]
	return r.outStream(f, f.mainOut(), 0)
}

// outStream builds a reader for out stream o of folder f.
func (r *Reader) outStream(f *folder, o int, depth int) (io.Reader, error) {
	if depth > 32 {
		return nil, ErrFormat
	}
	ci := -1
	for i, c := range f.coders {
		if o >= c.firstOut && o < c.firstOut+c.numOut {
			ci = i
			break
		}
	}
	if ci < 0 {
		return nil, ErrFormat
	}
	c := &f.coders[ci]
	if c.numOut != 1 {
		return nil, fmt.Errorf("sevenzip: unsupported coder with %d outputs", c.numOut)
	}
	ins := make([]io.Reader, c.numIn)
	for k := range ins {
		in := c.firstIn + k
		var src io.Reader
		for _, b := range f.binds {
			if b.in == in {
				s, err := r.outStream(f, b.out, depth+1)
				if err != nil {
					return nil, err
				}
				src = s
				break
			}
		}
		if src == nil {
			for j, pi := range f.packed {
				if pi == in {
					idx := f.firstPack + j
					src = io.NewSectionReader(r.ra, r.packOff[idx], int64(r.s.packSizes[idx]))
					break
				}
			}
		}
		if src == nil {
			return nil, ErrFormat
		}
		ins[k] = src
	}
	return r.newCoder(c, ins, f.unpackSizes[o])
}

func (r *Reader) newCoder(c *coder, in []io.Reader, size uint64) (io.Reader, error) {
	id := string(c.id)
	one := func() (io.Reader, error) {
		if len(in) != 1 {
			return nil, ErrFormat
		}
		return in[0], nil
	}
	var out io.Reader
	switch id {
	case "\x00": // Copy
		src, err := one()
		if err != nil {
			return nil, err
		}
		out = src
	case "\x03\x01\x01": // LZMA
		src, err := one()
		if err != nil {
			return nil, err
		}
		if len(c.props) < 5 {
			return nil, ErrFormat
		}
		d := int(c.props[0])
		if d >= 225 {
			return nil, ErrFormat
		}
		p := lzma.Props{LC: d % 9, LP: d / 9 % 5, PB: d / 45, DictSize: binary.LittleEndian.Uint32(c.props[1:])}
		// No dictionary limit of our own: the folder's unpack size bounds
		// the dictionary (lzma allocates the smaller of the two, as the
		// output grows), and 7-Zip's own presets go past
		// lzma.DefaultMaxDictSize (#432).
		z, err := lzma.NewRawReaderOptions(bufio.NewReaderSize(src, 64<<10), p, int64(size), &lzma.ReaderOptions{MaxDictSize: -1})
		if err != nil {
			return nil, err
		}
		out = z
	case "\x21": // LZMA2
		src, err := one()
		if err != nil {
			return nil, err
		}
		if len(c.props) < 1 {
			return nil, ErrFormat
		}
		dict, err := lzma.DictSize2(c.props[0])
		if err != nil {
			return nil, ErrFormat
		}
		// As for LZMA: at most the folder's unpack size is kept.
		if uint64(dict) > size {
			dict = uint32(size)
		}
		out, err = lzma.NewReader2Options(bufio.NewReaderSize(src, 64<<10), dict, &lzma.ReaderOptions{MaxDictSize: -1})
		if err != nil {
			return nil, err
		}
	case "\x04\x01\x08": // Deflate
		src, err := one()
		if err != nil {
			return nil, err
		}
		out = flate.NewReader(bufio.NewReader(src))
	case "\x04\x01\x09": // Deflate64
		src, err := one()
		if err != nil {
			return nil, err
		}
		out = deflate64.NewReader(src)
	case "\x04\x02\x02": // BZip2
		src, err := one()
		if err != nil {
			return nil, err
		}
		out = bzip2.NewReader(bufio.NewReader(src))
	case "\x03": // Delta
		src, err := one()
		if err != nil {
			return nil, err
		}
		dist := 1
		if len(c.props) > 0 {
			dist = int(c.props[0]) + 1
		}
		out, err = bcj.NewDeltaReader(src, dist)
		if err != nil {
			return nil, err
		}
	case "\x03\x03\x01\x03", "\x03\x03\x02\x05", "\x03\x03\x04\x01", "\x03\x03\x05\x01",
		"\x03\x03\x07\x01", "\x03\x03\x08\x05", "\x0a", "\x0b":
		src, err := one()
		if err != nil {
			return nil, err
		}
		kind := map[string]bcj.Kind{
			"\x03\x03\x01\x03": bcj.X86, "\x03\x03\x02\x05": bcj.PowerPC, "\x03\x03\x04\x01": bcj.IA64,
			"\x03\x03\x05\x01": bcj.ARM, "\x03\x03\x07\x01": bcj.ARMThumb, "\x03\x03\x08\x05": bcj.SPARC,
			"\x0a": bcj.ARM64, "\x0b": bcj.RISCV,
		}[id]
		var start uint32
		if len(c.props) >= 4 {
			start = binary.LittleEndian.Uint32(c.props)
		}
		out, err = bcj.NewReader(src, kind, start)
		if err != nil {
			return nil, err
		}
	case "\x03\x04\x01": // PPMd
		src, err := one()
		if err != nil {
			return nil, err
		}
		// 7-Zip reads the first 5 bytes and ignores the rest; py7zr
		// writes 7 (#357).
		if len(c.props) < 5 {
			return nil, ErrFormat
		}
		// The model is allocated in full up front: check its size first.
		if mem := binary.LittleEndian.Uint32(c.props[1:]); uint64(mem) > r.maxPPMd {
			return nil, fmt.Errorf("%w: PPMd model of %d bytes, more than MaxPPMdMemory (%d)", ErrTooLarge, mem, r.maxPPMd)
		}
		z, err := ppmd.NewReaderProps(bufio.NewReaderSize(src, 64<<10), c.props[:5], int64(size))
		if err != nil {
			return nil, ErrFormat
		}
		out = z
	case "\x03\x03\x01\x1b": // BCJ2
		if len(in) != 4 {
			return nil, ErrFormat
		}
		out = newBCJ2(in, size)
	case "\x06\xf1\x07\x01": // AES-256 + SHA-256
		src, err := one()
		if err != nil {
			return nil, err
		}
		if r.password == "" {
			return nil, ErrNeedPass
		}
		out, err = newAESReader(src, c.props, r.password)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("sevenzip: unsupported method %s", methodName(c.id))
	}
	return io.LimitReader(out, int64(size)), nil
}

// Open returns a reader for the file's contents. It verifies the CRC at
// the end. Reading the files of a solid archive in order is fast; other
// orders decode the folder from its start each time. The reader shares
// the Reader's folder decoder: finish with it before the next Open.
func (f *File) Open() (io.ReadCloser, error) {
	if f.folder < 0 {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	r := f.r
	if r.cacheFolder != f.folder || r.cacheReader == nil || r.cachePos > f.offset {
		rd, err := r.folderReader(f.folder)
		if err != nil {
			return nil, err
		}
		r.cacheFolder, r.cacheReader, r.cachePos = f.folder, rd, 0
	}
	if skip := f.offset - r.cachePos; skip > 0 {
		n, err := io.CopyN(io.Discard, r.cacheReader, int64(skip))
		r.cachePos += uint64(n)
		if err != nil {
			r.cacheReader = nil
			return nil, r.wrapErr(f, err)
		}
	}
	return &fileReader{f: f, rd: r.cacheReader, left: f.Size, crc: crc32.NewIEEE()}, nil
}

func (r *Reader) wrapErr(f *File, err error) error {
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	if r.encrypted(f.folder) {
		return fmt.Errorf("%w (%v)", ErrPassword, err)
	}
	return r.decodeErr(err)
}

type fileReader struct {
	f    *File
	rd   io.Reader
	left uint64
	crc  hash.Hash32
	err  error
}

func (z *fileReader) Read(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if z.left == 0 {
		z.err = io.EOF
		if z.f.HasCRC && z.crc.Sum32() != z.f.CRC32 {
			z.err = ErrChecksum
			if z.f.r.encrypted(z.f.folder) {
				z.err = ErrPassword
			}
		}
		return 0, z.err
	}
	if uint64(len(p)) > z.left {
		p = p[:z.left]
	}
	n, err := z.rd.Read(p)
	z.crc.Write(p[:n])
	z.left -= uint64(n)
	z.f.r.cachePos += uint64(n)
	if err != nil && (err != io.EOF || z.left > 0) {
		z.f.r.cacheReader = nil
		z.err = z.f.r.wrapErr(z.f, err)
		return n, z.err
	}
	return n, nil
}

func (z *fileReader) Close() error { return nil }
