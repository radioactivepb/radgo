package jpx

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
)

// The JP2 file around a codestream, T.800 annex I, and the channels of the
// picture that it describes.

// maxChannels bounds the components of a codestream and the channels that a
// palette makes of them. More than a few are no colours.
const maxChannels = 64

// jp2 is what the boxes of a file say.
type jp2 struct {
	bare         bool // there are none, only a codestream
	space        Space
	ycc          bool // the colours are YCbCr, for RGB
	icc          []byte
	palette      [][]uint32 // the entries of each column
	paletteDepth []int
	maps         []mapping
	defs         []definition
}

// mapping makes a channel of a component, by a column of the palette or as it
// is, I.5.3.5.
type mapping struct {
	comp      int
	byPalette bool
	column    int
}

// definition tells what a channel is for, I.5.3.6.
type definition struct{ channel, kind, of int }

// Kinds of channels, table I.16.
const (
	kindColor         = 0
	kindOpacity       = 1
	kindPremultiplied = 2
)

// codestream finds the codestream in b, and reads the boxes before and after
// it.
func (f *jp2) codestream(b []byte) []byte {
	start := []byte{0xFF, mSOC & 0xFF}
	if bytes.HasPrefix(b, start) {
		f.bare = true
		return b
	}
	var code, head []byte
	boxes(b, func(kind string, b []byte) {
		switch {
		case kind == "jp2h" && head == nil:
			head = b
		case kind == "jp2c" && code == nil:
			code = b
		}
	})
	if !bytes.HasPrefix(code, start) {
		fail("there is no codestream")
	}
	boxes(head, f.headerBox)
	return code
}

// boxes calls do for each box in b, I.4.
func boxes(b []byte, do func(kind string, b []byte)) {
	for len(b) >= 8 {
		n, head := int64(binary.BigEndian.Uint32(b)), int64(8)
		kind := string(b[4:8])
		if n == 1 && len(b) >= 16 {
			n, head = int64(min(binary.BigEndian.Uint64(b[8:]), math.MaxInt64)), 16
		}
		if n == 0 || n > int64(len(b)) { // up to the end, or cut short
			n = int64(len(b))
		}
		if n < head {
			return
		}
		do(kind, b[head:n])
		b = b[n:]
	}
}

func (f *jp2) headerBox(kind string, b []byte) {
	r := &reader{b: b}
	switch kind {
	case "colr":
		// Others may follow for readers that know more, such as those of
		// part 2. The first that says something counts.
		if f.space == SpaceUnknown || f.space == SpaceOther {
			f.colorBox(b)
		}
	case "pclr":
		n, cols := r.u16(), r.u8()
		if n == 0 || n > 1024 || cols == 0 || f.palette != nil {
			fail("the palette is wrong")
		}
		if cols > maxChannels {
			refuse("a palette of many columns")
		}
		for range cols {
			depth := r.u8()&127 + 1
			if depth > 24 {
				refuse("a palette of more than 24 bits")
			}
			f.paletteDepth = append(f.paletteDepth, depth)
		}
		f.palette = make([][]uint32, cols)
		for range n {
			for c, depth := range f.paletteDepth {
				v := uint32(0)
				for range (depth + 7) / 8 {
					v = v<<8 | uint32(r.u8())
				}
				f.palette[c] = append(f.palette[c], min(v, 1<<depth-1))
			}
		}
	case "cmap":
		for r.left() >= 4 {
			if len(f.maps) == maxChannels {
				refuse("more than 64 channels")
			}
			f.maps = append(f.maps, mapping{r.u16(), r.u8() == 1, r.u8()})
		}
	case "cdef":
		n := r.u16()
		for i := 0; i < n && r.left() >= 6; i++ {
			if len(f.defs) == maxChannels {
				refuse("more than 64 channels")
			}
			f.defs = append(f.defs, definition{r.u16(), r.u16(), r.u16()})
		}
	}
}

// colorBox reads a colour specification, I.5.3.3.
func (f *jp2) colorBox(b []byte) {
	if len(b) < 3 {
		return
	}
	switch method := b[0]; method {
	case 1:
		if len(b) < 7 {
			return
		}
		switch binary.BigEndian.Uint32(b[3:]) {
		case 12: // of part 2; PDF asks for it
			f.space = SpaceCMYK
		case 16:
			f.space = SpaceRGB
		case 17:
			f.space = SpaceGray
		case 18:
			f.space, f.ycc = SpaceRGB, true
		default:
			f.space = SpaceOther
		}
	case 2, 3: // an ICC profile, whose bytes 16 to 19 name its colours
		f.space = SpaceOther
		if profile := b[3:]; len(profile) >= 128 {
			switch string(profile[16:20]) {
			case "GRAY":
				f.space = SpaceGray
			case "RGB ":
				f.space = SpaceRGB
			case "CMYK":
				f.space = SpaceCMYK
			}
			f.icc = profile
		}
	default:
		f.space = SpaceOther
	}
}

// channel is where a channel of the result comes from.
type channel struct {
	comp    int
	palette []uint32 // or nil
	depth   int
	opacity bool
}

// chooseChannels works out the channels of the picture, and with them Config.
func (d *decoder) chooseChannels() {
	f := &d.file
	var all []channel
	switch {
	case f.palette == nil || d.opt.Components:
		for i, c := range d.comps {
			all = append(all, channel{comp: i, depth: c.depth})
		}
	default:
		maps := f.maps
		if maps == nil {
			for i := range f.palette {
				maps = append(maps, mapping{0, true, i})
			}
		}
		for _, m := range maps {
			if m.comp >= len(d.comps) || m.byPalette && m.column >= len(f.palette) {
				fail("a channel is missing")
			}
			c := channel{comp: m.comp, depth: d.comps[m.comp].depth}
			if m.byPalette {
				c.palette, c.depth = f.palette[m.column], f.paletteDepth[m.column]
			}
			all = append(all, c)
		}
	}
	d.Space, d.ICC = f.space, slices.Clone(f.icc)
	var opacity *channel
	colors := all
	if d.opt.Components {
		d.Space, d.ICC, f.ycc = SpaceUnknown, nil, false
	} else if f.defs != nil {
		colors, opacity = nil, d.define(all)
		// The colours in the order of their numbers, which start at 1.
		defs := slices.Clone(f.defs)
		slices.SortStableFunc(defs, func(a, b definition) int { return a.of - b.of })
		for _, k := range defs {
			if k.kind == kindColor && k.channel < len(all) && len(colors) < len(all) {
				colors = append(colors, all[k.channel])
			}
		}
	}
	if len(colors) == 0 {
		fail("there are no colours")
	}
	n := d.Space.channels()
	if d.opt.AlphaLast && !d.opt.Components && f.defs == nil {
		k := n
		if k == 0 && d.Space == SpaceUnknown {
			k = map[int]int{2: 1, 4: 3, 5: 4}[len(all)]
		}
		if k > 0 && len(all) > k {
			last := all[len(all)-1]
			colors, opacity = all[:k], &last
		}
	}
	switch {
	case n > 0 && len(colors) >= n:
		colors = colors[:n] // what others are for, the file does not say
	case n > 0:
		d.Space, d.ICC, f.ycc = SpaceUnknown, nil, false
	}
	d.Colors = len(colors)
	d.channels = slices.Clone(colors)
	if opacity != nil {
		d.Alpha = true
		opacity.opacity = true
		d.channels = append(d.channels, *opacity)
	}
	d.needed = make([]bool, len(d.comps))
	for _, c := range d.channels {
		d.needed[c.comp] = true
		d.Depth = min(max(d.Depth, c.depth), 16)
	}
}

// define finds the channel that is the opacity of the whole picture.
func (d *decoder) define(all []channel) *channel {
	colors := 0
	for _, k := range d.file.defs {
		if k.kind == kindColor {
			colors++
		}
	}
	for _, k := range d.file.defs {
		if k.kind != kindOpacity && k.kind != kindPremultiplied || k.channel >= len(all) {
			continue
		}
		if k.of == 0 || k.of == 1 && colors == 1 {
			d.Premultiplied = k.kind == kindPremultiplied
			c := all[k.channel]
			return &c
		}
	}
	return nil
}
