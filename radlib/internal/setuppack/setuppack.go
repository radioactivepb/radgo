// Package setuppack is the payload of a Windows setup program: a zip of
// the files to install, and a manifest, placed after the end of a PE
// program. app/build writes it (Append) and the setup program reads it
// from its own file (Open). It is pure, so it builds and is tested on
// every system.
//
// The layout is: the PE image as it is, zeros up to a multiple of 8
// bytes, a header (16 bytes of magic, the zip's length as a
// little-endian uint64, the zip's SHA-256), the zip, and zeros up to a
// multiple of 8 bytes. Open finds the header from the PE section table,
// not from the end of the file, because an Authenticode signature is
// appended behind everything when the setup program is signed: it covers
// the payload and does not move it.
//
// A setup program for all users holds the zip inside its image instead
// (Write, OpenZip): it runs with administrator rights, and a user could put
// another file at its path while it runs.
//
// The SHA-256 finds a damaged or cut download. It does not show who made
// the file: that is the signature's job.
package setuppack

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/appid"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/winname"
)

// Manifest says what a setup program installs. It is the zip's first
// entry, "setup.json".
type Manifest struct {
	Format    int    `json:"format"` // 1
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Publisher string `json:"publisher"`
	Summary   string `json:"summary"`
	Homepage  string `json:"homepage"`
	// Types are the URL schemes and file types to register.
	Types assoc.Types `json:"types"`
	// Program is the slash path, among the payload's files, of the
	// program to install.
	Program string `json:"program"`
	// Uninstaller is the slash path of the file that "Installed apps"
	// runs, or "" for the program itself.
	Uninstaller string `json:"uninstaller"`
	// FileVersion says that the program file states Version as its
	// ProductVersion, so the setup program can compare with an installed
	// one that updated itself.
	FileVersion bool `json:"fileVersion,omitempty"`
}

// File is one file to pack.
type File struct {
	Name string // slash path in the install folder
	Path string // where it is on disk
}

// Payload is what Open read.
type Payload struct {
	Manifest Manifest
	// Files are the files to install. They are read from the
	// io.ReaderAt given to Open, which must stay open meanwhile.
	Files fs.FS
}

// Errors.
var (
	// ErrNoPayload means the file is not a setup program with a payload:
	// an uninstaller, or any other file.
	ErrNoPayload = errors.New("setuppack: no payload")
	// ErrDamaged means there is a payload but it cannot be used: cut,
	// changed or not what Append writes.
	ErrDamaged = errors.New("setuppack: the setup file is damaged")
)

const (
	format      = 1
	magic       = "radlib-setup-v1\x00"
	headerSize  = len(magic) + 8 + sha256.Size
	manifest    = "setup.json"
	prefix      = "files/"
	maxManifest = 1 << 20
	// app/install records each file it writes, and its record holds this
	// many (maxRecord there): 10,000 and the two programs.
	maxFiles = 10002
	// Windows starts no program over 4 GiB, and signtool wants less.
	maxSetup = 2 << 30
)

// Append writes dst: the program in the file stub, followed by m and
// files. stub must be a PE program with nothing after its last section
// and no signature. The files are packed in the order of their names and
// all get the time mtime, so the same input gives the same bytes. dst is
// written beside itself and renamed, so it is never left half written.
func Append(dst string, stub string, m *Manifest, files []File, mtime time.Time) (err error) {
	files, mj, err := prepare(m, files)
	if err != nil {
		return err
	}

	in, err := os.Open(stub)
	if err != nil {
		return fmt.Errorf("setuppack: %w", err)
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return fmt.Errorf("setuppack: %w", err)
	}
	size := fi.Size()
	pe, err := readPE(in, size)
	switch {
	case err != nil:
		return fmt.Errorf("setuppack: %s: %w", stub, err)
	case pe.signed:
		return fmt.Errorf("setuppack: %s is signed already; sign the finished setup program instead", stub)
	case pe.end != size:
		return fmt.Errorf("setuppack: %s does not end with its last section", stub)
	}

	out, err := os.CreateTemp(filepath.Dir(dst), ".setup-*")
	if err != nil {
		return fmt.Errorf("setuppack: %w", err)
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(out.Name())
			err = fmt.Errorf("setuppack: writing %s: %w", dst, err)
		}
	}()
	if _, err := io.CopyN(out, in, size); err != nil {
		return err
	}
	head := round8(size)
	// The header is written last, when the zip's length and hash are known.
	if _, err := out.Write(make([]byte, head-size+int64(headerSize))); err != nil {
		return err
	}
	w := &hashWriter{w: out, h: sha256.New()}
	if err := writeZip(w, mj, files, mtime); err != nil {
		return err
	}
	if _, err := out.Write(make([]byte, round8(w.n)-w.n)); err != nil {
		return err
	}
	hdr := binary.LittleEndian.AppendUint64([]byte(magic), uint64(w.n))
	hdr = w.h.Sum(hdr)
	if n := head + int64(headerSize) + round8(w.n); n > maxSetup {
		return fmt.Errorf("the setup program would be %d MiB; the limit is %d MiB, as Windows does not start much larger programs", n>>20, int64(maxSetup>>20))
	}
	if _, err := out.WriteAt(hdr, head); err != nil {
		return err
	}
	if err := out.Chmod(0o755); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), dst)
}

// Write writes m and files as the zip that OpenZip reads, for a setup
// program that holds its payload inside itself. The bytes depend on
// nothing else, as for Append.
func Write(w io.Writer, m *Manifest, files []File, mtime time.Time) error {
	files, mj, err := prepare(m, files)
	if err != nil {
		return err
	}
	if err := writeZip(w, mj, files, mtime); err != nil {
		return fmt.Errorf("setuppack: %w", err)
	}
	return nil
}

// prepare checks m and files, and returns the files in the order of their
// names and the manifest as it is packed.
func prepare(m *Manifest, files []File) ([]File, []byte, error) {
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Name, b.Name) })
	if len(files) > maxFiles {
		return nil, nil, fmt.Errorf("setuppack: %d files, the limit is %d", len(files), maxFiles)
	}
	var set winname.Set
	names := make(map[string]bool, len(files))
	for _, f := range files {
		if err := set.Add(f.Name, false); err != nil {
			return nil, nil, fmt.Errorf("setuppack: %w", err)
		}
		names[f.Name] = true
	}
	if err := m.check(names); err != nil {
		return nil, nil, fmt.Errorf("setuppack: %w", err)
	}
	mj, err := json.Marshal(m)
	if err != nil {
		return nil, nil, fmt.Errorf("setuppack: %w", err)
	}
	if len(mj) > maxManifest {
		return nil, nil, fmt.Errorf("setuppack: the manifest is larger than %d bytes", maxManifest)
	}
	return files, mj, nil
}

// hashWriter hashes and counts what goes through it.
type hashWriter struct {
	w io.Writer
	h hash.Hash
	n int64
}

func (w *hashWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.h.Write(p[:n])
	w.n += int64(n)
	return n, err
}

func writeZip(w io.Writer, mj []byte, files []File, mtime time.Time) error {
	zw := zip.NewWriter(w)
	create := func(name string) (io.Writer, error) {
		// UTC, so the bytes do not depend on the time zone.
		return zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: mtime.UTC()})
	}
	mw, err := create(manifest)
	if err != nil {
		return err
	}
	if _, err := mw.Write(mj); err != nil {
		return err
	}
	for _, f := range files {
		// Before the open: a FIFO would block it.
		if fi, err := os.Stat(f.Path); err != nil {
			return err
		} else if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", f.Path)
		}
		fw, err := create(prefix + f.Name)
		if err != nil {
			return err
		}
		src, err := os.Open(f.Path)
		if err != nil {
			return err
		}
		_, err = io.Copy(fw, src)
		src.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// check applies what Append and Open require of a manifest. names are the
// payload's files.
func (m *Manifest) check(names map[string]bool) error {
	switch {
	case m.Format != format:
		return fmt.Errorf("manifest format %d, want %d", m.Format, format)
	case !names[m.Program]:
		return fmt.Errorf("the program %q is not one of the files", m.Program)
	case m.Uninstaller != "" && !names[m.Uninstaller]:
		return fmt.Errorf("the uninstaller %q is not one of the files", m.Uninstaller)
	case m.Uninstaller == m.Program:
		return fmt.Errorf("the uninstaller %q is the program", m.Uninstaller)
	}
	// The window shows these before app/install checks them.
	if err := appid.ID(m.ID); err != nil {
		return fmt.Errorf("the ID %q: %w", m.ID, err)
	}
	if err := appid.Name(m.Name); err != nil {
		return fmt.Errorf("the name %q: %w", m.Name, err)
	}
	for _, s := range []string{m.Name, m.Version, m.Publisher} {
		if appid.Reorders(s) {
			return fmt.Errorf("%q has a control character that reorders text", s)
		}
	}
	for _, s := range []string{m.Version, m.Publisher, m.Summary, m.Homepage} {
		if err := appid.Text(s); err != nil {
			return fmt.Errorf("%.80q %w", s, err)
		}
	}
	return nil
}

// Open reads the payload of the setup program in r, which is size bytes
// long, and checks it. It returns ErrNoPayload when there is none and an
// error matching ErrDamaged when the payload is cut, changed or not as
// Append writes it.
func Open(r io.ReaderAt, size int64) (*Payload, error) {
	pe, err := readPE(r, size)
	if errors.Is(err, errNotPE) {
		return nil, ErrNoPayload
	}
	if err != nil {
		return nil, err
	}
	if pe.end > size {
		return nil, fmt.Errorf("%w: the program is cut short", ErrDamaged)
	}
	head := round8(pe.end)
	// A signature does not cover its own table. What lies in there is not
	// the signer's, so it is no payload: else anybody could give a signed
	// setup program or uninstall.exe files of their own.
	if pe.signed {
		size = min(size, pe.cert)
	}
	if head >= size {
		return nil, ErrNoPayload
	}
	hdr := make([]byte, min(int64(headerSize), size-head))
	if err := readAt(r, hdr, head); err != nil {
		return nil, err
	}
	n := min(len(hdr), len(magic))
	if string(hdr[:n]) != magic[:n] {
		return nil, ErrNoPayload
	}
	if len(hdr) < headerSize {
		return nil, fmt.Errorf("%w: cut short", ErrDamaged)
	}
	zipLen := binary.LittleEndian.Uint64(hdr[len(magic):])
	start := head + int64(headerSize)
	if zipLen > uint64(size-start) {
		return nil, fmt.Errorf("%w: cut short", ErrDamaged)
	}
	sec := io.NewSectionReader(r, start, int64(zipLen))
	h := sha256.New()
	if got, err := io.Copy(h, sec); err != nil {
		return nil, err
	} else if got != int64(zipLen) {
		return nil, fmt.Errorf("%w: cut short", ErrDamaged)
	}
	if !bytes.Equal(h.Sum(nil), hdr[len(magic)+8:]) {
		return nil, fmt.Errorf("%w: the checksum does not match", ErrDamaged)
	}
	p, err := readZip(sec, int64(zipLen))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	return p, nil
}

// OpenZip reads and checks what Write wrote. An error matches ErrDamaged. The
// zip's own checksums find damage in a file when it is read.
func OpenZip(r io.ReaderAt, size int64) (*Payload, error) {
	p, err := readZip(r, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	return p, nil
}

func readZip(r io.ReaderAt, size int64) (*Payload, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	if len(zr.File) == 0 || zr.File[0].Name != manifest {
		return nil, errors.New("no manifest")
	}
	if len(zr.File) > maxFiles+1 {
		return nil, errors.New("too many files")
	}
	var set winname.Set
	names := make(map[string]bool, len(zr.File))
	packed := uint64(0)
	for i, f := range zr.File {
		// Deflate cannot grow data more than 1032 times, so a larger
		// declared size is a lie, which a reader might allocate for. The
		// packed sizes together must fit in the zip, so entries cannot
		// share their data to unpack it many times.
		switch {
		case f.Flags&1 != 0:
			return nil, fmt.Errorf("%q is encrypted", f.Name)
		case !f.Mode().IsRegular():
			return nil, fmt.Errorf("%q is not a regular file", f.Name)
		case f.Method != zip.Deflate:
			return nil, fmt.Errorf("%q is not deflated", f.Name)
		case f.CompressedSize64 > uint64(size)-packed:
			return nil, fmt.Errorf("%q: impossible size", f.Name)
		case f.UncompressedSize64 > f.CompressedSize64*1032:
			return nil, fmt.Errorf("%q: impossible size", f.Name)
		}
		packed += f.CompressedSize64
		if i == 0 {
			continue
		}
		name, ok := strings.CutPrefix(f.Name, prefix)
		if !ok {
			return nil, fmt.Errorf("unexpected entry %q", f.Name)
		}
		if err := set.Add(name, false); err != nil {
			return nil, err
		}
		names[name] = true
	}
	m, err := readManifest(zr.File[0])
	if err != nil {
		return nil, err
	}
	if err := m.check(names); err != nil {
		return nil, err
	}
	files, err := fs.Sub(zr, strings.TrimSuffix(prefix, "/"))
	if err != nil {
		return nil, err
	}
	return &Payload{Manifest: *m, Files: files}, nil
}

func readManifest(f *zip.File) (*Manifest, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxManifest+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxManifest {
		return nil, errors.New("the manifest is too large")
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("manifest: trailing data")
	}
	return &m, nil
}
