package meta

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/iptc"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Blocks is a set of metadata blocks.
type Blocks uint8

// Metadata blocks.
const (
	EXIFBlock Blocks = 1 << iota
	XMPBlock
	IPTCBlock
	ICCBlock
	// CommentBlock is free text outside the other blocks: JPEG COM
	// segments and PNG tEXt, zTXt and iTXt chunks (except XMP), plus the
	// PNG modification time.
	CommentBlock
)

// Edit says how Rewrite changes a file's metadata.
type Edit struct {
	// New contents for blocks (EXIF as a TIFF structure, XMP as a packet,
	// IPTC as an IIM stream, ICC as a profile). Nil leaves a block alone.
	EXIF, XMP, IPTC, ICC []byte
	// Remove deletes blocks; a block that is also given above is
	// replaced instead.
	Remove Blocks
}

func (e *Edit) touches(b Blocks) bool {
	if e.Remove&b != 0 {
		return true
	}
	switch b {
	case EXIFBlock:
		return e.EXIF != nil
	case XMPBlock:
		return e.XMP != nil
	case IPTCBlock:
		return e.IPTC != nil
	case ICCBlock:
		return e.ICC != nil
	}
	return false
}

// Errors from Rewrite.
var (
	ErrUnsupported = errs.Unsupported("meta: cannot rewrite metadata in this format")
	ErrTooLarge    = errors.New("meta: block too large for the format")
)

// Rewrite copies an image file from r to w with its metadata changed as e
// says, leaving the image data untouched. It handles JPEG, PNG and WebP;
// WebP has no place for IPTC.
func Rewrite(w io.Writer, r io.Reader, e Edit) error {
	b, err := io.ReadAll(io.LimitReader(r, maxFile))
	if err != nil {
		return err
	}
	out, err := rewrite(b, e)
	if err != nil {
		return err
	}
	_, err = w.Write(out)
	return err
}

// Strip copies an image file without the metadata that can identify
// people, places or devices: EXIF, XMP, IPTC and comments. It keeps the
// colour profile, and a non-default EXIF orientation as a one-tag EXIF
// block, so the image looks the same.
func Strip(w io.Writer, r io.Reader) error {
	b, err := io.ReadAll(io.LimitReader(r, maxFile))
	if err != nil {
		return err
	}
	e := Edit{Remove: EXIFBlock | XMPBlock | IPTCBlock | CommentBlock}
	if m, err := ReadBytes(b); err == nil {
		if d, _ := m.ParseEXIF(); d != nil && d.Orientation() != 1 {
			e.EXIF = OrientationEXIF(d.Orientation())
		} else if s := m.Summary(); s.Orientation != 1 {
			e.EXIF = OrientationEXIF(s.Orientation)
		}
	}
	out, err := rewrite(b, e)
	if err != nil {
		return err
	}
	_, err = w.Write(out)
	return err
}

// OrientationEXIF returns a minimal EXIF block holding only an
// Orientation tag.
func OrientationEXIF(o int) []byte {
	b := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	b = binary.BigEndian.AppendUint16(b, exif.TagOrientation)
	b = binary.BigEndian.AppendUint16(b, 3) // SHORT
	b = binary.BigEndian.AppendUint32(b, 1)
	b = binary.BigEndian.AppendUint16(b, uint16(o))
	b = append(b, 0, 0, 0, 0, 0, 0) // padding, next IFD
	return b
}

func rewrite(b []byte, e Edit) ([]byte, error) {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return rewriteJPEG(b, e)
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return rewritePNG(b, e)
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		if e.IPTC != nil {
			return nil, fmt.Errorf("%w: WebP has no IPTC", ErrUnsupported)
		}
		return rewriteWebP(b, e)
	case len(b) >= 4 && (string(b[:4]) == "II*\x00" || string(b[:4]) == "MM\x00*"),
		len(b) >= 12 && string(b[4:8]) == "ftyp",
		len(b) >= 6 && string(b[:3]) == "GIF":
		return nil, ErrUnsupported
	}
	return nil, ErrFormat
}

const maxSegment = 65533 // JPEG segment payload

func appendSegment(out []byte, marker byte, parts ...[]byte) ([]byte, error) {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	if n > maxSegment {
		return nil, ErrTooLarge
	}
	out = append(out, 0xFF, marker)
	out = binary.BigEndian.AppendUint16(out, uint16(n+2))
	for _, p := range parts {
		out = append(out, p...)
	}
	return out, nil
}

func rewriteJPEG(b []byte, e Edit) ([]byte, error) {
	out := []byte{0xFF, 0xD8}
	p := 2
	inserted := false
	var err error
	insert := func() error {
		if inserted {
			return nil
		}
		inserted = true
		if e.EXIF != nil {
			if out, err = appendSegment(out, 0xE1, []byte(sigExif), e.EXIF); err != nil {
				return err
			}
		}
		if e.XMP != nil {
			if out, err = appendSegment(out, 0xE1, []byte(sigXMP), e.XMP); err != nil {
				return err
			}
		}
		if e.ICC != nil {
			const chunk = maxSegment - len(sigICC) - 2
			n := (len(e.ICC) + chunk - 1) / chunk
			if n > 255 {
				return ErrTooLarge
			}
			for i := 0; i < n; i++ {
				part := e.ICC[i*chunk : min(len(e.ICC), (i+1)*chunk)]
				if out, err = appendSegment(out, 0xE2, []byte(sigICC), []byte{byte(i + 1), byte(n)}, part); err != nil {
					return err
				}
			}
		}
		return nil
	}
	psDone := false
	for {
		if p+4 > len(b) || b[p] != 0xFF {
			// Garbage or truncation: copy the rest unchanged.
			break
		}
		m := b[p+1]
		if m == 0xFF {
			p++
			continue
		}
		if m == 0xDA || m == 0xD9 || (m >= 0xD0 && m <= 0xD7) || m == 0x01 {
			break
		}
		n := int(binary.BigEndian.Uint16(b[p+2:]))
		if n < 2 || p+2+n > len(b) {
			break
		}
		seg := b[p : p+2+n]
		d := b[p+4 : p+2+n]
		p += 2 + n
		if m != 0xE0 { // new blocks go after the JFIF/JFXX segments
			if err := insert(); err != nil {
				return nil, err
			}
		}
		drop := false
		switch m {
		case 0xE1:
			drop = (bytes.HasPrefix(d, []byte(sigExif)) && e.touches(EXIFBlock)) ||
				((bytes.HasPrefix(d, []byte(sigXMP)) || bytes.HasPrefix(d, []byte(sigXMPExt))) && e.touches(XMPBlock))
		case 0xE2:
			drop = bytes.HasPrefix(d, []byte(sigICC)) && e.touches(ICCBlock)
		case 0xFE:
			drop = e.Remove&CommentBlock != 0
		case 0xED:
			if bytes.HasPrefix(d, []byte(sigPS)) && e.touches(IPTCBlock) {
				drop = true
				if psDone {
					break
				}
				psDone = true
				ps, err := iptc.ToPhotoshop(d, e.IPTC)
				if err != nil {
					ps, _ = iptc.ToPhotoshop(nil, e.IPTC) // unreadable block: replace
				}
				if len(ps) > len(sigPS) {
					if out, err = appendSegment(out, 0xED, ps); err != nil {
						return nil, err
					}
				}
			}
		}
		if !drop {
			out = append(out, seg...)
		}
	}
	if err := insert(); err != nil {
		return nil, err
	}
	if e.IPTC != nil && !psDone {
		ps, _ := iptc.ToPhotoshop(nil, e.IPTC)
		if out, err = appendSegment(out, 0xED, ps); err != nil {
			return nil, err
		}
	}
	return append(out, b[p:]...), nil
}

func appendChunk(out []byte, typ string, parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out = binary.BigEndian.AppendUint32(out, uint32(n))
	start := len(out)
	out = append(out, typ...)
	for _, p := range parts {
		out = append(out, p...)
	}
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[start:]))
}

func deflate(b []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(b)
	zw.Close()
	return buf.Bytes()
}

// rawProfile encodes ImageMagick's "Raw profile type" text.
func rawProfile(name string, b []byte) []byte {
	var t bytes.Buffer
	fmt.Fprintf(&t, "\n%s\n%8d\n", name, len(b))
	h := hex.EncodeToString(b)
	for len(h) > 72 {
		t.WriteString(h[:72])
		t.WriteByte('\n')
		h = h[72:]
	}
	t.WriteString(h)
	t.WriteByte('\n')
	return t.Bytes()
}

func rewritePNG(b []byte, e Edit) ([]byte, error) {
	out := append([]byte(nil), b[:8]...)
	p := 8
	for p+12 <= len(b) {
		n := int(binary.BigEndian.Uint32(b[p:]))
		if n < 0 || n > len(b)-p-12 { // no p+12+n: it wraps on 32-bit
			break
		}
		typ := string(b[p+4 : p+8])
		d := b[p+8 : p+8+n]
		chunk := b[p : p+12+n]
		p += 12 + n
		drop := false
		switch typ {
		case "eXIf":
			drop = e.touches(EXIFBlock)
		case "iCCP":
			drop = e.touches(ICCBlock)
		case "sRGB":
			drop = e.ICC != nil // iCCP and sRGB must not both appear
		case "tIME":
			drop = e.Remove&CommentBlock != 0
		case "iTXt", "tEXt", "zTXt":
			var key string
			if i := bytes.IndexByte(d, 0); i >= 0 {
				key = string(d[:i])
			}
			switch key {
			case "XML:com.adobe.xmp", "Raw profile type xmp":
				drop = e.touches(XMPBlock)
			case "Raw profile type exif", "Raw profile type APP1":
				drop = e.touches(EXIFBlock)
			case "Raw profile type iptc":
				drop = e.touches(IPTCBlock)
			case "Raw profile type icc", "Raw profile type icm":
				drop = e.touches(ICCBlock)
			default:
				drop = e.Remove&CommentBlock != 0
			}
		}
		if !drop {
			out = append(out, chunk...)
		}
		if typ == "IHDR" {
			// New blocks go right after the header, before PLTE and IDAT.
			if e.ICC != nil {
				out = appendChunk(out, "iCCP", []byte("ICC Profile\x00\x00"), deflate(e.ICC))
			}
			if e.EXIF != nil {
				out = appendChunk(out, "eXIf", e.EXIF)
			}
			if e.XMP != nil {
				out = appendChunk(out, "iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), e.XMP)
			}
			if e.IPTC != nil {
				irb := iptc.EncodeResources([]iptc.Resource{{ID: iptc.ResourceIPTC, Data: e.IPTC}})
				out = appendChunk(out, "zTXt", []byte("Raw profile type iptc\x00\x00"), deflate(rawProfile("IPTC profile", irb)))
			}
		}
		if typ == "IEND" {
			break
		}
	}
	return out, nil
}

func rewriteWebP(b []byte, e Edit) ([]byte, error) {
	size := binary.LittleEndian.Uint32(b[4:])
	body := b[12:]
	if uint64(size)+8 < uint64(len(b)) && size >= 4 {
		body = b[12 : size+8]
	}
	type chunk struct {
		typ  string
		data []byte
	}
	var chunks []chunk
	for len(body) >= 8 {
		typ := string(body[:4])
		n := binary.LittleEndian.Uint32(body[4:])
		if uint64(n) > uint64(len(body)-8) {
			return nil, ErrFormat
		}
		chunks = append(chunks, chunk{typ, body[8 : 8+n]})
		body = body[8+n:]
		if n%2 == 1 && len(body) > 0 {
			body = body[1:]
		}
	}
	var vp8x []byte
	var icc, ex, xm []byte
	var rest []chunk
	alpha, anim := false, false
	w, h := 0, 0
	for _, c := range chunks {
		switch c.typ {
		case "VP8X":
			if len(c.data) >= 10 {
				vp8x = c.data
				w = 1 + (int(c.data[4]) | int(c.data[5])<<8 | int(c.data[6])<<16)
				h = 1 + (int(c.data[7]) | int(c.data[8])<<8 | int(c.data[9])<<16)
				alpha = c.data[0]&0x10 != 0
				anim = c.data[0]&0x02 != 0
			}
			continue
		case "ICCP":
			icc = c.data
			continue
		case "EXIF":
			ex = c.data
			continue
		case "XMP ":
			xm = c.data
			continue
		case "VP8 ":
			if vp8x == nil && len(c.data) >= 10 {
				w = int(binary.LittleEndian.Uint16(c.data[6:]) & 0x3FFF)
				h = int(binary.LittleEndian.Uint16(c.data[8:]) & 0x3FFF)
			}
		case "VP8L":
			if vp8x == nil && len(c.data) >= 5 {
				v := binary.LittleEndian.Uint32(c.data[1:])
				w, h = int(v&0x3FFF)+1, int(v>>14&0x3FFF)+1
				alpha = v>>28&1 != 0
			}
		case "ALPH":
			alpha = true
		}
		rest = append(rest, c)
	}
	if e.touches(ICCBlock) {
		icc = e.ICC
	}
	if e.touches(EXIFBlock) {
		ex = e.EXIF
	}
	if e.touches(XMPBlock) {
		xm = e.XMP
	}
	var out []byte
	put := func(typ string, d []byte) {
		out = append(out, typ...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(d)))
		out = append(out, d...)
		if len(d)%2 == 1 {
			out = append(out, 0)
		}
	}
	if vp8x != nil || icc != nil || ex != nil || xm != nil {
		if w <= 0 || h <= 0 || w > 1<<24 || h > 1<<24 {
			return nil, ErrFormat
		}
		x := make([]byte, 10)
		if vp8x != nil {
			copy(x, vp8x)
		}
		flags := x[0] &^ (0x20 | 0x08 | 0x04)
		if alpha {
			flags |= 0x10
		}
		if anim {
			flags |= 0x02
		}
		if icc != nil {
			flags |= 0x20
		}
		if ex != nil {
			flags |= 0x08
		}
		if xm != nil {
			flags |= 0x04
		}
		x[0] = flags
		x[4], x[5], x[6] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
		x[7], x[8], x[9] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
		put("VP8X", x)
	}
	if icc != nil {
		put("ICCP", icc)
	}
	for _, c := range rest {
		put(c.typ, c.data)
	}
	if ex != nil {
		put("EXIF", ex)
	}
	if xm != nil {
		put("XMP ", xm)
	}
	hdr := []byte("RIFF")
	hdr = binary.LittleEndian.AppendUint32(hdr, uint32(len(out)+4))
	hdr = append(hdr, "WEBP"...)
	return append(hdr, out...), nil
}
