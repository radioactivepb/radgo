// Package zipx extends the standard library's archive/zip, which reads and
// writes ZIP64 but only stores and deflates and cannot decrypt. It adds:
//
//   - the other compression methods in common use: Deflate64 (9), bzip2
//     (12), LZMA (14), Zstandard (93), xz (95) and PPMd (98) for reading,
//     and bzip2, LZMA, Zstandard, xz and PPMd for writing;
//   - decryption of traditional PKWARE ("ZipCrypto") and WinZip AES
//     entries, and writing AES-256 entries;
//   - safe extraction to a directory, through package
//     [git.radon.win/radon/radgo/radlib/archive/extract].
//
// Use Open instead of (*zip.File).Open so that encrypted entries and LZMA
// streams without an end marker work.
//
// # Quick start
//
//	zipx.RegisterDecompressors()
//	r, _ := zip.OpenReader("backup.zip")
//	defer r.Close()
//	rc, err := zipx.Open(r.File[0], "password")
//	if err != nil {
//		log.Fatal(err)
//	}
//	io.Copy(os.Stdout, rc)
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package zipx

import (
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	bzenc "git.radon.win/radon/radgo/radlib/compress/bzip2"
	"git.radon.win/radon/radgo/radlib/compress/deflate64"
	"git.radon.win/radon/radgo/radlib/compress/lzma"
	"git.radon.win/radon/radgo/radlib/compress/ppmd"
	"git.radon.win/radon/radgo/radlib/compress/xz"
	"git.radon.win/radon/radgo/radlib/compress/zstd"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Compression methods beyond zip.Store and zip.Deflate.
const (
	Deflate64 uint16 = 9
	BZIP2     uint16 = 12
	LZMA      uint16 = 14
	Zstd      uint16 = 93
	XZ        uint16 = 95
	PPMd      uint16 = 98
	aesMethod uint16 = 99
)

// Errors.
var (
	ErrPassword    = errors.New("zipx: wrong password")
	ErrNeedPass    = errors.New("zipx: entry is encrypted; a password is needed")
	ErrAuth        = errors.New("zipx: encrypted data failed authentication")
	ErrUnsupported = errs.Unsupported("zipx: unsupported compression method")
	ErrChecksum    = errors.New("zipx: checksum mismatch")
)

func decompressor(method uint16, size int64) (func(io.Reader) (io.ReadCloser, error), bool) {
	switch method {
	case zip.Store:
		return func(r io.Reader) (io.ReadCloser, error) { return io.NopCloser(r), nil }, true
	case zip.Deflate:
		return func(r io.Reader) (io.ReadCloser, error) { return newFlate(r), nil }, true
	case Deflate64:
		return func(r io.Reader) (io.ReadCloser, error) { return io.NopCloser(deflate64.NewReader(r)), nil }, true
	case BZIP2:
		return func(r io.Reader) (io.ReadCloser, error) { return io.NopCloser(bzip2.NewReader(r)), nil }, true
	case LZMA:
		return func(r io.Reader) (io.ReadCloser, error) { return newLZMA(r, size) }, true
	case Zstd:
		return func(r io.Reader) (io.ReadCloser, error) { return zstd.NewReader(r), nil }, true
	case XZ:
		return func(r io.Reader) (io.ReadCloser, error) {
			z, err := xz.NewReader(r)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(z), nil
		}, true
	case PPMd:
		return func(r io.Reader) (io.ReadCloser, error) { return newPPMd(r, size) }, true
	}
	return nil, false
}

// newLZMA reads ZIP's LZMA framing: a 2-byte version, a 2-byte properties
// size (5), the properties, then raw LZMA. size < 0 means the stream has
// an end marker.
func newLZMA(r io.Reader, size int64) (io.ReadCloser, error) {
	var h [9]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint16(h[2:]) != 5 {
		return nil, errors.New("zipx: bad LZMA properties size")
	}
	p, err := lzmaProps(h[4:9])
	if err != nil {
		return nil, err
	}
	// With a known size the entry's size bounds the dictionary (lzma
	// allocates the smaller of the two, as the output grows); a stream
	// that ends at a marker gets lzma's default limit (#432).
	var opt *lzma.ReaderOptions
	if size >= 0 {
		opt = &lzma.ReaderOptions{MaxDictSize: -1}
	}
	z, err := lzma.NewRawReaderOptions(r, p, size, opt)
	if err != nil {
		return nil, err
	}
	return z, nil
}

// newPPMd reads ZIP's PPMd framing: a little-endian uint16 holding the
// order-1 (4 bits), the memory size in MiB-1 (8 bits) and the restore
// method (4 bits), then a PPMd variant I stream. The model takes up to
// 256 MiB, as the header asks. size < 0 means read to the end marker.
func newPPMd(r io.Reader, size int64) (io.ReadCloser, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	v := binary.LittleEndian.Uint16(h[:])
	order := int(v&15) + 1
	mem := (uint32(v>>4)&0xFF + 1) << 20
	restore := int(v >> 12)
	if restore == 2 {
		return nil, fmt.Errorf("%w: PPMd freeze restore method", ErrUnsupported)
	}
	z, err := ppmd.NewReaderI(r, order, mem, restore, size)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(z), nil
}

// newPPMdWriter writes ZIP's PPMd framing with 7-Zip's default settings
// (order 8, 16 MiB, restart).
func newPPMdWriter(out io.Writer) (io.WriteCloser, error) {
	return &lazyWriter{newW: func() (io.WriteCloser, error) {
		z, err := ppmd.NewWriterI(out, nil)
		if err != nil {
			return nil, err
		}
		order, mem, restore := z.Params()
		v := uint16(order-1) | uint16(mem>>20-1)<<4 | uint16(restore)<<12
		if _, err := out.Write(binary.LittleEndian.AppendUint16(nil, v)); err != nil {
			return nil, err
		}
		return z, nil
	}}, nil
}

func lzmaProps(b []byte) (lzma.Props, error) {
	d := int(b[0])
	if d >= 9*5*5 {
		return lzma.Props{}, lzma.ErrProps
	}
	return lzma.Props{LC: d % 9, LP: d / 9 % 5, PB: d / 45, DictSize: binary.LittleEndian.Uint32(b[1:])}, nil
}

var registerOnce sync.Once

// RegisterDecompressors registers Deflate64, bzip2, LZMA, Zstandard, xz and PPMd
// with archive/zip globally, so (*zip.File).Open handles them. LZMA
// entries then need an end marker (bit 1 of the flags), which 7-Zip
// writes; Open does not have that limit. Calling it again does nothing.
func RegisterDecompressors() {
	registerOnce.Do(func() {
		for _, m := range []uint16{Deflate64, BZIP2, LZMA, Zstd, XZ, PPMd} {
			d, _ := decompressor(m, -1)
			zip.RegisterDecompressor(m, func(r io.Reader) io.ReadCloser {
				rc, err := d(r)
				if err != nil {
					return errReader{err}
				}
				return rc
			})
		}
	})
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
func (e errReader) Close() error             { return nil }

// RegisterCompressors registers bzip2, LZMA, Zstandard, xz and PPMd on w, so that
// w.CreateHeader with those methods compresses. LZMA streams end with an
// end marker; set bit 1 of the header's Flags (CreateHeader does).
//
// Every entry written this way is checked against 7-Zip 26, which reads all
// of them, with one quirk: for an empty entry compressed with xz (a valid
// 32-byte stream with no blocks), 7-Zip reports "data after the end of the
// payload". 7-Zip itself stores empty files, so use zip.Store for them.
func RegisterCompressors(w *zip.Writer) {
	w.RegisterCompressor(BZIP2, func(out io.Writer) (io.WriteCloser, error) {
		return bzenc.NewWriter(out, nil)
	})
	w.RegisterCompressor(XZ, func(out io.Writer) (io.WriteCloser, error) {
		return &lazyWriter{newW: func() (io.WriteCloser, error) { return xz.NewWriter(out, nil) }}, nil
	})
	w.RegisterCompressor(LZMA, func(out io.Writer) (io.WriteCloser, error) {
		return newLZMAWriter(out)
	})
	w.RegisterCompressor(Zstd, func(out io.Writer) (io.WriteCloser, error) {
		return zstd.NewWriter(out, &zstd.WriterOptions{Level: 9})
	})
	w.RegisterCompressor(PPMd, newPPMdWriter)
}

// newLZMAWriter writes ZIP's LZMA framing. archive/zip creates the
// compressor before it writes the local header, so the 9-byte LZMA header
// is written with the first data instead.
func newLZMAWriter(out io.Writer) (io.WriteCloser, error) {
	lw, err := lzma.NewRawWriter(out, nil, true)
	if err != nil {
		return nil, err
	}
	p := lw.Props()
	h := []byte{9, 20, 5, 0, byte((p.PB*5+p.LP)*9 + p.LC)}
	h = binary.LittleEndian.AppendUint32(h, p.DictSize)
	return &lzmaWriter{out: out, lw: lw, hdr: h}, nil
}

type lzmaWriter struct {
	out io.Writer
	lw  *lzma.Writer
	hdr []byte
}

func (z *lzmaWriter) header() error {
	if z.hdr == nil {
		return nil
	}
	_, err := z.out.Write(z.hdr)
	z.hdr = nil
	return err
}

func (z *lzmaWriter) Write(p []byte) (int, error) {
	if err := z.header(); err != nil {
		return 0, err
	}
	return z.lw.Write(p)
}

func (z *lzmaWriter) Close() error {
	if err := z.header(); err != nil {
		return err
	}
	return z.lw.Close()
}

// lazyWriter creates its writer on first use: archive/zip creates the
// compressor before it writes the local header, so nothing may be written
// at creation.
type lazyWriter struct {
	newW func() (io.WriteCloser, error)
	w    io.WriteCloser
}

func (z *lazyWriter) get() error {
	if z.w != nil {
		return nil
	}
	w, err := z.newW()
	z.w = w
	return err
}

func (z *lazyWriter) Write(p []byte) (int, error) {
	if err := z.get(); err != nil {
		return 0, err
	}
	return z.w.Write(p)
}

func (z *lazyWriter) Close() error {
	if err := z.get(); err != nil {
		return err
	}
	return z.w.Close()
}

// CreateHeader is w.CreateHeader that also sets the flags the method needs
// (the end-marker flag for LZMA). Call RegisterCompressors first.
func CreateHeader(w *zip.Writer, fh *zip.FileHeader) (io.Writer, error) {
	if fh.Method == LZMA {
		fh.Flags |= 2
	}
	return w.CreateHeader(fh)
}

// Open opens an entry for reading, decrypting it with password if it is
// encrypted, and decompressing any method this package knows. The reader
// checks the CRC-32 (and, for AES, the authentication code) at the end.
func Open(f *zip.File, password string) (io.ReadCloser, error) {
	method := f.Method
	encrypted := f.Flags&1 != 0
	var aes *aesInfo
	if method == aesMethod {
		a, err := parseAESExtra(f.Extra)
		if err != nil {
			return nil, err
		}
		aes = a
		method = a.method
		encrypted = true
	}
	size := int64(f.UncompressedSize64)
	if method == LZMA && f.Flags&2 != 0 {
		size = -1
	}
	dec, ok := decompressor(method, size)
	if !ok {
		return nil, fmt.Errorf("%w %d", ErrUnsupported, method)
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, err
	}
	var src io.Reader = raw
	var auth *aesReader
	if encrypted {
		if password == "" {
			return nil, ErrNeedPass
		}
		if aes != nil {
			auth, err = newAESReader(raw, int64(f.CompressedSize64), aes, password)
			if err != nil {
				return nil, err
			}
			src = auth
		} else {
			check := byte(f.CRC32 >> 24)
			if f.Flags&8 != 0 {
				check = byte(f.ModifiedTime >> 8)
			}
			src, err = newZipCryptoReader(raw, password, check)
			if err != nil {
				return nil, err
			}
		}
	}
	rc, err := dec(bufio.NewReaderSize(src, 32<<10))
	if err != nil {
		return nil, err
	}
	checkCRC := aes == nil || aes.version == 1
	return &checkedReader{rc: rc, f: f, crc: newCRC(), checkCRC: checkCRC, auth: auth}, nil
}
