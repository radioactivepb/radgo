package sevenzip

import (
	"bufio"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"strings"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/compress/bcj"
	"git.radon.win/radon/radgo/radlib/compress/bzip2"
	"git.radon.win/radon/radgo/radlib/compress/lzma"
	"git.radon.win/radon/radgo/radlib/compress/ppmd"
	"git.radon.win/radon/radgo/radlib/internal/lzmaopt"
	"git.radon.win/radon/radgo/radlib/internal/ppmdopt"
)

// Method is a compression method for Writer.
type Method int

// Methods. The zero value is LZMA2, 7-Zip's default.
const (
	LZMA2 Method = iota
	LZMA
	PPMd
	BZip2
	Deflate
	Copy
)

// Filter is a preprocessing filter for Writer, applied before compression.
type Filter int

// Filters. The branch converters help with executables for that CPU;
// Delta helps with fixed-width samples such as uncompressed audio.
const (
	NoFilter Filter = iota
	FilterX86
	FilterARM
	FilterARMThumb
	FilterARM64
	FilterPowerPC
	FilterSPARC
	FilterIA64
	FilterDelta
	FilterRISCV
)

// WriterOptions configures a Writer. The zero value makes a solid archive
// compressed with LZMA2 at level 6.
type WriterOptions struct {
	Method Method
	// Level is the method's level, 1 to 9; 0 picks the method's default.
	// It is ignored for Copy.
	Level int
	// DictSize overrides the dictionary size of LZMA and LZMA2, or the
	// model memory of PPMd, in bytes. Decoders need this much memory.
	DictSize uint32
	// Order overrides PPMd's model order (2 to 64).
	Order  int
	Filter Filter
	// DeltaDist is the Delta filter's distance in bytes, 1 to 256.
	DeltaDist int

	// NonSolid compresses every file separately, so that one file can be
	// read without decoding the ones before it, at some cost in size.
	NonSolid bool
	// SolidBlockSize, if positive, starts a new solid block once a block
	// holds this many uncompressed bytes.
	SolidBlockSize int64

	// Password encrypts file contents with AES-256, as 7-Zip does.
	Password string
	// EncryptHeader also encrypts the header (the file names and sizes).
	// It needs Password.
	EncryptHeader bool
	// NoHeaderCompression stores the header uncompressed.
	NoHeaderCompression bool
}

// FileHeader describes a file to add with Writer.Create.
type FileHeader struct {
	// Name is a slash-separated path. A trailing slash or Mode's
	// directory bit makes a directory.
	Name     string
	Modified time.Time // zero to leave unset
	// Mode gives the Unix permission and type bits to record. Regular
	// files, directories and symbolic links are supported; a symbolic
	// link's contents are its target.
	Mode fs.FileMode
}

// Writer writes a 7z archive. It needs an io.WriteSeeker because the
// archive starts with a pointer to the header, which comes last. A Writer
// is for use by one goroutine at a time.
type Writer struct {
	ws    io.WriteSeeker
	bw    *bufio.Writer
	base  int64 // offset of the archive start in ws
	opt   WriterOptions
	pos   uint64 // bytes written after the 32-byte start header
	files []wfile
	fold  []wfolder
	cur   *folderWriter // open folder, nil if none
	file  *fileWriter   // open file, nil if none
	err   error
	done  bool
}

type wfile struct {
	name      string
	mtime     time.Time
	attrib    uint32
	hasStream bool
	isDir     bool
	size      uint64
	crc       uint32
}

type wcoder struct {
	id    []byte
	props []byte
}

type wfolder struct {
	coders      []wcoder
	unpackSizes []uint64 // per coder, in coder order
	packSize    uint64
	subSizes    []uint64
	subCRC      []uint32
	crc         uint32 // of the whole output; set only for the header
	hasCRC      bool
}

// reverse turns the coder list from output-side-first, the order the
// writer builds it in, into the packed-side-first order of the header.
func (f *wfolder) reverse() {
	for i, j := 0, len(f.coders)-1; i < j; i, j = i+1, j-1 {
		f.coders[i], f.coders[j] = f.coders[j], f.coders[i]
		f.unpackSizes[i], f.unpackSizes[j] = f.unpackSizes[j], f.unpackSizes[i]
	}
}

var errWriterClosed = errors.New("sevenzip: writer is closed")

// NewWriter returns a Writer that writes an archive to w, starting at w's
// current offset. opt may be nil.
func NewWriter(w io.WriteSeeker, opt *WriterOptions) (*Writer, error) {
	z := &Writer{ws: w}
	if opt != nil {
		z.opt = *opt
	}
	o := &z.opt
	if o.EncryptHeader && o.Password == "" {
		return nil, errors.New("sevenzip: EncryptHeader needs a password")
	}
	if o.Filter == FilterDelta && (o.DeltaDist < 1 || o.DeltaDist > 256) {
		return nil, errors.New("sevenzip: DeltaDist must be 1 to 256")
	}
	if o.Filter < NoFilter || o.Filter > FilterRISCV || o.Method < LZMA2 || o.Method > Copy {
		return nil, errors.New("sevenzip: unknown method or filter")
	}
	if o.Level < 0 || o.Level > 9 {
		return nil, errors.New("sevenzip: level must be 0 to 9")
	}
	// Check the method's options now rather than at the first write.
	if _, err := z.compressor(io.Discard, true); err != nil {
		return nil, err
	}
	base, err := w.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	z.base = base
	z.bw = bufio.NewWriterSize(w, 64<<10)
	z.bw.Write(make([]byte, 32))
	return z, nil
}

// Create adds a file and returns a writer for its contents, valid until
// the next call to Create, Close or AddFS.
func (z *Writer) Create(h *FileHeader) (io.Writer, error) {
	if err := z.finishFile(); err != nil {
		return nil, err
	}
	name := strings.TrimLeft(h.Name, "/")
	isDir := h.Mode.IsDir() || strings.HasSuffix(name, "/")
	name = strings.TrimRight(name, "/")
	if name == "" {
		return nil, errors.New("sevenzip: empty file name")
	}
	unix := uint32(h.Mode.Perm())
	switch {
	case isDir:
		unix |= 0o040000
		if h.Mode.Perm() == 0 {
			unix |= 0o755
		}
	case h.Mode&fs.ModeSymlink != 0:
		unix |= 0o120000
		if h.Mode.Perm() == 0 {
			unix |= 0o777
		}
	case h.Mode.Type() != 0:
		return nil, errors.New("sevenzip: only regular files, directories and symlinks are supported")
	default:
		unix |= 0o100000
		if h.Mode.Perm() == 0 {
			unix |= 0o644
		}
	}
	attrib := uint32(0x8000) | unix<<16
	if isDir {
		attrib |= 0x10
	} else {
		attrib |= 0x20
	}
	if unix&0o222 == 0 {
		attrib |= 1 // read-only
	}
	z.files = append(z.files, wfile{name: name, mtime: h.Modified, attrib: attrib, isDir: isDir})
	if isDir {
		return dirWriter{}, nil
	}
	z.file = &fileWriter{z: z, idx: len(z.files) - 1}
	return z.file, nil
}

type dirWriter struct{}

func (dirWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return 0, errors.New("sevenzip: write to a directory entry")
}

// AddFS adds the files of fsys, walking it in lexical order. It keeps
// modification times and permissions; it fails on anything but regular
// files and directories.
func (z *Writer) AddFS(fsys fs.FS) error {
	return fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !d.IsDir() && !info.Mode().IsRegular() {
			return errors.New("sevenzip: cannot add non-regular file " + name)
		}
		w, err := z.Create(&FileHeader{Name: name, Modified: info.ModTime(), Mode: info.Mode()})
		if err != nil || d.IsDir() {
			return err
		}
		f, err := fsys.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	})
}

type fileWriter struct {
	z    *Writer
	idx  int
	size uint64
	crc  uint32
}

func (f *fileWriter) Write(p []byte) (int, error) {
	z := f.z
	if z.err != nil {
		return 0, z.err
	}
	if z.file != f {
		return 0, errors.New("sevenzip: write to a file after the next Create")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if z.cur == nil {
		if z.cur, z.err = z.openFolder(); z.err != nil {
			return 0, z.err
		}
	}
	n, err := z.cur.Write(p)
	f.size += uint64(n)
	f.crc = crc32.Update(f.crc, crc32.IEEETable, p[:n])
	if err != nil {
		z.err = err
	}
	return n, err
}

// finishFile records the open file and closes its folder if the folder
// is complete.
func (z *Writer) finishFile() error {
	if z.err != nil {
		return z.err
	}
	if z.done {
		return errWriterClosed
	}
	f := z.file
	if f == nil {
		return nil
	}
	z.file = nil
	e := &z.files[f.idx]
	e.size, e.crc = f.size, f.crc
	if f.size == 0 {
		return nil
	}
	e.hasStream = true
	z.cur.subSizes = append(z.cur.subSizes, f.size)
	z.cur.subCRC = append(z.cur.subCRC, f.crc)
	if z.opt.NonSolid || (z.opt.SolidBlockSize > 0 && z.cur.in >= uint64(z.opt.SolidBlockSize)) {
		return z.closeFolder()
	}
	return nil
}

// ---------- folders ----------

type countWriter struct {
	w io.Writer
	n uint64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += uint64(n)
	return n, err
}

// folderWriter is the coder chain of one folder:
// filter -> compressor -> encryption -> archive.
type folderWriter struct {
	in       uint64
	filter   io.WriteCloser // nil if none
	comp     io.WriteCloser
	compOut  *countWriter // counts the compressor's output
	enc      *aesWriter   // nil if not encrypted
	pack     *countWriter
	coders   []wcoder
	subSizes []uint64
	subCRC   []uint32
}

func (f *folderWriter) Write(p []byte) (int, error) {
	f.in += uint64(len(p))
	if f.filter != nil {
		return f.filter.Write(p)
	}
	return f.comp.Write(p)
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

type flushCloser struct {
	io.Writer
	close func() error
}

func (f flushCloser) Close() error { return f.close() }

// compressor returns the configured compressor writing to w and its coder
// description. With check set it only validates the options.
func (z *Writer) compressor(w io.Writer, check bool) (io.WriteCloser, error) {
	o := &z.opt
	switch o.Method {
	case LZMA2, LZMA:
		if check {
			// Without building an encoder, which would allocate about
			// 9 times the dictionary (#197).
			_, err := lzmaopt.Resolve(lzmaopt.Options{Level: o.Level, DictSize: o.DictSize, LZMA2: o.Method == LZMA2})
			return nil, err
		}
		lo := &lzma.WriterOptions{Level: o.Level, DictSize: o.DictSize}
		if o.Method == LZMA2 {
			lw, err := lzma.NewWriter2(w, lo)
			if err != nil {
				return nil, err
			}
			d := lw.Props().DictSize
			z.cur.coders = append(z.cur.coders, wcoder{id: []byte{0x21}, props: []byte{lzma.DictSize2Byte(d)}})
			return lw, nil
		}
		lw, err := lzma.NewRawWriter(w, lo, false)
		if err != nil {
			return nil, err
		}
		p := lw.Props()
		props := make([]byte, 5)
		props[0] = byte((p.PB*5+p.LP)*9 + p.LC)
		binary.LittleEndian.PutUint32(props[1:], p.DictSize)
		z.cur.coders = append(z.cur.coders, wcoder{id: []byte{3, 1, 1}, props: props})
		return lw, nil
	case PPMd:
		if check {
			// Without building a model, which allocates its whole
			// memory up front (#201).
			_, _, err := ppmdopt.Resolve(ppmdopt.Options{Level: o.Level, Order: o.Order, MemSize: o.DictSize})
			return nil, err
		}
		pw, err := ppmd.NewWriter(w, &ppmd.WriterOptions{Level: o.Level, Order: o.Order, MemSize: o.DictSize})
		if err != nil {
			return nil, err
		}
		z.cur.coders = append(z.cur.coders, wcoder{id: []byte{3, 4, 1}, props: pw.Props()})
		return pw, nil
	case BZip2:
		bw, err := bzip2.NewWriter(w, &bzip2.WriterOptions{Level: o.Level})
		if err != nil || check {
			return bw, err
		}
		z.cur.coders = append(z.cur.coders, wcoder{id: []byte{4, 2, 2}})
		return bw, nil
	case Deflate:
		lvl := o.Level
		if lvl == 0 {
			lvl = flate.DefaultCompression
		}
		fw, err := flate.NewWriter(w, lvl)
		if err != nil || check {
			return fw, err
		}
		z.cur.coders = append(z.cur.coders, wcoder{id: []byte{4, 1, 8}})
		return fw, nil
	default: // Copy
		if !check {
			z.cur.coders = append(z.cur.coders, wcoder{id: []byte{0}})
		}
		return nopWriteCloser{w}, nil
	}
}

var filterIDs = map[Filter][]byte{
	FilterX86: {3, 3, 1, 3}, FilterPowerPC: {3, 3, 2, 5}, FilterIA64: {3, 3, 4, 1},
	FilterARM: {3, 3, 5, 1}, FilterARMThumb: {3, 3, 7, 1}, FilterSPARC: {3, 3, 8, 5},
	FilterARM64: {0x0a}, FilterRISCV: {0x0b},
}

var filterKinds = map[Filter]bcj.Kind{
	FilterX86: bcj.X86, FilterPowerPC: bcj.PowerPC, FilterIA64: bcj.IA64, FilterARM: bcj.ARM,
	FilterARMThumb: bcj.ARMThumb, FilterSPARC: bcj.SPARC, FilterARM64: bcj.ARM64, FilterRISCV: bcj.RISCV,
}

type deltaWriter struct {
	w   io.Writer
	d   *bcj.Delta
	buf []byte
}

func (d *deltaWriter) Write(p []byte) (int, error) {
	d.buf = append(d.buf[:0], p...)
	d.d.Encode(d.buf)
	return d.w.Write(d.buf)
}

func (d *deltaWriter) Close() error { return nil }

func (z *Writer) openFolder() (*folderWriter, error) {
	f := &folderWriter{pack: &countWriter{w: z.bw}}
	z.cur = f
	var sink io.Writer = f.pack
	if z.opt.Password != "" {
		enc, err := newAESWriter(sink, z.opt.Password)
		if err != nil {
			return nil, err
		}
		f.enc = enc
		sink = enc
	}
	f.compOut = &countWriter{w: sink}
	// Coders are collected from the folder's output side: filter,
	// compressor, encryption; closeFolder reverses them.
	switch z.opt.Filter {
	case NoFilter:
	case FilterDelta:
		f.coders = append(f.coders, wcoder{id: []byte{3}, props: []byte{byte(z.opt.DeltaDist - 1)}})
	default:
		f.coders = append(f.coders, wcoder{id: filterIDs[z.opt.Filter]})
	}
	comp, err := z.compressor(f.compOut, false)
	if err != nil {
		return nil, err
	}
	f.comp = comp
	switch z.opt.Filter {
	case NoFilter:
	case FilterDelta:
		d, err := bcj.NewDelta(z.opt.DeltaDist)
		if err != nil {
			return nil, err
		}
		f.filter = &deltaWriter{w: comp, d: d}
	default:
		bw, err := bcj.NewWriter(comp, filterKinds[z.opt.Filter], 0)
		if err != nil {
			return nil, err
		}
		f.filter = bw
	}
	if f.enc != nil {
		f.coders = append(f.coders, wcoder{id: []byte{6, 0xf1, 7, 1}, props: f.enc.props})
	}
	return f, nil
}

func (z *Writer) closeFolder() error {
	f := z.cur
	z.cur = nil
	if f.filter != nil {
		if err := f.filter.Close(); err != nil {
			return err
		}
	}
	if err := f.comp.Close(); err != nil {
		return err
	}
	if f.enc != nil {
		if err := f.enc.Close(); err != nil {
			return err
		}
	}
	wf := wfolder{coders: f.coders, packSize: f.pack.n, subSizes: f.subSizes, subCRC: f.subCRC}
	if f.filter != nil {
		wf.unpackSizes = append(wf.unpackSizes, f.in)
	}
	wf.unpackSizes = append(wf.unpackSizes, f.in)
	if f.enc != nil {
		wf.unpackSizes = append(wf.unpackSizes, f.compOut.n)
	}
	wf.reverse()
	z.fold = append(z.fold, wf)
	z.pos += f.pack.n
	return nil
}

// ---------- AES ----------

type aesWriter struct {
	w     io.Writer
	m     cipher.BlockMode
	buf   []byte
	props []byte
}

func newAESWriter(w io.Writer, password string) (*aesWriter, error) {
	const power = 19 // 7-Zip's default: 2^19 SHA-256 rounds
	iv := make([]byte, 16)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(deriveKey(password, nil, power))
	if err != nil {
		return nil, err
	}
	props := append([]byte{power | 0x40, 0x0F}, iv...)
	return &aesWriter{w: w, m: cipher.NewCBCEncrypter(b, iv), props: props}, nil
}

func (a *aesWriter) Write(p []byte) (int, error) {
	a.buf = append(a.buf, p...)
	if n := len(a.buf) &^ 15; n >= 32<<10 {
		a.m.CryptBlocks(a.buf[:n], a.buf[:n])
		if _, err := a.w.Write(a.buf[:n]); err != nil {
			return 0, err
		}
		a.buf = a.buf[:copy(a.buf, a.buf[n:])]
	}
	return len(p), nil
}

func (a *aesWriter) Close() error {
	for len(a.buf)%16 != 0 {
		a.buf = append(a.buf, 0)
	}
	a.m.CryptBlocks(a.buf, a.buf)
	_, err := a.w.Write(a.buf)
	a.buf = nil
	return err
}

// ---------- header ----------

func putNumber(b []byte, v uint64) []byte {
	for n := 0; n < 8; n++ {
		if v < 1<<(7*(n+1)) {
			first := byte(uint(0xFF00)>>n) | byte(v>>(8*n))
			b = append(b, first)
			for i := 0; i < n; i++ {
				b = append(b, byte(v>>(8*i)))
			}
			return b
		}
	}
	b = append(b, 0xFF)
	return binary.LittleEndian.AppendUint64(b, v)
}

func putBits(b []byte, v []bool) []byte {
	var cur byte
	for i, x := range v {
		if x {
			cur |= 0x80 >> (i % 8)
		}
		if i%8 == 7 {
			b = append(b, cur)
			cur = 0
		}
	}
	if len(v)%8 != 0 {
		b = append(b, cur)
	}
	return b
}

func putFolder(b []byte, f *wfolder) []byte {
	b = putNumber(b, uint64(len(f.coders)))
	for _, c := range f.coders {
		flag := byte(len(c.id))
		if len(c.props) > 0 {
			flag |= 0x20
		}
		b = append(b, flag)
		b = append(b, c.id...)
		if len(c.props) > 0 {
			b = putNumber(b, uint64(len(c.props)))
			b = append(b, c.props...)
		}
	}
	// Coders are listed from the packed side, as 7-Zip does: coder i+1
	// reads coder i's output, and coder 0 reads the pack stream.
	for i := 0; i+1 < len(f.coders); i++ {
		b = putNumber(b, uint64(i+1)) // in stream of coder i+1
		b = putNumber(b, uint64(i))   // out stream of coder i
	}
	return b
}

// putStreamsInfo writes pack, unpack and substream info for folders whose
// pack streams start at packPos.
func putStreamsInfo(b []byte, packPos uint64, folders []wfolder, subs bool) []byte {
	b = append(b, idPackInfo)
	b = putNumber(b, packPos)
	b = putNumber(b, uint64(len(folders)))
	b = append(b, idSize)
	for i := range folders {
		b = putNumber(b, folders[i].packSize)
	}
	b = append(b, idEnd)

	b = append(b, idUnpackInfo, idFolder)
	b = putNumber(b, uint64(len(folders)))
	b = append(b, 0)
	for i := range folders {
		b = putFolder(b, &folders[i])
	}
	b = append(b, idCodersUnpackSize)
	for i := range folders {
		for _, s := range folders[i].unpackSizes {
			b = putNumber(b, s)
		}
	}
	anyCRC := false
	for i := range folders {
		anyCRC = anyCRC || folders[i].hasCRC
	}
	if anyCRC {
		b = append(b, idCRC)
		def := make([]bool, len(folders))
		all := true
		for i := range folders {
			def[i] = folders[i].hasCRC
			all = all && def[i]
		}
		if all {
			b = append(b, 1)
		} else {
			b = append(b, 0)
			b = putBits(b, def)
		}
		for i := range folders {
			if folders[i].hasCRC {
				b = binary.LittleEndian.AppendUint32(b, folders[i].crc)
			}
		}
	}
	b = append(b, idEnd)

	if subs {
		b = append(b, idSubStreamsInfo, idNumUnpackStream)
		multi := false
		for i := range folders {
			b = putNumber(b, uint64(len(folders[i].subSizes)))
			multi = multi || len(folders[i].subSizes) > 1
		}
		if multi {
			b = append(b, idSize)
			for i := range folders {
				s := folders[i].subSizes
				for _, n := range s[:len(s)-1] {
					b = putNumber(b, n)
				}
			}
		}
		b = append(b, idCRC, 1)
		for i := range folders {
			for _, c := range folders[i].subCRC {
				b = binary.LittleEndian.AppendUint32(b, c)
			}
		}
		b = append(b, idEnd)
	}
	return append(b, idEnd)
}

func filetimeOf(t time.Time) uint64 {
	const delta = 116444736000000000
	return uint64(t.UnixNano()/100 + delta)
}

func (z *Writer) putFilesInfo(b []byte) []byte {
	files := z.files
	b = append(b, idFilesInfo)
	b = putNumber(b, uint64(len(files)))

	var emptyStream, emptyFile []bool
	anyEmpty, anyEmptyFile := false, false
	for _, f := range files {
		emptyStream = append(emptyStream, !f.hasStream)
		if !f.hasStream {
			anyEmpty = true
			emptyFile = append(emptyFile, !f.isDir)
			anyEmptyFile = anyEmptyFile || !f.isDir
		}
	}
	if anyEmpty {
		v := putBits(nil, emptyStream)
		b = append(b, idEmptyStream)
		b = putNumber(b, uint64(len(v)))
		b = append(b, v...)
		if anyEmptyFile {
			v = putBits(nil, emptyFile)
			b = append(b, idEmptyFile)
			b = putNumber(b, uint64(len(v)))
			b = append(b, v...)
		}
	}

	names := []byte{0}
	for _, f := range files {
		for _, c := range utf16.Encode([]rune(f.name)) {
			names = binary.LittleEndian.AppendUint16(names, c)
		}
		names = append(names, 0, 0)
	}
	b = append(b, idName)
	b = putNumber(b, uint64(len(names)))
	b = append(b, names...)

	def := make([]bool, len(files))
	nDef := 0
	for i, f := range files {
		def[i] = !f.mtime.IsZero()
		if def[i] {
			nDef++
		}
	}
	if nDef > 0 {
		var v []byte
		if nDef == len(files) {
			v = append(v, 1)
		} else {
			v = putBits(append(v, 0), def)
		}
		v = append(v, 0)
		for i, f := range files {
			if def[i] {
				v = binary.LittleEndian.AppendUint64(v, filetimeOf(f.mtime))
			}
		}
		b = append(b, idMTime)
		b = putNumber(b, uint64(len(v)))
		b = append(b, v...)
	}

	v := []byte{1, 0}
	for _, f := range files {
		v = binary.LittleEndian.AppendUint32(v, f.attrib)
	}
	b = append(b, idWinAttributes)
	b = putNumber(b, uint64(len(v)))
	b = append(b, v...)
	return append(b, idEnd)
}

// Close finishes the archive: it writes the header and fills in the start
// header. It does not close the underlying writer. Calling Close again
// returns the first call's result.
func (z *Writer) Close() error {
	if z.done {
		return z.err // the first Close's error, or nil (#453)
	}
	if err := z.finishFile(); err != nil {
		z.done, z.err = true, err
		return err
	}
	z.done = true
	if z.cur != nil {
		if err := z.closeFolder(); err != nil {
			z.err = err
			return err
		}
	}
	hdr := []byte{idHeader}
	if len(z.fold) > 0 {
		hdr = append(hdr, idMainStreamsInfo)
		hdr = putStreamsInfo(hdr, 0, z.fold, true)
	}
	if len(z.files) > 0 {
		hdr = z.putFilesInfo(hdr)
	}
	hdr = append(hdr, idEnd)

	if !z.opt.NoHeaderCompression || z.opt.EncryptHeader {
		enc, err := z.encodeHeader(hdr)
		if err != nil {
			z.err = err
			return err
		}
		if len(enc) < len(hdr) || z.opt.EncryptHeader {
			hdr = enc
		}
	}
	if _, err := z.bw.Write(hdr); err != nil {
		z.err = err
		return err
	}
	if err := z.bw.Flush(); err != nil {
		z.err = err
		return err
	}
	var sh [32]byte
	copy(sh[:], signature)
	sh[6], sh[7] = 0, 4
	binary.LittleEndian.PutUint64(sh[12:], z.pos)
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(hdr)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(hdr))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:]))
	end := z.base + 32 + int64(z.pos) + int64(len(hdr))
	if _, err := z.ws.Seek(z.base, io.SeekStart); err != nil {
		z.err = err
		return err
	}
	if _, err := z.ws.Write(sh[:]); err != nil {
		z.err = err
		return err
	}
	_, err := z.ws.Seek(end, io.SeekStart)
	z.err = err
	return err
}

// encodeHeader compresses (and, if asked, encrypts) the header into a
// pack stream written now, and returns the encoded-header record.
func (z *Writer) encodeHeader(hdr []byte) ([]byte, error) {
	pack := &countWriter{w: z.bw}
	var sink io.Writer = pack
	var enc *aesWriter
	if z.opt.EncryptHeader {
		var err error
		if enc, err = newAESWriter(pack, z.opt.Password); err != nil {
			return nil, err
		}
		sink = enc
	}
	compOut := &countWriter{w: sink}
	dict := uint32(1 << 16)
	for dict < uint32(len(hdr)) && dict < 1<<24 {
		dict <<= 1
	}
	lw, err := lzma.NewRawWriter(compOut, &lzma.WriterOptions{Level: 5, DictSize: dict}, false)
	if err != nil {
		return nil, err
	}
	if _, err := lw.Write(hdr); err != nil {
		return nil, err
	}
	if err := lw.Close(); err != nil {
		return nil, err
	}
	p := lw.Props()
	props := make([]byte, 5)
	props[0] = byte((p.PB*5+p.LP)*9 + p.LC)
	binary.LittleEndian.PutUint32(props[1:], p.DictSize)
	f := wfolder{
		coders:      []wcoder{{id: []byte{3, 1, 1}, props: props}},
		unpackSizes: []uint64{uint64(len(hdr))},
		crc:         crc32.ChecksumIEEE(hdr),
		hasCRC:      true,
	}
	if enc != nil {
		if err := enc.Close(); err != nil {
			return nil, err
		}
		f.coders = append(f.coders, wcoder{id: []byte{6, 0xf1, 7, 1}, props: enc.props})
		f.unpackSizes = append(f.unpackSizes, compOut.n)
	}
	f.packSize = pack.n
	f.reverse()
	packPos := z.pos
	z.pos += pack.n
	out := []byte{idEncodedHeader}
	return putStreamsInfo(out, packPos, []wfolder{f}, false), nil
}
