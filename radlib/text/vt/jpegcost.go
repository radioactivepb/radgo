package vt

import "bytes"

// Limits on the scans of a JPEG. Each goes over the whole picture again,
// however little data it has. Programs write one scan, or one for each
// component, and around ten in a progressive file.
const (
	maxJPEGScans        = 4
	maxProgressiveScans = 30
)

// jpegCost is what image/jpeg will do and allocate for a file, as its
// markers tell.
type jpegCost struct {
	scans       int
	progressive bool
	rgb         bool  // the components are not YCbCr, and are converted
	pixels      int64 // of whole blocks
	planes      int64 // samples of all components together
	alloc       int64 // bytes of the planes, which can be larger
	scanned     int64 // samples that the scans go over
	comps       []jpegComp
}

type jpegComp struct {
	id      byte
	samples int64
}

func (c *jpegCost) maxScans() int {
	if c.progressive {
		return maxProgressiveScans
	}
	return maxJPEGScans
}

// work is about how many bytes of pixels a PNG of the same cost has. A
// progressive file is put together once more after its scans.
func (c *jpegCost) work() int64 {
	n := 4*c.pixels + c.scanned
	if c.progressive {
		n += c.planes
	}
	return n
}

// memory is how many bytes decoding takes in all: the coefficients of a
// progressive file, the planes, what CMYK and RGB are converted to, and the
// picture as RGBA, once more if it is to be turned.
func (c *jpegCost) memory(turned bool) int64 {
	n := c.alloc + 4*c.pixels
	if c.progressive {
		n += 4 * c.planes
	}
	if c.rgb || len(c.comps) == 4 {
		n += 4 * c.pixels
	}
	if turned {
		n += 4 * c.pixels
	}
	return n
}

// measureJPEG walks the markers as image/jpeg does, up to the end of the
// picture. What it can't make sense of ends the walk; decoding fails there.
func measureJPEG(raw []byte) (c jpegCost) {
	p := raw[min(2, len(raw)):]
	for {
		i := bytes.IndexByte(p, 0xff)
		if i < 0 {
			return c
		}
		p = p[i:]
		for len(p) > 0 && p[0] == 0xff { // any number of them can come before a marker
			p = p[1:]
		}
		if len(p) == 0 {
			return c
		}
		marker := p[0]
		p = p[1:]
		if marker == 0 || marker >= 0xd0 && marker <= 0xd7 { // data, or a restart
			continue
		}
		if marker == 0xd9 || len(p) < 2 { // the end
			return c
		}
		n := int(p[0])<<8 | int(p[1])
		if n < 2 || n > len(p) {
			return c
		}
		seg := p[2:n]
		p = p[n:]
		switch marker {
		case 0xc0, 0xc1, 0xc2:
			if c.comps != nil || !c.frame(seg) {
				return c
			}
			c.progressive = marker == 0xc2
		case 0xda:
			c.scans++
			if len(seg) == 0 {
				return c
			}
			for i := 1; i < min(1+2*int(seg[0]), len(seg)); i += 2 {
				for _, comp := range c.comps {
					if comp.id == seg[i] {
						c.scanned += comp.samples
					}
				}
			}
		case 0xee: // Adobe's, with transform 0 for RGB
			c.rgb = c.rgb || len(seg) >= 12 && bytes.HasPrefix(seg, []byte("Adobe")) && seg[11] == 0
		}
	}
}

// frame reads the size and the components.
func (c *jpegCost) frame(seg []byte) bool {
	if len(seg) < 6 || len(seg) < 6+3*int(seg[5]) || seg[5] == 0 {
		return false
	}
	h, w := int64(seg[1])<<8|int64(seg[2]), int64(seg[3])<<8|int64(seg[4])
	hv := func(i int) (int64, int64) {
		if seg[5] == 1 { // of a single component they mean nothing
			return 1, 1
		}
		return int64(seg[7+3*i] >> 4), int64(seg[7+3*i] & 15)
	}
	maxH, maxV := int64(1), int64(1)
	for i := range int(seg[5]) {
		a, b := hv(i)
		maxH, maxV = max(maxH, a), max(maxV, b)
	}
	units := ((w + 8*maxH - 1) / (8 * maxH)) * ((h + 8*maxV - 1) / (8 * maxV)) * 64
	c.pixels = units * maxH * maxV
	var ids []byte
	for i := range int(seg[5]) {
		a, b := hv(i)
		c.comps = append(c.comps, jpegComp{seg[6+3*i], units * a * b})
		c.planes += units * a * b
		ids = append(ids, seg[6+3*i])
	}
	c.alloc = c.planes
	if n := len(c.comps); n > 1 {
		y, y1 := hv(0)
		cb, cb1 := hv(1)
		cr, cr1 := hv(min(2, n-1))
		if y != maxH || y1 != maxV || cb*cb1*cr*cr1 != 1 || maxV > 2 {
			// The decoder makes the three planes as large as the picture.
			c.alloc = c.planes + 3*c.pixels
		}
	}
	c.rgb = c.rgb || string(ids) == "RGB"
	return true
}
