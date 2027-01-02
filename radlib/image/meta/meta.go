// Package meta finds the metadata in image files and reads it as one
// summary: title, description, keywords, creators, copyright, rating,
// capture time, GPS position, camera and exposure, merged from EXIF, XMP
// and IPTC the way the Metadata Working Group recommends. It can also
// rewrite a file's metadata or strip it before sharing.
//
//	m, err := meta.Read(f)
//	s := m.Summary()
//	fmt.Println(s.Title, s.Keywords, s.Taken, s.Latitude, s.Longitude)
//
// Read understands JPEG, PNG, WebP, TIFF (and TIFF-based camera raw
// files), HEIF/HEIC/AVIF, JPEG XL and GIF. The raw blocks are kept in Metadata
// for callers that want every tag: parse them with image/exif, image/xmp
// and image/iptc, or use the Parse methods. Rewrite and Strip handle
// JPEG, PNG and WebP. Pixel dimensions are not part of the metadata:
// use image.DecodeConfig.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package meta

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/iptc"
	"git.radon.win/radon/radgo/radlib/image/xmp"
)

// Metadata is the metadata found in a file, as raw blocks.
type Metadata struct {
	// Format is "jpeg", "png", "webp", "tiff", "heif", "jxl" or "gif".
	Format string
	// EXIF is the TIFF structure of the EXIF data (from "II" or "MM").
	EXIF []byte
	// XMP is the XMP packet. For JPEG files with extended XMP (packets
	// over 64 KB), the extension is merged into the main packet's text
	// only if ParseXMP is used; XMPExtension holds it raw.
	XMP          []byte
	XMPExtension []byte
	// IPTC is the IPTC-IIM stream.
	IPTC []byte
	// ICC is the embedded colour profile. That of a JPEG XL file is part of
	// the coded picture: image/jxl gives it.
	ICC []byte
}

// ErrFormat reports a file whose format Read does not recognise.
var ErrFormat = errors.New("meta: unknown or invalid image format")

// maxFile bounds what Read keeps in memory for formats it must read whole.
const maxFile = 1 << 30

// Read finds the metadata in an image file. It stops reading at the first
// image data of a JPEG; other formats are read whole (metadata may follow
// the image data).
func Read(r io.Reader) (*Metadata, error) {
	br := bufio.NewReaderSize(r, 4096)
	head, _ := br.Peek(12)
	switch {
	case len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF:
		return readJPEG(br)
	}
	data, err := io.ReadAll(io.LimitReader(br, maxFile))
	if err != nil {
		return nil, err
	}
	return ReadBytes(data)
}

// ReadBytes is Read for a file already in memory.
func ReadBytes(b []byte) (*Metadata, error) {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return readJPEG(bufio.NewReader(bytes.NewReader(b)))
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return readPNG(b)
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return readWebP(b)
	case len(b) >= 4 && (string(b[:4]) == "II*\x00" || string(b[:4]) == "MM\x00*"):
		return readTIFF(b)
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		return readHEIF(b)
	case bytes.HasPrefix(b, []byte(jxlBoxes)), bytes.HasPrefix(b, []byte("\xff\x0a")):
		return readJXL(b), nil
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return readGIF(b)
	}
	return nil, ErrFormat
}

// ParseEXIF parses the EXIF block; it returns nil, nil when there is none.
func (m *Metadata) ParseEXIF() (*exif.Data, error) {
	if len(m.EXIF) == 0 {
		return nil, nil
	}
	return exif.Parse(m.EXIF)
}

// ParseXMP parses the XMP packet, merging a JPEG's extended XMP into it;
// it returns nil, nil when there is none.
func (m *Metadata) ParseXMP() (*xmp.Packet, error) {
	if len(m.XMP) == 0 {
		return nil, nil
	}
	p, err := xmp.Parse(m.XMP)
	if err != nil {
		return nil, err
	}
	if len(m.XMPExtension) > 0 {
		if ext, err := xmp.Parse(m.XMPExtension); err == nil {
			for _, pr := range ext.Properties {
				p.Set(pr.NS, pr.Name, pr.Value)
			}
			p.Delete(xmp.NsXMPNote, "HasExtendedXMP")
		}
	}
	return p, nil
}

// ParseIPTC parses the IPTC block; it returns nil, nil when there is none.
func (m *Metadata) ParseIPTC() (*iptc.Data, error) {
	if len(m.IPTC) == 0 {
		return nil, nil
	}
	return iptc.Parse(m.IPTC)
}

// JPEG APP segment signatures.
const (
	sigExif   = "Exif\x00\x00"
	sigXMP    = "http://ns.adobe.com/xap/1.0/\x00"
	sigXMPExt = "http://ns.adobe.com/xmp/extension/\x00"
	sigICC    = "ICC_PROFILE\x00"
	sigPS     = "Photoshop 3.0\x00"
)

type segment struct {
	marker byte
	data   []byte // payload without the length
}

// jpegSegments reads the marker segments before the first SOS.
func jpegSegments(br *bufio.Reader) ([]segment, error) {
	var soi [2]byte
	if _, err := io.ReadFull(br, soi[:]); err != nil || soi != [2]byte{0xFF, 0xD8} {
		return nil, ErrFormat
	}
	var segs []segment
	for {
		c, err := br.ReadByte()
		if err != nil {
			return segs, nil // truncated: keep what was found
		}
		if c != 0xFF {
			return segs, nil
		}
		m, err := br.ReadByte()
		for err == nil && m == 0xFF { // fill bytes
			m, err = br.ReadByte()
		}
		if err != nil {
			return segs, nil
		}
		if m == 0xD8 || (m >= 0xD0 && m <= 0xD7) || m == 0x01 {
			continue
		}
		if m == 0xD9 || m == 0xDA {
			return segs, nil
		}
		var l [2]byte
		if _, err := io.ReadFull(br, l[:]); err != nil {
			return segs, nil
		}
		n := int(binary.BigEndian.Uint16(l[:])) - 2
		if n < 0 {
			return segs, nil
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(br, data); err != nil {
			return segs, nil
		}
		segs = append(segs, segment{m, data})
	}
}

func readJPEG(br *bufio.Reader) (*Metadata, error) {
	segs, err := jpegSegments(br)
	if err != nil {
		return nil, err
	}
	m := &Metadata{Format: "jpeg"}
	type iccChunk struct {
		seq, total int
		data       []byte
	}
	var icc []iccChunk
	// Extended XMP chunks by GUID. Only the GUID the main packet names
	// is assembled, at the end, and only when its chunks hold at least
	// the declared length: 79 bytes of file per GUID cannot ask for
	// 64 MiB each (#382).
	type extChunk struct {
		off  uint32
		data []byte
	}
	type extXMP struct {
		full   uint32
		have   uint64
		chunks []extChunk
	}
	ext := map[string]*extXMP{}
	var psData []byte
	for _, s := range segs {
		d := s.data
		switch s.marker {
		case 0xE1:
			switch {
			case bytes.HasPrefix(d, []byte(sigExif)) && m.EXIF == nil:
				m.EXIF = d[len(sigExif):]
			case bytes.HasPrefix(d, []byte(sigXMP)) && m.XMP == nil:
				m.XMP = d[len(sigXMP):]
			case bytes.HasPrefix(d, []byte(sigXMPExt)) && len(d) >= len(sigXMPExt)+40:
				// GUID (32), full length (4), offset (4), data.
				p := d[len(sigXMPExt):]
				guid := string(p[:32])
				full := binary.BigEndian.Uint32(p[32:])
				off := binary.BigEndian.Uint32(p[36:])
				chunk := p[40:]
				if full > 1<<26 || uint64(off)+uint64(len(chunk)) > uint64(full) {
					continue
				}
				x := ext[guid]
				if x == nil {
					x = &extXMP{full: full}
					ext[guid] = x
				} else if x.full != full {
					continue // inconsistent with the first segment for this GUID
				}
				x.chunks = append(x.chunks, extChunk{off, chunk})
				x.have += uint64(len(chunk))
			}
		case 0xE2:
			if bytes.HasPrefix(d, []byte(sigICC)) && len(d) >= len(sigICC)+2 {
				icc = append(icc, iccChunk{int(d[len(sigICC)]), int(d[len(sigICC)+1]), d[len(sigICC)+2:]})
			}
		case 0xED:
			if bytes.HasPrefix(d, []byte(sigPS)) {
				psData = append(psData, d[len(sigPS):]...)
			}
		}
	}
	if len(icc) > 0 {
		total := icc[0].total
		parts := make([][]byte, total+1)
		ok := total > 0
		for _, c := range icc {
			if c.total != total || c.seq < 1 || c.seq > total || parts[c.seq] != nil {
				ok = false
				break
			}
			parts[c.seq] = c.data
		}
		for i := 1; ok && i <= total; i++ {
			if parts[i] == nil {
				ok = false
			}
		}
		if ok {
			m.ICC = bytes.Join(parts[1:], nil)
		}
	}
	if psData != nil {
		m.IPTC, _ = iptc.FromPhotoshop(psData)
	}
	if m.XMP != nil && len(ext) > 0 {
		// The main packet names its extension's GUID.
		if p, err := xmp.Parse(m.XMP); err == nil {
			if x := ext[p.Text(xmp.NsXMPNote, "HasExtendedXMP")]; x != nil && x.have >= uint64(x.full) {
				buf := make([]byte, x.full)
				for _, c := range x.chunks {
					copy(buf[c.off:], c.data)
				}
				m.XMPExtension = buf
			}
		}
	}
	return m, nil
}

func readPNG(b []byte) (*Metadata, error) {
	m := &Metadata{Format: "png"}
	// budget caps the bytes inflated from all compressed chunks of one
	// file, so many large chunks cannot add up to gigabytes (#306).
	budget := int64(maxPNGInflateTotal)
	b = b[8:]
	for len(b) >= 12 {
		n := binary.BigEndian.Uint32(b)
		typ := string(b[4:8])
		if uint64(n)+12 > uint64(len(b)) {
			break
		}
		d := b[8 : 8+n]
		b = b[12+n:]
		switch typ {
		case "eXIf":
			if m.EXIF == nil {
				m.EXIF = d
			}
		case "iCCP":
			if i := bytes.IndexByte(d, 0); i >= 0 && i+2 <= len(d) && m.ICC == nil {
				m.ICC = inflate(d[i+2:], &budget)
			}
		case "iTXt":
			if m.XMP != nil || !bytes.HasPrefix(d, []byte("XML:com.adobe.xmp\x00")) {
				continue // only XMP is used: never inflate other text
			}
			key, text, ok := parseITXt(d, &budget)
			if ok && key == "XML:com.adobe.xmp" {
				m.XMP = text
			}
		case "tEXt", "zTXt":
			if !bytes.HasPrefix(d, []byte("Raw profile type ")) {
				continue // only raw profiles are used: never inflate other text
			}
			key, text, ok := parseText(typ, d, &budget)
			if !ok || !strings.HasPrefix(key, "Raw profile type ") {
				continue
			}
			raw := decodeRawProfile(text)
			switch strings.TrimPrefix(key, "Raw profile type ") {
			case "exif", "APP1":
				if m.EXIF == nil {
					m.EXIF = bytes.TrimPrefix(raw, []byte(sigExif))
				}
			case "iptc":
				if m.IPTC == nil {
					if iim, err := iptc.FromPhotoshop(raw); err == nil && iim != nil {
						m.IPTC = iim
					} else if len(raw) > 0 && raw[0] == 0x1C {
						m.IPTC = raw
					}
				}
			case "xmp":
				if m.XMP == nil {
					m.XMP = raw
				}
			case "icc", "icm":
				if m.ICC == nil {
					m.ICC = raw
				}
			}
		case "IEND":
			return m, nil
		}
	}
	return m, nil
}

// maxPNGInflate caps one inflated PNG chunk, and the boxes of a JPEG XL file; maxPNGInflateTotal caps all
// inflated chunks of one file together.
const (
	maxPNGInflate      = 1 << 26
	maxPNGInflateTotal = 1 << 28
)

// inflate decompresses a zlib stream of at most maxPNGInflate bytes and
// *budget bytes, and takes what it read from *budget.
func inflate(b []byte, budget *int64) []byte {
	lim := min(int64(maxPNGInflate), *budget)
	if lim <= 0 {
		return nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	out, err := io.ReadAll(io.LimitReader(zr, lim))
	*budget -= int64(len(out))
	if err != nil {
		return nil
	}
	return out
}

// parseITXt returns an iTXt chunk's keyword and text.
func parseITXt(d []byte, budget *int64) (string, []byte, bool) {
	i := bytes.IndexByte(d, 0)
	if i < 0 || i+3 > len(d) {
		return "", nil, false
	}
	key := string(d[:i])
	compressed := d[i+1] == 1
	rest := d[i+3:]
	// language tag, translated keyword
	for range 2 {
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			return "", nil, false
		}
		rest = rest[j+1:]
	}
	if compressed {
		rest = inflate(rest, budget)
		if rest == nil {
			return "", nil, false
		}
	}
	return key, rest, true
}

func parseText(typ string, d []byte, budget *int64) (string, []byte, bool) {
	i := bytes.IndexByte(d, 0)
	if i < 0 {
		return "", nil, false
	}
	key, rest := string(d[:i]), d[i+1:]
	if typ == "zTXt" {
		if len(rest) < 1 {
			return "", nil, false
		}
		rest = inflate(rest[1:], budget)
		if rest == nil {
			return "", nil, false
		}
	}
	return key, rest, true
}

// decodeRawProfile decodes ImageMagick's "Raw profile type" text:
// "\nname\n   length\nhex digits...".
func decodeRawProfile(t []byte) []byte {
	// The name may contain spaces ("IPTC profile"): it is the first line.
	lines := strings.SplitN(strings.TrimLeft(string(t), "\n"), "\n", 2)
	if len(lines) < 2 {
		return nil
	}
	f := strings.Fields(lines[1])
	if len(f) < 1 {
		return nil
	}
	n, err := strconv.Atoi(f[0])
	if err != nil || n < 0 || n > 1<<26 {
		return nil
	}
	out, err := hex.DecodeString(strings.Join(f[1:], ""))
	if err != nil || len(out) < n {
		return nil
	}
	return out[:n]
}

func readWebP(b []byte) (*Metadata, error) {
	m := &Metadata{Format: "webp"}
	size := binary.LittleEndian.Uint32(b[4:])
	if uint64(size)+8 < uint64(len(b)) && size >= 4 {
		b = b[:size+8]
	}
	b = b[12:]
	for len(b) >= 8 {
		typ := string(b[:4])
		n := binary.LittleEndian.Uint32(b[4:])
		if uint64(n) > uint64(len(b)-8) {
			break
		}
		d := b[8 : 8+n]
		b = b[min(uint64(len(b)), 8+uint64(n)+uint64(n%2)):]
		switch typ {
		case "EXIF":
			m.EXIF = bytes.TrimPrefix(d, []byte(sigExif))
		case "XMP ":
			m.XMP = d
		case "ICCP":
			m.ICC = d
		}
	}
	return m, nil
}

// TIFF tags that hold other metadata blocks.
const (
	tiffXMP  = 700
	tiffIPTC = 33723
	tiffICC  = 34675
)

func readTIFF(b []byte) (*Metadata, error) {
	m := &Metadata{Format: "tiff", EXIF: b}
	if len(b) < 8 {
		return m, nil
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if b[0] == 'M' {
		bo = binary.BigEndian
	}
	off := uint64(bo.Uint32(b[4:]))
	if off+2 > uint64(len(b)) {
		return m, nil
	}
	n := uint64(bo.Uint16(b[off:]))
	sizes := [...]uint64{0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8}
	for i := uint64(0); i < n; i++ {
		e := off + 2 + 12*i
		if e+12 > uint64(len(b)) {
			break
		}
		tag, typ, cnt := bo.Uint16(b[e:]), bo.Uint16(b[e+2:]), uint64(bo.Uint32(b[e+4:]))
		if int(typ) >= len(sizes) || typ == 0 {
			continue
		}
		size := sizes[typ] * cnt
		var v []byte
		if size <= 4 {
			v = b[e+8 : e+8+size]
		} else {
			vo := uint64(bo.Uint32(b[e+8:]))
			if vo+size > uint64(len(b)) {
				continue
			}
			v = b[vo : vo+size]
		}
		switch tag {
		case tiffXMP:
			m.XMP = v
		case tiffIPTC:
			m.IPTC = v // bytes in file order, whatever the declared type
		case tiffICC:
			m.ICC = v
		}
	}
	return m, nil
}

func readGIF(b []byte) (*Metadata, error) {
	m := &Metadata{Format: "gif"}
	if len(b) < 13 {
		return m, nil
	}
	p := 13
	if b[10]&0x80 != 0 {
		p += 3 << (b[10]&7 + 1)
	}
	skipSub := func() bool {
		for p < len(b) {
			n := int(b[p])
			p++
			if n == 0 {
				return true
			}
			p += n
		}
		return false
	}
	for p < len(b) {
		switch b[p] {
		case 0x21:
			if p+2 > len(b) {
				return m, nil
			}
			label := b[p+1]
			p += 2
			if label == 0xFF && p+12 <= len(b) && b[p] == 11 && string(b[p+1:p+12]) == "XMP DataXMP" {
				p += 12
				start := p
				if !skipSub() {
					return m, nil
				}
				raw := b[start : p-1]
				// The packet is followed by a 258-byte "magic trailer"
				// that makes the raw text parse as sub-blocks.
				if len(raw) >= 257 && raw[len(raw)-257] == 1 && raw[len(raw)-256] == 0xFF {
					raw = raw[:len(raw)-257]
				}
				m.XMP = raw
				continue
			}
			if !skipSub() {
				return m, nil
			}
		case 0x2C:
			if p+10 > len(b) {
				return m, nil
			}
			flags := b[p+9]
			p += 10
			if flags&0x80 != 0 {
				p += 3 << (flags&7 + 1)
			}
			p++ // LZW minimum code size
			if !skipSub() {
				return m, nil
			}
		default: // trailer or garbage
			return m, nil
		}
	}
	return m, nil
}
