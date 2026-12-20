package zipx

import (
	"archive/zip"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"unicode/utf8"

	bzenc "git.radon.win/radon/radlib-go/v2/compress/bzip2"
	"git.radon.win/radon/radlib-go/v2/compress/xz"
	"git.radon.win/radon/radlib-go/v2/compress/zstd"
)

func newFlate(r io.Reader) io.ReadCloser { return flate.NewReader(r) }

func newCRC() hash.Hash32 { return crc32.NewIEEE() }

// checkedReader verifies size, CRC-32 and AES authentication at EOF.
type checkedReader struct {
	rc       io.ReadCloser
	f        *zip.File
	crc      hash.Hash32
	n        uint64
	checkCRC bool
	auth     *aesReader
	err      error
}

func (c *checkedReader) Read(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.rc.Read(p)
	c.crc.Write(p[:n])
	c.n += uint64(n)
	if c.n > c.f.UncompressedSize64 {
		c.err = zip.ErrFormat
		return 0, c.err
	}
	if err == io.EOF {
		switch {
		case c.n != c.f.UncompressedSize64:
			err = io.ErrUnexpectedEOF
		case c.auth != nil && !c.auth.verify():
			err = ErrAuth
		case c.checkCRC && c.crc.Sum32() != c.f.CRC32:
			err = ErrChecksum
		}
	}
	c.err = err
	return n, err
}

func (c *checkedReader) Close() error { return c.rc.Close() }

// Traditional PKWARE encryption.

type zipCrypto struct{ k0, k1, k2 uint32 }

var crcTab = crc32.MakeTable(crc32.IEEE)

func crcByte(c uint32, b byte) uint32 { return crcTab[byte(c)^b] ^ c>>8 }

func (z *zipCrypto) init(password string) {
	z.k0, z.k1, z.k2 = 0x12345678, 0x23456789, 0x34567890
	for i := 0; i < len(password); i++ {
		z.update(password[i])
	}
}

func (z *zipCrypto) update(b byte) {
	z.k0 = crcByte(z.k0, b)
	z.k1 = (z.k1+z.k0&0xFF)*134775813 + 1
	z.k2 = crcByte(z.k2, byte(z.k1>>24))
}

func (z *zipCrypto) decrypt(b []byte) {
	for i, c := range b {
		t := z.k2 | 2
		p := c ^ byte((t*(t^1))>>8)
		z.update(p)
		b[i] = p
	}
}

type zipCryptoReader struct {
	r io.Reader
	z zipCrypto
}

func newZipCryptoReader(r io.Reader, password string, check byte) (io.Reader, error) {
	z := &zipCryptoReader{r: r}
	z.z.init(password)
	var h [12]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	z.z.decrypt(h[:])
	if h[11] != check {
		return nil, ErrPassword
	}
	return z, nil
}

func (z *zipCryptoReader) Read(p []byte) (int, error) {
	n, err := z.r.Read(p)
	z.z.decrypt(p[:n])
	return n, err
}

// WinZip AES (AE-1 and AE-2).

type aesInfo struct {
	version  int // 1 or 2
	strength int // 1, 2 or 3: 128, 192, 256-bit keys
	method   uint16
}

func parseAESExtra(extra []byte) (*aesInfo, error) {
	for len(extra) >= 4 {
		id := binary.LittleEndian.Uint16(extra)
		n := int(binary.LittleEndian.Uint16(extra[2:]))
		if 4+n > len(extra) {
			break
		}
		d := extra[4 : 4+n]
		extra = extra[4+n:]
		if id != 0x9901 || n < 7 {
			continue
		}
		a := &aesInfo{
			version:  int(binary.LittleEndian.Uint16(d)),
			strength: int(d[4]),
			method:   binary.LittleEndian.Uint16(d[5:]),
		}
		if d[2] != 'A' || d[3] != 'E' || a.strength < 1 || a.strength > 3 || a.version < 1 || a.version > 2 {
			return nil, errors.New("zipx: bad AES extra field")
		}
		return a, nil
	}
	return nil, errors.New("zipx: AES entry without its extra field")
}

// ctrLE is AES in counter mode with WinZip's little-endian counter that
// starts at 1.
type ctrLE struct {
	b   cipher.Block
	ctr [16]byte
	ks  [16]byte
	pos int
}

func newCTRLE(b cipher.Block) *ctrLE {
	c := &ctrLE{b: b, pos: 16}
	return c
}

func (c *ctrLE) xor(p []byte) {
	for i := range p {
		if c.pos == 16 {
			for j := range c.ctr {
				c.ctr[j]++
				if c.ctr[j] != 0 {
					break
				}
			}
			c.b.Encrypt(c.ks[:], c.ctr[:])
			c.pos = 0
		}
		p[i] ^= c.ks[c.pos]
		c.pos++
	}
}

func aesKeys(password string, salt []byte, keyLen int) (key, macKey, verifier []byte, err error) {
	dk, err := pbkdf2.Key(sha1.New, password, salt, 1000, 2*keyLen+2)
	if err != nil {
		return nil, nil, nil, err
	}
	return dk[:keyLen], dk[keyLen : 2*keyLen], dk[2*keyLen:], nil
}

type aesReader struct {
	r    io.Reader
	left int64 // encrypted bytes not yet read
	ctr  *ctrLE
	mac  hash.Hash
}

func newAESReader(r io.Reader, compSize int64, a *aesInfo, password string) (*aesReader, error) {
	keyLen := 8 + 8*a.strength
	saltLen := keyLen / 2
	data := compSize - int64(saltLen) - 2 - 10
	if data < 0 {
		return nil, zip.ErrFormat
	}
	h := make([]byte, saltLen+2)
	if _, err := io.ReadFull(r, h); err != nil {
		return nil, err
	}
	key, macKey, ver, err := aesKeys(password, h[:saltLen], keyLen)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(ver, h[saltLen:]) != 1 {
		return nil, ErrPassword
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &aesReader{r: r, left: data, ctr: newCTRLE(b), mac: hmac.New(sha1.New, macKey)}, nil
}

func (a *aesReader) Read(p []byte) (int, error) {
	if a.left == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > a.left {
		p = p[:a.left]
	}
	n, err := a.r.Read(p)
	a.left -= int64(n)
	a.mac.Write(p[:n])
	a.ctr.xor(p[:n])
	if err == io.EOF && a.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// verify consumes any data the decompressor left and checks the 10-byte
// authentication code.
func (a *aesReader) verify() bool {
	buf := make([]byte, 4096)
	for a.left > 0 {
		if _, err := a.Read(buf); err != nil && a.left > 0 {
			return false
		}
	}
	var code [10]byte
	if _, err := io.ReadFull(a.r, code[:]); err != nil {
		return false
	}
	return hmac.Equal(a.mac.Sum(nil)[:10], code[:])
}

// CreateEncrypted adds an entry encrypted with WinZip AES-256 (AE-2) and
// compressed with fh.Method (Store, Deflate, or one registered with
// RegisterCompressors). The returned writer must be closed before the
// next entry is created.
func CreateEncrypted(w *zip.Writer, fh *zip.FileHeader, password string) (io.WriteCloser, error) {
	if password == "" {
		return nil, ErrNeedPass
	}
	method := fh.Method
	var newComp func(io.Writer) (io.WriteCloser, error)
	switch method {
	case zip.Store:
		newComp = func(w io.Writer) (io.WriteCloser, error) { return nopWriteCloser{w}, nil }
	case zip.Deflate:
		newComp = func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.DefaultCompression) }
	case BZIP2, XZ, LZMA:
		newComp = func(out io.Writer) (io.WriteCloser, error) {
			switch method {
			case BZIP2:
				return bzenc.NewWriter(out, nil)
			case XZ:
				return xz.NewWriter(out, nil)
			}
			return newLZMAWriter(out)
		}
		if method == LZMA {
			fh.Flags |= 2
		}
	case Zstd:
		newComp = func(out io.Writer) (io.WriteCloser, error) {
			return zstd.NewWriter(out, &zstd.WriterOptions{Level: 9})
		}
	case PPMd:
		newComp = newPPMdWriter
	default:
		return nil, ErrUnsupported
	}
	const strength, keyLen = 3, 32
	salt := make([]byte, keyLen/2)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, macKey, ver, err := aesKeys(password, salt, keyLen)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	rawHeaderFields(fh)
	extra := []byte{0x01, 0x99, 7, 0, 2, 0, 'A', 'E', strength, byte(method), byte(method >> 8)}
	fh.Extra = append(fh.Extra, extra...)
	fh.Method = aesMethod
	fh.Flags |= 1 | 8
	fh.CRC32 = 0 // AE-2 stores no CRC
	fh.CompressedSize64, fh.UncompressedSize64 = 0, 0
	fh.CompressedSize, fh.UncompressedSize = 0, 0
	raw, err := w.CreateRaw(fh)
	if err != nil {
		return nil, err
	}
	enc := &aesEnc{w: raw, ctr: newCTRLE(b), mac: hmac.New(sha1.New, macKey)}
	if _, err := raw.Write(append(salt, ver...)); err != nil {
		return nil, err
	}
	enc.n = int64(len(salt) + 2)
	cw, err := newComp(enc)
	if err != nil {
		return nil, err
	}
	return &aesEntry{enc: enc, cw: cw, fh: fh}, nil
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// aesEnc encrypts and authenticates the compressor's output.
type aesEnc struct {
	w   io.Writer
	ctr *ctrLE
	mac hash.Hash
	n   int64
	buf []byte
}

func (a *aesEnc) Write(p []byte) (int, error) {
	a.buf = append(a.buf[:0], p...)
	a.ctr.xor(a.buf)
	a.mac.Write(a.buf)
	a.n += int64(len(p))
	return a.w.Write(a.buf)
}

// aesEntry is what CreateEncrypted returns: plaintext goes to the
// compressor, whose output aesEnc encrypts.
type aesEntry struct {
	enc *aesEnc
	cw  io.WriteCloser
	fh  *zip.FileHeader
	unc int64
}

func (a *aesEntry) Write(p []byte) (int, error) {
	n, err := a.cw.Write(p)
	a.unc += int64(n)
	return n, err
}

func (a *aesEntry) Close() error {
	if err := a.cw.Close(); err != nil {
		return err
	}
	code := a.enc.mac.Sum(nil)[:10]
	if _, err := a.enc.w.Write(code); err != nil {
		return err
	}
	fh := a.fh
	fh.CompressedSize64 = uint64(a.enc.n + 10)
	fh.UncompressedSize64 = uint64(a.unc)
	fh.CompressedSize = uint32(min(fh.CompressedSize64, 1<<32-1))
	fh.UncompressedSize = uint32(min(fh.UncompressedSize64, 1<<32-1))
	return nil
}

// rawHeaderFields does for a header given to zip.Writer.CreateRaw what
// CreateHeader does by itself and CreateRaw does not (#358): it sets the
// UTF-8 flag (bit 11) for a name or comment that needs it, and turns
// Modified into the MS-DOS date and time and an extended timestamp extra
// field (0x5455), in Modified's own time zone as CreateHeader does.
func rawHeaderFields(fh *zip.FileHeader) {
	nameOK, nameNeeds := zipUTF8(fh.Name)
	commentOK, commentNeeds := zipUTF8(fh.Comment)
	switch {
	case fh.NonUTF8:
		fh.Flags &^= 0x800
	case (nameNeeds || commentNeeds) && nameOK && commentOK:
		fh.Flags |= 0x800
	}
	if t := fh.Modified; !t.IsZero() {
		fh.ModifiedDate = uint16(t.Day() + int(t.Month())<<5 + (t.Year()-1980)<<9)
		fh.ModifiedTime = uint16(t.Second()/2 + t.Minute()<<5 + t.Hour()<<11)
		var eb [9]byte
		binary.LittleEndian.PutUint16(eb[0:], 0x5455)
		binary.LittleEndian.PutUint16(eb[2:], 5)
		eb[4] = 1 // modification time present
		binary.LittleEndian.PutUint32(eb[5:], uint32(t.Unix()))
		fh.Extra = append(fh.Extra, eb[:]...)
	}
}

// zipUTF8 reports whether s is valid UTF-8 and whether it needs the UTF-8
// flag: any byte outside printable ASCII, and the backslash and tilde,
// which some legacy code pages replace. Same rule as archive/zip.
func zipUTF8(s string) (valid, needs bool) {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		if r < 0x20 || r > 0x7d || r == 0x5c {
			if r == utf8.RuneError && n == 1 {
				return false, false
			}
			needs = true
		}
	}
	return true, needs
}
