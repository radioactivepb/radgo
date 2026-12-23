package window

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strconv"
	"strings"
)

// Clipboard formats of Windows, kept free of Win32 calls so they are
// tested on every platform: the "HTML Format" header (CF_HTML) and
// device-independent bitmaps (CF_DIB, CF_DIBV5). The DROPFILES list of
// CF_HDROP and file URIs are in dnd_win.go, the table of formats in
// winformats.go. Every decoder bounds what it reads by its input.

// maxCFHTMLHeader bounds the part of CF_HTML data read as its header.
const maxCFHTMLHeader = 4 << 10

// cfHTMLEncode wraps an HTML fragment in CF_HTML's header, whose byte
// offsets (of the whole document and of the fragment, in the UTF-8
// data) every reader uses.
func cfHTMLEncode(fragment []byte) []byte {
	const header = "Version:0.9\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	const pre, post = "<html><body>\r\n<!--StartFragment-->", "<!--EndFragment-->\r\n</body></html>"
	hl := len(fmt.Sprintf(header, 0, 0, 0, 0))
	startFrag := hl + len(pre)
	endFrag := startFrag + len(fragment)
	end := endFrag + len(post)
	var b bytes.Buffer
	fmt.Fprintf(&b, header, hl, end, startFrag, endFrag)
	b.WriteString(pre)
	b.Write(fragment)
	b.WriteString(post)
	return b.Bytes()
}

// cfHTMLDecode returns the fragment of CF_HTML data (StartFragment to
// EndFragment), or the document (StartHTML to EndHTML) when the
// fragment offsets are missing. ok is false for data without valid
// offsets.
func cfHTMLDecode(d []byte) ([]byte, bool) {
	d, _, _ = bytes.Cut(d, []byte{0}) // the data may be NUL-terminated
	// The header is the lines before the first '<', within its first
	// maxCFHTMLHeader bytes (it is about 200): a hostile drag source or
	// clipboard owner may send megabytes of header lines. Only the four
	// offsets are kept.
	head := d[:min(len(d), maxCFHTMLHeader)]
	if i := bytes.IndexByte(head, '<'); i >= 0 {
		head = head[:i]
	}
	off := map[string]int{}
	for len(head) > 0 {
		line := head
		if i := bytes.IndexByte(head, '\n'); i >= 0 {
			line, head = head[:i], head[i+1:]
		} else {
			head = nil
		}
		k, v, ok := strings.Cut(strings.TrimSpace(string(line)), ":")
		if !ok {
			continue
		}
		switch k {
		case "StartHTML", "EndHTML", "StartFragment", "EndFragment":
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				off[k] = n
			}
		}
	}
	for _, p := range [][2]string{{"StartFragment", "EndFragment"}, {"StartHTML", "EndHTML"}} {
		s, ok1 := off[p[0]]
		e, ok2 := off[p[1]]
		if ok1 && ok2 && 0 <= s && s <= e && e <= len(d) {
			return bytes.Clone(d[s:e]), true
		}
	}
	return nil, false
}

// uriListLines returns the URIs of a text/uri-list, without comments.
func uriListLines(d []byte) []string {
	var out []string
	for _, l := range strings.Split(string(d), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// DIB header sizes and compressions.
const (
	dibInfoHeader = 40  // BITMAPINFOHEADER
	dibV5Header   = 124 // BITMAPV5HEADER
	biRGB         = 0
	biBitfields   = 3
	lcsSRGB       = 0x73524742 // 'sRGB'
)

// dibV5Encode makes CF_DIBV5 data of img: a BITMAPV5HEADER with
// BI_BITFIELDS masks for straight-alpha BGRA, then bottom-up rows.
func dibV5Encode(img image.Image) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(nrgba, nrgba.Rect, img, b.Min, draw.Src)
	le := binary.LittleEndian
	d := make([]byte, dibV5Header, dibV5Header+4*w*h)
	le.PutUint32(d[0:], dibV5Header)
	le.PutUint32(d[4:], uint32(int32(w)))
	le.PutUint32(d[8:], uint32(int32(h))) // bottom-up
	le.PutUint16(d[12:], 1)               // planes
	le.PutUint16(d[14:], 32)
	le.PutUint32(d[16:], biBitfields)
	le.PutUint32(d[20:], uint32(4*w*h))
	le.PutUint32(d[40:], 0x00ff0000) // red mask
	le.PutUint32(d[44:], 0x0000ff00)
	le.PutUint32(d[48:], 0x000000ff)
	le.PutUint32(d[52:], 0xff000000) // alpha mask
	le.PutUint32(d[56:], lcsSRGB)
	le.PutUint32(d[108:], 4) // LCS_GM_IMAGES
	for y := h - 1; y >= 0; y-- {
		row := nrgba.Pix[y*nrgba.Stride:][:4*w]
		for x := 0; x < 4*w; x += 4 {
			d = append(d, row[x+2], row[x+1], row[x], row[x+3])
		}
	}
	return d
}

// dibDecode reads CF_DIB or CF_DIBV5 data: 24- or 32-bit pixels, BI_RGB
// or BI_BITFIELDS (8-bit masks), bottom-up or top-down. A 32-bit BI_RGB
// image whose alpha bytes are all zero is opaque, as most programs
// write it. ok is false for other formats and malformed data.
func dibDecode(d []byte) (img *image.NRGBA, ok bool) {
	le := binary.LittleEndian
	if len(d) < dibInfoHeader {
		return nil, false
	}
	hs := le.Uint32(d)
	if hs < dibInfoHeader || uint64(hs) > uint64(len(d)) {
		return nil, false
	}
	w, h := int64(int32(le.Uint32(d[4:]))), int64(int32(le.Uint32(d[8:])))
	bpp, comp := le.Uint16(d[14:]), le.Uint32(d[16:])
	topDown := h < 0
	if topDown {
		h = -h
	}
	if w <= 0 || h <= 0 || (bpp != 24 && bpp != 32) || (comp != biRGB && comp != biBitfields) {
		return nil, false
	}
	masks := [4]uint32{0x00ff0000, 0x0000ff00, 0x000000ff, 0}
	off := int64(hs)
	if comp == biBitfields {
		if bpp != 32 {
			return nil, false
		}
		if hs == dibInfoHeader { // the masks follow the header
			if len(d) < dibInfoHeader+12 {
				return nil, false
			}
			masks = [4]uint32{le.Uint32(d[40:]), le.Uint32(d[44:]), le.Uint32(d[48:]), 0}
			off += 12
		} else if hs >= 56 {
			masks = [4]uint32{le.Uint32(d[40:]), le.Uint32(d[44:]), le.Uint32(d[48:]), le.Uint32(d[52:])}
		}
	} else if bpp == 32 {
		masks[3] = 0xff000000
	}
	if comp == biRGB && le.Uint32(d[32:]) != 0 { // a colour table to skip
		off += 4 * int64(le.Uint32(d[32:]))
	}
	stride := (w*int64(bpp)/8 + 3) &^ 3
	if off > int64(len(d)) || stride > int64(len(d)) || stride*h > int64(len(d))-off {
		return nil, false
	}
	shift := func(m uint32) (uint, bool) {
		for s := uint(0); s < 32; s += 8 {
			if m == 0xff<<s {
				return s, true
			}
		}
		return 0, m == 0
	}
	var sh [4]uint
	for i, m := range masks {
		s, ok := shift(m)
		if !ok {
			return nil, false // only byte-aligned 8-bit masks
		}
		sh[i] = s
	}
	out := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
	anyAlpha := false
	for y := range int(h) {
		sy := y
		if !topDown {
			sy = int(h) - 1 - y
		}
		row := d[off+int64(sy)*stride:]
		dst := out.Pix[y*out.Stride:]
		for x := range int(w) {
			var px uint32
			if bpp == 32 {
				px = le.Uint32(row[4*x:])
			} else {
				px = uint32(row[3*x]) | uint32(row[3*x+1])<<8 | uint32(row[3*x+2])<<16
			}
			c := color.NRGBA{uint8(px >> sh[0]), uint8(px >> sh[1]), uint8(px >> sh[2]), 0xff}
			if masks[3] != 0 {
				c.A = uint8(px >> sh[3])
				anyAlpha = anyAlpha || c.A != 0
			}
			dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = c.R, c.G, c.B, c.A
		}
	}
	if masks[3] != 0 && !anyAlpha {
		for i := 3; i < len(out.Pix); i += 4 {
			out.Pix[i] = 0xff
		}
	}
	return out, true
}
