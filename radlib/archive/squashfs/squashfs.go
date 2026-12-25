// Package squashfs writes SquashFS 4.0 file system images, the format of
// AppImages, Snap packages and many live and embedded systems. Images
// follow the on-disk format the Linux kernel, squashfuse and the AppImage
// runtime read; the tests check them with unsquashfs.
//
// Write builds an image from any fs.FS (directories, regular files and,
// when the file system can read links, symlinks); WriteDir builds one
// from a directory on disk, symlinks included:
//
//	f, _ := os.Create("app.squashfs")
//	err := squashfs.WriteDir(f, "AppDir", &squashfs.Options{Compression: squashfs.Zstd})
//
// Every file is owned by root (uid and gid 0), as `mksquashfs -all-root`
// does; permissions are kept. Data is compressed in 128 KiB blocks with
// zlib ("gzip") or Zstandard; a block that does not shrink is stored as
// is. Fragments (packing small file tails together), extended
// attributes, hard links, device files and the NFS export table are not
// written; reading images is not supported yet.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package squashfs

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/compress/zstd"
)

// Compression selects the compressor.
type Compression int

// Compressors. Gzip is zlib (what SquashFS calls gzip); Zstd gives
// smaller images that decompress faster and is what appimagetool uses.
const (
	Gzip Compression = 1
	Zstd Compression = 6
)

// Options configure Write. The zero value uses Zstd, 128 KiB blocks and
// each file's own modification time.
type Options struct {
	Compression Compression
	// BlockSize is a power of two from 4 KiB to 1 MiB; 0 means 128 KiB.
	BlockSize int
	// Level is the compression level (zlib 1-9, zstd 1-22); 0 means the
	// compressor's default (zlib 9, zstd 15, as mksquashfs uses).
	Level int
	// ModTime, if set, is used for every file and the image itself, for
	// reproducible builds.
	ModTime time.Time
}

const (
	magic        = 0x73717368
	metaBlock    = 8192
	maxName      = 256  // SQUASHFS_NAME_LEN
	maxLink      = 4096 // the kernel rejects longer symlinks (PAGE_SIZE)
	noTable      = ^uint64(0)
	flagNoFrags  = 0x0010
	flagNoXattrs = 0x0200

	typeDir     = 1
	typeFile    = 2
	typeSymlink = 3
	typeLDir    = 8
	typeLFile   = 9
)

// node is one file system object.
type node struct {
	name     string
	mode     fs.FileMode
	mtime    uint32
	ino      uint32
	children []*node
	target   string   // symlink
	size     uint64   // file
	start    uint64   // file: offset of its first data block in the image
	blocks   []uint32 // file: on-disk block sizes
	ref      uint64   // inode reference, once written
	parent   *node
}

// ReadLinkFS is implemented by file systems that can report symlinks
// (os.DirFS from Go 1.25 does). Write stores symlinks only from such
// file systems; others' symlinks are followed.
type ReadLinkFS interface {
	fs.FS
	// ReadLink returns the target of the symlink name, as it is stored,
	// with forward slashes.
	ReadLink(name string) (string, error)
	// Lstat is fs.Stat, but describes a symlink itself, not its target.
	Lstat(name string) (fs.FileInfo, error)
}

type dirFS struct {
	fs.FS
	dir string
}

// ReadLink returns the target with forward slashes: on Windows os.Symlink
// stores "a/b" as "a\b", which would name nothing in a Unix image.
func (d dirFS) ReadLink(name string) (string, error) {
	t, err := os.Readlink(path.Join(d.dir, name))
	return filepath.ToSlash(t), err
}

func (d dirFS) Lstat(name string) (fs.FileInfo, error) {
	return os.Lstat(path.Join(d.dir, name))
}

// WriteDir writes an image of the directory dir, symlinks included, to w,
// as Write does. Symlinks inside dir are stored as links; dir itself may
// be a symlink to a directory and is followed. Modes come from the disk:
// on Windows, which has no Unix permissions, that is 0666 (0444 if
// read-only) for every file, so nothing in the image is executable; to
// choose modes, call Write with an fs.FS whose Stat and Lstat report them.
func WriteDir(w io.WriteSeeker, dir string, opt *Options) error {
	return Write(w, dirFS{os.DirFS(dir), dir}, opt)
}

type writer struct {
	w      io.WriteSeeker
	base   int64
	pos    uint64 // bytes written after base
	opt    Options
	comp   func([]byte) ([]byte, error)
	inodes uint32
}

// Write writes an image of fsys to w, starting at w's current offset (so
// it can follow other data, as in an AppImage), and leaves w positioned
// at the end of the image. The root "." must be a directory (a symlink
// root is followed). Write returns an error, with the image incomplete,
// for a name longer than 256 bytes, a symlink target longer than 4096
// bytes, a file type other than directory, regular file or symlink, an
// invalid Options value, or any error from fsys or w. Write does not
// keep fsys or w after it returns; it is safe to call concurrently with
// different writers.
func Write(w io.WriteSeeker, fsys fs.FS, opt *Options) error {
	o := Options{}
	if opt != nil {
		o = *opt
	}
	if o.Compression == 0 {
		o.Compression = Zstd
	}
	if o.BlockSize == 0 {
		o.BlockSize = 128 << 10
	}
	if o.BlockSize < 4<<10 || o.BlockSize > 1<<20 || o.BlockSize&(o.BlockSize-1) != 0 {
		return errors.New("squashfs: block size must be a power of two from 4 KiB to 1 MiB")
	}
	base, err := w.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	wr := &writer{w: w, base: base, opt: o}
	switch o.Compression {
	case Gzip:
		level := o.Level
		if level == 0 {
			level = 9
		}
		wr.comp = func(b []byte) ([]byte, error) {
			var buf bytes.Buffer
			zw, err := zlib.NewWriterLevel(&buf, level)
			if err != nil {
				return nil, err
			}
			zw.Write(b)
			if err := zw.Close(); err != nil {
				return nil, err
			}
			return buf.Bytes(), nil
		}
	case Zstd:
		level := o.Level
		if level == 0 {
			level = 15
		}
		wr.comp = func(b []byte) ([]byte, error) {
			return zstd.Encode(b, &zstd.WriterOptions{Level: level, NoChecksum: true})
		}
	default:
		return fmt.Errorf("squashfs: unsupported compression %d", o.Compression)
	}
	// Superblock placeholder.
	if err := wr.write(make([]byte, 96)); err != nil {
		return err
	}
	root, err := wr.walk(fsys, ".", "", nil)
	if err != nil {
		return err
	}
	return wr.finish(root)
}

func (wr *writer) write(b []byte) error {
	_, err := wr.w.Write(b)
	wr.pos += uint64(len(b))
	return err
}

func (wr *writer) mtime(t time.Time) uint32 {
	if !wr.opt.ModTime.IsZero() {
		t = wr.opt.ModTime
	}
	u := t.Unix()
	if u < 0 {
		return 0
	}
	if u > 1<<32-1 {
		return 1<<32 - 1
	}
	return uint32(u)
}

// walk reads the tree in directory order, writing file data as it goes.
func (wr *writer) walk(fsys fs.FS, name, base string, parent *node) (*node, error) {
	var info fs.FileInfo
	var err error
	rl, canLink := fsys.(ReadLinkFS)
	// The root is followed even if it is a symlink: it must be a directory.
	if canLink && parent != nil {
		info, err = rl.Lstat(name)
	} else {
		info, err = fs.Stat(fsys, name)
	}
	if err == nil && parent == nil && !info.IsDir() {
		return nil, fmt.Errorf("squashfs: %s is not a directory", name)
	}
	if err != nil {
		return nil, err
	}
	wr.inodes++
	n := &node{name: base, mode: info.Mode(), mtime: wr.mtime(info.ModTime()), ino: wr.inodes, parent: parent}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		if !canLink {
			return nil, fmt.Errorf("squashfs: %s: cannot read symlink", name)
		}
		if n.target, err = rl.ReadLink(name); err != nil {
			return nil, err
		}
		if len(n.target) > maxLink {
			return nil, fmt.Errorf("squashfs: %s: symlink target longer than %d bytes", name, maxLink)
		}
	case info.IsDir():
		ents, err := fs.ReadDir(fsys, name) // sorted by name, as SquashFS needs
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			if len(e.Name()) > maxName {
				return nil, fmt.Errorf("squashfs: %s: name longer than %d bytes", path.Join(name, e.Name()), maxName)
			}
			c, err := wr.walk(fsys, path.Join(name, e.Name()), e.Name(), n)
			if err != nil {
				return nil, err
			}
			n.children = append(n.children, c)
		}
	case info.Mode().IsRegular():
		if err := wr.file(fsys, name, n); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("squashfs: %s: unsupported file type %v", name, info.Mode().Type())
	}
	return n, nil
}

func (wr *writer) file(fsys fs.FS, name string, n *node) error {
	f, err := fsys.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	n.start = wr.pos
	buf := make([]byte, wr.opt.BlockSize)
	for {
		k, err := io.ReadFull(f, buf)
		if k > 0 {
			n.size += uint64(k)
			c, cerr := wr.comp(buf[:k])
			if cerr != nil {
				return cerr
			}
			size := uint32(len(c))
			if len(c) >= k {
				c, size = buf[:k], uint32(k)|1<<24 // stored uncompressed
			}
			if err := wr.write(c); err != nil {
				return err
			}
			n.blocks = append(n.blocks, size)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// meta builds a metadata table: 8 KiB blocks, each compressed if that
// helps, with a two-byte header.
type meta struct {
	out  bytes.Buffer // finished blocks
	cur  []byte
	comp func([]byte) ([]byte, error)
	err  error
}

// pos returns the reference of the next byte: block start << 16 | offset.
func (m *meta) pos() uint64 { return uint64(m.out.Len())<<16 | uint64(len(m.cur)) }

func (m *meta) write(b []byte) {
	for len(b) > 0 {
		k := min(len(b), metaBlock-len(m.cur))
		m.cur = append(m.cur, b[:k]...)
		b = b[k:]
		if len(m.cur) == metaBlock {
			m.flush()
		}
	}
}

func (m *meta) flush() {
	if len(m.cur) == 0 {
		return
	}
	c, err := m.comp(m.cur)
	if err != nil && m.err == nil {
		m.err = err
	}
	hdr := uint16(len(c))
	if err != nil || len(c) >= len(m.cur) {
		c, hdr = m.cur, uint16(len(m.cur))|0x8000
	}
	binary.Write(&m.out, binary.LittleEndian, hdr)
	m.out.Write(c)
	m.cur = m.cur[:0]
}

func (wr *writer) finish(root *node) error {
	inodes := &meta{comp: wr.comp}
	dirs := &meta{comp: wr.comp}
	if err := wr.inode(root, inodes, dirs); err != nil {
		return err
	}
	inodes.flush()
	dirs.flush()
	ids := &meta{comp: wr.comp}
	ids.write([]byte{0, 0, 0, 0}) // uid/gid 0
	ids.flush()
	for _, m := range []*meta{inodes, dirs, ids} {
		if m.err != nil {
			return m.err
		}
	}
	inodeStart := wr.pos
	if err := wr.write(inodes.out.Bytes()); err != nil {
		return err
	}
	dirStart := wr.pos
	if err := wr.write(dirs.out.Bytes()); err != nil {
		return err
	}
	idBlock := wr.pos
	if err := wr.write(ids.out.Bytes()); err != nil {
		return err
	}
	idStart := wr.pos
	if err := wr.write(binary.LittleEndian.AppendUint64(nil, idBlock)); err != nil {
		return err
	}
	used := wr.pos
	if pad := (4096 - used%4096) % 4096; pad > 0 {
		if err := wr.write(make([]byte, pad)); err != nil {
			return err
		}
	}
	end := wr.pos

	sb := make([]byte, 0, 96)
	le := binary.LittleEndian
	mtime := wr.mtime(time.Now())
	blockLog := 0
	for 1<<blockLog < wr.opt.BlockSize {
		blockLog++
	}
	sb = le.AppendUint32(sb, magic)
	sb = le.AppendUint32(sb, wr.inodes)
	sb = le.AppendUint32(sb, mtime)
	sb = le.AppendUint32(sb, uint32(wr.opt.BlockSize))
	sb = le.AppendUint32(sb, 0) // fragments
	sb = le.AppendUint16(sb, uint16(wr.opt.Compression))
	sb = le.AppendUint16(sb, uint16(blockLog))
	sb = le.AppendUint16(sb, flagNoFrags|flagNoXattrs)
	sb = le.AppendUint16(sb, 1) // ids
	sb = le.AppendUint16(sb, 4)
	sb = le.AppendUint16(sb, 0)
	sb = le.AppendUint64(sb, root.ref)
	sb = le.AppendUint64(sb, used)
	sb = le.AppendUint64(sb, idStart)
	sb = le.AppendUint64(sb, noTable) // xattrs
	sb = le.AppendUint64(sb, inodeStart)
	sb = le.AppendUint64(sb, dirStart)
	sb = le.AppendUint64(sb, noTable) // fragments
	sb = le.AppendUint64(sb, noTable) // export
	if _, err := wr.w.Seek(wr.base, io.SeekStart); err != nil {
		return err
	}
	if _, err := wr.w.Write(sb); err != nil {
		return err
	}
	_, err := wr.w.Seek(wr.base+int64(end), io.SeekStart)
	return err
}

func basicType(n *node) uint16 {
	switch {
	case n.mode.IsDir():
		return typeDir
	case n.mode&fs.ModeSymlink != 0:
		return typeSymlink
	}
	return typeFile
}

// perm converts fs.FileMode permission bits to Unix mode bits.
func perm(m fs.FileMode) uint16 {
	p := uint16(m.Perm())
	if m&fs.ModeSetuid != 0 {
		p |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		p |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		p |= 0o1000
	}
	return p
}

// inode writes n's inode after those of its children (and, for a
// directory, its listing), so every reference is known when needed.
func (wr *writer) inode(n *node, inodes, dirs *meta) error {
	le := binary.LittleEndian
	for _, c := range n.children {
		if err := wr.inode(c, inodes, dirs); err != nil {
			return err
		}
	}
	hdr := func(t uint16) []byte {
		b := make([]byte, 0, 64)
		b = le.AppendUint16(b, t)
		b = le.AppendUint16(b, perm(n.mode))
		b = le.AppendUint16(b, 0) // uid index
		b = le.AppendUint16(b, 0) // gid index
		b = le.AppendUint32(b, n.mtime)
		return le.AppendUint32(b, n.ino)
	}
	var b []byte
	switch basicType(n) {
	case typeSymlink:
		b = hdr(typeSymlink)
		b = le.AppendUint32(b, 1)
		b = le.AppendUint32(b, uint32(len(n.target)))
		b = append(b, n.target...)
	case typeFile:
		if n.start > 1<<32-1 || n.size > 1<<32-1 {
			b = hdr(typeLFile)
			b = le.AppendUint64(b, n.start)
			b = le.AppendUint64(b, n.size)
			b = le.AppendUint64(b, 0)          // sparse bytes
			b = le.AppendUint32(b, 1)          // nlink
			b = le.AppendUint32(b, ^uint32(0)) // no fragment
			b = le.AppendUint32(b, 0)
			b = le.AppendUint32(b, ^uint32(0)) // no xattrs
		} else {
			b = hdr(typeFile)
			b = le.AppendUint32(b, uint32(n.start))
			b = le.AppendUint32(b, ^uint32(0)) // no fragment
			b = le.AppendUint32(b, 0)
			b = le.AppendUint32(b, uint32(n.size))
		}
		for _, s := range n.blocks {
			b = le.AppendUint32(b, s)
		}
	case typeDir:
		listing := dirs.pos()
		size := wr.listing(n, dirs) + 3 // SquashFS counts 3 bytes for . and ..
		parent := wr.inodes + 1         // the root's parent, as mksquashfs writes
		if n.parent != nil {
			parent = n.parent.ino
		}
		nlink := uint32(2)
		for _, c := range n.children {
			if c.mode.IsDir() {
				nlink++
			}
		}
		if size <= 0xffff {
			b = hdr(typeDir)
			b = le.AppendUint32(b, uint32(listing>>16))
			b = le.AppendUint32(b, nlink)
			b = le.AppendUint16(b, uint16(size))
			b = le.AppendUint16(b, uint16(listing&0xffff))
			b = le.AppendUint32(b, parent)
		} else {
			b = hdr(typeLDir)
			b = le.AppendUint32(b, nlink)
			b = le.AppendUint32(b, uint32(size))
			b = le.AppendUint32(b, uint32(listing>>16))
			b = le.AppendUint32(b, parent)
			b = le.AppendUint16(b, 0) // no index
			b = le.AppendUint16(b, uint16(listing&0xffff))
			b = le.AppendUint32(b, ^uint32(0)) // no xattrs
		}
	}
	n.ref = inodes.pos()
	inodes.write(b)
	return nil
}

// listing writes a directory's entries and returns their size. A header
// covers up to 256 entries whose inodes start in one metadata block and
// whose inode numbers are within int16 of the header's.
func (wr *writer) listing(n *node, dirs *meta) int {
	le := binary.LittleEndian
	total := 0
	for i := 0; i < len(n.children); {
		first := n.children[i]
		blk := first.ref >> 16
		j := i
		for j < len(n.children) && j-i < 256 {
			c := n.children[j]
			d := int64(c.ino) - int64(first.ino)
			if c.ref>>16 != blk || d < -32768 || d > 32767 {
				break
			}
			j++
		}
		h := make([]byte, 0, 12)
		h = le.AppendUint32(h, uint32(j-i-1))
		h = le.AppendUint32(h, uint32(blk))
		h = le.AppendUint32(h, first.ino)
		dirs.write(h)
		total += len(h)
		for _, c := range n.children[i:j] {
			e := make([]byte, 0, 8+len(c.name))
			e = le.AppendUint16(e, uint16(c.ref&0xffff))
			e = le.AppendUint16(e, uint16(int16(int64(c.ino)-int64(first.ino))))
			e = le.AppendUint16(e, basicType(c))
			e = le.AppendUint16(e, uint16(len(c.name)-1))
			e = append(e, c.name...)
			dirs.write(e)
			total += len(e)
		}
		i = j
	}
	return total
}
