// Package extract unpacks archives into a directory safely: ZIP (with the
// methods and encryption of archive/zipx), 7z, tar, and tar or single
// files compressed with gzip, bzip2, xz, Zstandard or LZ4. The format is
// detected from the content.
//
// Nothing is written outside the destination: paths are checked with
// filepath.IsLocal and files are created through an os.Root, so ".."
// components, absolute paths and symlinks that point outside are refused.
// Symlinks are skipped unless Options.Symlinks is set, and then only ones
// that stay inside are created. Limits on total size and file count stop
// decompression bombs; they are on by default (DefaultMaxBytes,
// DefaultMaxFiles), and only a negative Options value turns one off.
//
// # Quick start
//
//	err := extract.File("out", "release.tar.gz", nil)
//	if err != nil {
//		log.Fatal(err)
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package extract

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/archive/sevenzip"
	"git.radon.win/radon/radgo/radlib/archive/zipx"
	"git.radon.win/radon/radgo/radlib/compress/lz4"
	"git.radon.win/radon/radgo/radlib/compress/xz"
	"git.radon.win/radon/radgo/radlib/compress/zstd"
)

// Default limits, used when Options.MaxBytes or Options.MaxFiles is zero
// (or when the Options pointer is nil).
const (
	DefaultMaxBytes int64 = 4 << 30 // bytes written in total: 4 GiB
	DefaultMaxFiles int   = 1 << 16 // entries: 65,536
)

// Options control extraction. A nil *Options and the zero value extract
// everything within DefaultMaxBytes and DefaultMaxFiles, never
// overwrite, and skip symlinks.
type Options struct {
	Password string // for encrypted ZIP and 7z archives
	// MaxBytes stops extraction with ErrTooLarge once more than this many
	// bytes of file data would be written in total; exactly MaxBytes is
	// allowed. It bounds bytes written, not decompression work: entries
	// OnEntry skips are still decompressed but are not charged. Zero
	// means DefaultMaxBytes; a negative value means no limit.
	MaxBytes int64
	// MaxFiles stops extraction with ErrTooMany at the entry after this
	// many. Archive entries count, including directories, links and
	// entries OnEntry skips; 7z anti-items, a single compressed file and
	// directories created implicitly for an entry's deep path do not
	// (one entry can create many). Zero means DefaultMaxFiles; a
	// negative value means no limit. For 7z it also bounds the entries
	// the archive's header may declare (anti-items included), checked
	// before any entry is read.
	MaxFiles  int
	Overwrite bool // replace existing files instead of failing
	Symlinks  bool // create symlinks that stay inside the destination
	// OnEntry, if set, is called before each entry with its cleaned
	// path; returning false skips it.
	OnEntry func(name string, mode fs.FileMode) bool
}

// The defaults newExtractor applies; tests lower them to stay small.
// Tests that change them must not call t.Parallel.
var (
	defaultMaxBytes = DefaultMaxBytes
	defaultMaxFiles = DefaultMaxFiles
)

// Errors.
var (
	ErrUnsafePath = errors.New("extract: entry path leaves the destination")
	ErrTooLarge   = errors.New("extract: archive exceeds the size limit")
	ErrTooMany    = errors.New("extract: archive exceeds the file count limit")
	ErrFormat     = errors.New("extract: unrecognized archive format")
)

// Format names what Detect found.
type Format string

// Formats.
const (
	Zip      Format = "zip"
	SevenZip Format = "7z"
	Tar      Format = "tar"
	Gzip     Format = "gzip"
	Bzip2    Format = "bzip2"
	XZ       Format = "xz"
	Zstd     Format = "zstd"
	LZ4      Format = "lz4"
	Unknown  Format = ""
)

// Detect identifies a format from the first bytes of a file (at least 262
// bytes for tar).
func Detect(b []byte) Format {
	switch {
	case bytes.HasPrefix(b, []byte("PK\x03\x04")), bytes.HasPrefix(b, []byte("PK\x05\x06")):
		return Zip
	case bytes.HasPrefix(b, []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C}):
		return SevenZip
	case bytes.HasPrefix(b, []byte{0x1F, 0x8B}):
		return Gzip
	case bytes.HasPrefix(b, []byte("BZh")):
		return Bzip2
	case bytes.HasPrefix(b, []byte{0xFD, '7', 'z', 'X', 'Z', 0}):
		return XZ
	case bytes.HasPrefix(b, []byte{0x28, 0xB5, 0x2F, 0xFD}):
		return Zstd
	case bytes.HasPrefix(b, []byte{0x04, 0x22, 0x4D, 0x18}):
		return LZ4
	case isTar(b):
		return Tar
	}
	return Unknown
}

func isTar(b []byte) bool {
	if len(b) < 512 {
		return len(b) >= 262 && string(b[257:262]) == "ustar"
	}
	if string(b[257:262]) == "ustar" {
		return true
	}
	// Old V7 tar: check the header checksum.
	var sum, sum2 int64
	for i, c := range b[:512] {
		if i >= 148 && i < 156 {
			c = ' '
		}
		sum += int64(c)
		sum2 += int64(int8(c))
	}
	field := strings.TrimRight(strings.TrimSpace(string(b[148:156])), "\x00 ")
	var v int64
	if _, err := fmt.Sscanf(field, "%o", &v); err != nil {
		return false
	}
	return v == sum || v == sum2
}

// File extracts the archive at src into the directory dst, creating it if
// needed.
func File(dst, src string, opt *Options) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	switch Detect(head) {
	case Zip:
		z, err := zip.NewReader(f, st.Size())
		if err != nil {
			return err
		}
		return extractZip(dst, z, opt)
	case SevenZip:
		z, err := sevenzip.NewReaderOptions(f, st.Size(), sevenZipOptions(opt))
		if errors.Is(err, sevenzip.ErrTooManyEntries) {
			return fmt.Errorf("%w: %w", ErrTooMany, err)
		}
		if errors.Is(err, sevenzip.ErrTooLarge) {
			return fmt.Errorf("%w: %w", ErrTooLarge, err)
		}
		if err != nil {
			return err
		}
		return extract7z(dst, z, opt)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	base := filepath.Base(src)
	return stream(dst, f, base, opt)
}

// Reader extracts a stream: tar, a compressed tar, or a single compressed
// file, which is written under name with its compression extension
// removed. ZIP and 7z need random access; use File for them.
func Reader(dst string, r io.Reader, name string, opt *Options) error {
	return stream(dst, r, name, opt)
}

// sevenZipOptions passes the password and the file limit to the 7z
// reader, so that a header declaring more entries than MaxFiles fails
// before the reader allocates for them.
func sevenZipOptions(o *Options) *sevenzip.ReaderOptions {
	so := &sevenzip.ReaderOptions{Password: passwordOf(o), MaxFiles: defaultMaxFiles}
	if o != nil && o.MaxFiles != 0 {
		so.MaxFiles = o.MaxFiles
	}
	return so
}

func passwordOf(o *Options) string {
	if o == nil {
		return ""
	}
	return o.Password
}

func stream(dst string, r io.Reader, name string, opt *Options) error {
	br := bufio.NewReaderSize(r, 64<<10)
	head, _ := br.Peek(512)
	var dec io.Reader
	ext := ""
	switch f := Detect(head); f {
	case Tar:
		return extractTar(dst, tar.NewReader(br), opt)
	case Gzip:
		z, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		dec, ext = z, ".gz"
	case Bzip2:
		dec, ext = bzip2.NewReader(br), ".bz2"
	case XZ:
		z, err := xz.NewReader(br)
		if err != nil {
			return err
		}
		dec, ext = z, ".xz"
	case Zstd:
		dec, ext = zstd.NewReader(br), ".zst"
	case LZ4:
		dec, ext = lz4.NewReader(br), ".lz4"
	case Zip, SevenZip:
		return fmt.Errorf("extract: %s needs random access; use File", f)
	default:
		return ErrFormat
	}
	dbr := bufio.NewReaderSize(dec, 64<<10)
	inner, _ := dbr.Peek(512)
	if Detect(inner) == Tar {
		return extractTar(dst, tar.NewReader(dbr), opt)
	}
	out := strings.TrimSuffix(name, ext)
	switch {
	case strings.HasSuffix(name, ".tgz"):
		out = strings.TrimSuffix(name, ".tgz") + ".tar"
	case out == name || out == "":
		out = name + ".out"
	}
	x, err := newExtractor(dst, opt)
	if err != nil {
		return err
	}
	defer x.root.Close()
	return x.file(path.Base(filepath.ToSlash(out)), 0o644, time.Time{}, dbr)
}

// extractor writes entries under one os.Root and enforces the limits.
type extractor struct {
	root    *os.Root
	dir     string
	opt     Options
	written int64
	count   int
}

func newExtractor(dst string, opt *Options) (*extractor, error) {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return nil, err
	}
	x := &extractor{root: root, dir: dst}
	if opt != nil {
		x.opt = *opt
	}
	// Zero limits fail closed: they mean the defaults, not unbounded.
	if x.opt.MaxBytes == 0 {
		x.opt.MaxBytes = defaultMaxBytes
	}
	if x.opt.MaxFiles == 0 {
		x.opt.MaxFiles = defaultMaxFiles
	}
	return x, nil
}

// clean validates an entry name and returns it in slash form.
func clean(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	trimmed := strings.TrimSuffix(name, "/")
	if trimmed == "" || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	c := path.Clean(trimmed)
	if !filepath.IsLocal(filepath.FromSlash(c)) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	return c, nil
}

func (x *extractor) admit(name string, mode fs.FileMode) (string, bool, error) {
	c, err := clean(name)
	if err != nil {
		return "", false, err
	}
	x.count++
	if x.opt.MaxFiles > 0 && x.count > x.opt.MaxFiles {
		return "", false, ErrTooMany
	}
	if x.opt.OnEntry != nil && !x.opt.OnEntry(c, mode) {
		return "", false, nil
	}
	return c, true, nil
}

func (x *extractor) mkdirAll(name string) error {
	if name == "." || name == "" {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(name, "/") {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		err := x.root.Mkdir(cur, 0o755)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err != nil {
			st, serr := x.root.Lstat(cur)
			if serr != nil {
				return serr
			}
			if !st.IsDir() && st.Mode()&fs.ModeSymlink == 0 {
				return fmt.Errorf("extract: %s exists and is not a directory", cur)
			}
		}
	}
	return nil
}

type limitWriter struct {
	w io.Writer
	x *extractor
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.x.opt.MaxBytes > 0 && l.x.written+int64(len(p)) > l.x.opt.MaxBytes {
		return 0, ErrTooLarge
	}
	n, err := l.w.Write(p)
	l.x.written += int64(n)
	return n, err
}

func (x *extractor) file(name string, mode fs.FileMode, mtime time.Time, r io.Reader) error {
	if err := x.mkdirAll(path.Dir(name)); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if x.opt.Overwrite {
		if st, err := x.root.Lstat(name); err == nil && !st.Mode().IsRegular() {
			if err := x.root.Remove(name); err != nil {
				return err
			}
		}
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := x.root.OpenFile(name, flags, mode.Perm()&0o777|0o200)
	if err != nil {
		return err
	}
	_, err = io.Copy(&limitWriter{f, x}, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("extract: %s: %w", name, err)
	}
	if !mtime.IsZero() {
		os.Chtimes(filepath.Join(x.dir, filepath.FromSlash(name)), mtime, mtime)
	}
	return nil
}

// symlink creates name -> target if the link and everything it can reach
// stay inside the destination.
func (x *extractor) symlink(name, target string) error {
	if !x.opt.Symlinks {
		return nil
	}
	t := strings.ReplaceAll(target, "\\", "/")
	if t == "" || strings.HasPrefix(t, "/") || !filepath.IsLocal(filepath.FromSlash(path.Join(path.Dir(name), t))) {
		return fmt.Errorf("%w: symlink %s -> %s", ErrUnsafePath, name, target)
	}
	// ".." may only lead the target. After a named component the real
	// location can differ from the lexical one (the component may be a
	// link that points upward), so "a/b/up/.." could leave the destination
	// although it cleans to "a/b".
	down := false
	for _, part := range strings.Split(t, "/") {
		if part == ".." && down {
			return fmt.Errorf("%w: symlink %s -> %s", ErrUnsafePath, name, target)
		}
		if part != "" && part != "." && part != ".." {
			down = true
		}
	}
	if err := x.mkdirAll(path.Dir(name)); err != nil {
		return err
	}
	// No parent may itself be a symlink: the lexical check above assumes
	// the link lives where its name says.
	cur := ""
	for _, part := range strings.Split(path.Dir(name), "/") {
		if part == "." {
			break
		}
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		if st, err := x.root.Lstat(cur); err != nil || st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %s under another symlink", ErrUnsafePath, name)
		}
	}
	p := filepath.Join(x.dir, filepath.FromSlash(name))
	if x.opt.Overwrite {
		x.root.Remove(name)
	}
	return os.Symlink(filepath.FromSlash(t), p)
}

func extractTar(dst string, tr *tar.Reader, opt *Options) error {
	x, err := newExtractor(dst, opt)
	if err != nil {
		return err
	}
	defer x.root.Close()
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		mode := h.FileInfo().Mode()
		name, ok, err := x.admit(h.Name, mode)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = x.mkdirAll(name)
		case tar.TypeReg, tar.TypeRegA, tar.TypeGNUSparse:
			err = x.file(name, mode, h.ModTime, tr)
		case tar.TypeSymlink:
			err = x.symlink(name, h.Linkname)
		case tar.TypeLink:
			err = x.hardlink(name, h.Linkname, mode, h.ModTime)
		default:
			// Devices, FIFOs and the like are skipped.
		}
		if err != nil {
			return err
		}
	}
}

// hardlink copies an already extracted file rather than linking, so a
// later write to one cannot change the other through the archive.
func (x *extractor) hardlink(name, target string, mode fs.FileMode, mtime time.Time) error {
	t, err := clean(target)
	if err != nil {
		return err
	}
	src, err := x.root.Open(t)
	if err != nil {
		return fmt.Errorf("extract: hard link %s -> %s: %w", name, target, err)
	}
	defer src.Close()
	if st, err := src.Stat(); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("extract: hard link %s -> %s: not a regular file", name, target)
	}
	return x.file(name, mode, mtime, src)
}

func extractZip(dst string, z *zip.Reader, opt *Options) error {
	x, err := newExtractor(dst, opt)
	if err != nil {
		return err
	}
	defer x.root.Close()
	for _, f := range z.File {
		mode := f.Mode()
		name, ok, err := x.admit(f.Name, mode)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if strings.HasSuffix(f.Name, "/") || mode.IsDir() {
			if err := x.mkdirAll(name); err != nil {
				return err
			}
			continue
		}
		rc, err := zipx.Open(f, x.opt.Password)
		if err != nil {
			return fmt.Errorf("extract: %s: %w", name, err)
		}
		if mode&fs.ModeSymlink != 0 {
			t, err := io.ReadAll(io.LimitReader(rc, 4096))
			rc.Close()
			if err != nil {
				return err
			}
			if err := x.symlink(name, string(t)); err != nil {
				return err
			}
			continue
		}
		err = x.file(name, mode, f.Modified, rc)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extract7z(dst string, z *sevenzip.Reader, opt *Options) error {
	x, err := newExtractor(dst, opt)
	if err != nil {
		return err
	}
	defer x.root.Close()
	for _, f := range z.File {
		if f.IsAnti {
			continue
		}
		mode := f.Mode()
		name, ok, err := x.admit(f.Name, mode)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if f.IsDir {
			if err := x.mkdirAll(name); err != nil {
				return err
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("extract: %s: %w", name, err)
		}
		if mode&fs.ModeSymlink != 0 {
			t, err := io.ReadAll(io.LimitReader(rc, 4096))
			if err != nil {
				return err
			}
			if err := x.symlink(name, string(t)); err != nil {
				return err
			}
			continue
		}
		if err := x.file(name, mode, f.Modified, rc); err != nil {
			return err
		}
	}
	return nil
}
