// Package avif decodes AVIF images: still images (including grids, alpha,
// premultiplied alpha and the clap/irot/imir transforms) and image
// sequences (animated AVIF), with ICC, EXIF and XMP metadata.
//
// The container handling follows libavif's reader, and YUV to RGB
// conversion is a port of libavif's built-in converter (the one it uses
// when built without libyuv), so 8-bit output matches libavif exactly.
// AV1 decoding uses radlib-go's video/av1, which is bit-exact with dav1d.
// Decode registers with the standard image package, so image.Decode
// handles "avif" once this package is imported.
//
// Not supported: gain maps (tmap; the base image is decoded), sample
// transforms (sato), image overlays (iovl), the YCgCo-Re/Ro and
// constant-luminance matrices, and AV2.
//
// # Quick start
//
//	import _ "git.radon.win/radon/radlib-go/v2/image/avif" // registers "avif"
//
//	img, format, err := image.Decode(f)
//	if err != nil {
//		return err
//	}
//	fmt.Println(format, img.Bounds())
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package avif

import (
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radlib-go/v2/image/anim"
	"git.radon.win/radon/radlib-go/v2/video/av1"
)

// DefaultMaxPixels bounds an image's area when Decoder.MaxPixels is zero:
// 2^25 pixels (8K UHD fits). A 12-bit 4:4:4 image with alpha at this size
// needs about 800 MB while decoding; an 8-bit 4:2:0 one about 250 MB.
const DefaultMaxPixels = 1 << 25

// DefaultMaxTotalPixels bounds the pixels of all frames DecodeAll returns
// together when Decoder.MaxTotalPixels is zero: 2^27, 512 MB as NRGBA. AV1 can
// repeat a frame in a few bytes, so a tiny file can describe any number
// of full frames.
const DefaultMaxTotalPixels = 1 << 27

var (
	// ErrFormat reports data that is not an AVIF file.
	ErrFormat = errors.New("avif: not an AVIF file")
	// ErrTooLarge reports an image, tile or frame over Decoder.MaxPixels,
	// or (from DecodeAll) frames over MaxTotalPixels together.
	ErrTooLarge = errors.New("avif: image too large")
	errTooBig   = ErrTooLarge
	errGrid     = errors.New("avif: invalid image grid")
	errNoItem   = errors.New("avif: no primary image item")
	errAlpha    = errors.New("avif: alpha plane does not match the colour image")
	errSize     = errors.New("avif: decoded size does not match the declared size")
	errNoPic    = errors.New("avif: sample produced no picture")
)

type errUnsupported string

func (e errUnsupported) Error() string { return "avif: unsupported " + string(e) }

// Info describes an AVIF file.
type Info struct {
	// Width and Height are the displayed size: after the clean aperture
	// crop and rotation, unless the Decoder ignores transforms.
	Width, Height int
	BitDepth      int // 8, 10 or 12
	HasAlpha      bool
	// Premultiplied reports colour stored premultiplied by alpha. Decoded
	// images are always unpremultiplied.
	Premultiplied bool
	Monochrome    bool
	Animated      bool // the image comes from an image sequence track
	Frames        int
	// LoopCount is how many times an animation plays; 0 means forever.
	LoopCount int

	// Colour description (ITU-T H.273 code points) and range, from the
	// colr nclx property or else the AV1 sequence header.
	ColorPrimaries          int
	TransferCharacteristics int
	MatrixCoefficients      int
	FullRange               bool

	// Transforms declared by the file. Rotation is in quarter turns
	// anticlockwise; Mirror is -1 for none, 0 to exchange top and bottom,
	// 1 to exchange left and right; Crop is the clean aperture (empty if
	// absent or invalid).
	Rotation int
	Mirror   int
	Crop     image.Rectangle

	ICC, EXIF, XMP []byte
}

// Decoder holds decoding options. The zero value is ready to use.
type Decoder struct {
	// MaxPixels bounds the area of the image and of every tile and frame.
	// Zero means DefaultMaxPixels. A negative value means no limit
	// (beyond the pixels whose 16-bit NRGBA64 bytes an int can count),
	// for trusted input only: a file of a few hundred bytes can then
	// declare an image large enough to exhaust memory.
	MaxPixels int
	// MaxTotalPixels bounds the sum of the frame areas DecodeAll returns.
	// Zero means DefaultMaxTotalPixels, or no total limit when MaxPixels
	// is negative. A negative value means no total limit, for trusted
	// input only: AV1 can repeat a frame in a few bytes, so a small file
	// can then describe more frames than memory holds.
	MaxTotalPixels int
	// IgnoreTransforms returns pixels as coded, without applying the
	// clap, irot and imir properties.
	IgnoreTransforms bool
}

// noLimitPixels is the pixel limit for a negative MaxPixels or
// MaxTotalPixels: the most pixels whose NRGBA64 bytes (8 per pixel) an
// int can count, so no size computation overflows on 32-bit platforms.
const noLimitPixels = math.MaxInt / 8

func (d *Decoder) max() int {
	switch {
	case d == nil || d.MaxPixels == 0:
		return DefaultMaxPixels
	case d.MaxPixels < 0:
		return noLimitPixels
	}
	return d.MaxPixels
}

func (d *Decoder) maxTotal() int {
	switch {
	case d == nil:
		return DefaultMaxTotalPixels
	case d.MaxTotalPixels > 0:
		return d.MaxTotalPixels
	case d.MaxTotalPixels < 0 || d.MaxPixels < 0:
		return noLimitPixels
	}
	return DefaultMaxTotalPixels
}

func (d *Decoder) ignoreTransforms() bool { return d != nil && d.IgnoreTransforms }

// tileSrc is one coded image: an item (one sample, or one layer set) or a
// track (one sample per frame).
type tileSrc struct {
	samples [][]byte
	op      int
	w, h    int          // declared size
	dec     *av1.Decoder // tracks: the track's decoder
	item    bool         // an item: decoded with the source's shared decoder
}

type gridInfo struct{ rows, cols, w, h int }

// layer is the colour or the alpha image: one tile or a grid of tiles.
type layer struct {
	grid  *gridInfo
	tiles []*tileSrc
	w, h  int
	cfg   av1Config
}

type source struct {
	color, alpha  *layer
	props         []*property // colour item or sample entry properties
	premultiplied bool
	frames        int
	animated      bool
	durations     []time.Duration
	loopCount     int
	exif, xmp     []byte

	// Colour from the first decoded frame's sequence header, used when no
	// nclx property is present.
	// Item tiles are independent intra pictures, so they share decoders
	// (one per operating point) instead of each keeping one alive.
	decs map[int]*av1.Decoder

	seqSet  bool
	seqCP   int
	seqTC   int
	seqMC   int
	seqFull bool
}

func hasBrand(major string, brands []string, b string) bool {
	if major == b {
		return true
	}
	for _, x := range brands {
		if x == b {
			return true
		}
	}
	return false
}

// open parses the file and selects what to decode, as avifDecoderParse
// and avifDecoderReset do with AVIF_DECODER_SOURCE_AUTO.
func (d *Decoder) open(data []byte) (*source, error) {
	var (
		major          string
		brands         []string
		ftyp           bool
		m              *meta
		tracks         []*track
		needMeta       bool
		needMoov       bool
		metaOK, moovOK bool
	)
	rest, pos := data, 0
	for len(rest) > 0 {
		if ftyp && (!needMeta || metaOK) && (!needMoov || moovOK) {
			break
		}
		bx, n, err := nextBox(rest, pos, true)
		if err != nil {
			if !ftyp {
				return nil, ErrFormat
			}
			if bx.typ == "meta" || bx.typ == "moov" || bx.typ == "ftyp" || err == errBox {
				return nil, err
			}
			break // a truncated box we do not need
		}
		rest, pos = rest[n:], pos+n
		if bx.typ != "ftyp" && !ftyp {
			switch bx.typ {
			case "meta", "moov", "free", "skip", "mdat":
				return nil, ErrFormat
			}
		}
		switch bx.typ {
		case "ftyp":
			if ftyp {
				return nil, errBox
			}
			if len(bx.data) < 8 || (len(bx.data)-8)%4 != 0 {
				return nil, ErrFormat
			}
			major = string(bx.data[:4])
			for b := bx.data[8:]; len(b) >= 4; b = b[4:] {
				brands = append(brands, string(b[:4]))
			}
			needMeta = hasBrand(major, brands, "avif")
			needMoov = hasBrand(major, brands, "avis")
			if !needMeta && !needMoov {
				return nil, ErrFormat
			}
			ftyp = true
		case "meta":
			if m != nil {
				return nil, errBox
			}
			mm, err := parseMeta(bx)
			if err != nil {
				return nil, err
			}
			m, metaOK = mm, true
		case "moov":
			if moovOK {
				return nil, errBox
			}
			ts, err := parseMoov(bx)
			if err != nil {
				return nil, err
			}
			tracks, moovOK = ts, true
		}
	}
	if !ftyp {
		return nil, ErrFormat
	}
	if (needMeta && !metaOK) || (needMoov && !moovOK) {
		return nil, errTrunc
	}
	useTracks := false
	switch {
	case major == "avis":
		useTracks = true
	case major == "avif":
	default:
		useTracks = len(tracks) > 0
	}
	if m == nil {
		m = &meta{byID: map[uint32]*item{}}
	}
	if err := d.checkItemSizes(m); err != nil {
		return nil, err
	}
	if useTracks {
		return d.trackSource(data, tracks)
	}
	return d.itemSource(data, m)
}

// checkItemSizes reads ispe into every item that could be decoded.
func (d *Decoder) checkItemSizes(m *meta) error {
	for _, it := range m.items {
		if it.skipped() {
			continue
		}
		if p := findProp(it.props, "ispe"); p != nil {
			if p.w == 0 || p.h == 0 {
				return errBox
			}
			if uint64(p.w)*uint64(p.h) > uint64(d.max()) {
				return errTooBig
			}
			it.width, it.height = p.w, p.h
		} else if a := findProp(it.props, "auxC"); a == nil || !isAlphaURN(a.auxType) {
			return errBox
		}
	}
	return nil
}

func isAlphaURN(s string) bool {
	return s == "urn:mpeg:mpegB:cicp:systems:auxiliary:alpha" || s == "urn:mpeg:hevc:2015:auxid:1"
}

// itemData returns an item's bytes, joined from its extents.
func itemData(data []byte, m *meta, it *item) ([]byte, error) {
	if len(it.extents) == 0 {
		return nil, errTrunc
	}
	src := data
	if it.idat {
		if len(m.idat) == 0 {
			return nil, errBox
		}
		src = m.idat
	}
	if it.size > uint64(len(src)) {
		return nil, errTrunc
	}
	if len(it.extents) == 1 {
		e := it.extents[0]
		if e.off > uint64(len(src)) || e.n > uint64(len(src))-e.off {
			return nil, errTrunc
		}
		return src[e.off : e.off+e.n : e.off+e.n], nil
	}
	// Extents may overlap, within an item and across items, so every
	// grid tile could claim the whole file. Distinct bytes of the file
	// can only be joined once: refuse a file whose joined copies
	// together pass its size (#412). Single extents alias the file.
	if it.size > uint64(len(data))-m.joined {
		return nil, ErrTooLarge
	}
	m.joined += it.size
	out := make([]byte, 0, it.size)
	for _, e := range it.extents {
		if e.off > uint64(len(src)) || e.n > uint64(len(src))-e.off {
			return nil, errTrunc
		}
		out = append(out, src[e.off:e.off+e.n]...)
	}
	return out, nil
}

// itemTile builds the decode input of an av01 item (avifCodecDecodeInputFillFromDecoderItem
// with progressive decoding off).
func itemTile(data []byte, m *meta, it *item) (*tileSrc, error) {
	b, err := itemData(data, m, it)
	if err != nil {
		return nil, err
	}
	t := &tileSrc{w: int(it.width), h: int(it.height), item: true}
	if p := findProp(it.props, "a1op"); p != nil {
		t.op = int(p.opIndex)
	}
	if ls := findProp(it.props, "lsel"); ls != nil && ls.layerID != 0xFFFF {
		size := uint64(len(b))
		if lx := findProp(it.props, "a1lx"); lx != nil {
			var sizes []uint64
			rem := size
			for _, l := range lx.a1lx {
				if l == 0 {
					break
				}
				if uint64(l) >= rem {
					return nil, errBox
				}
				sizes = append(sizes, uint64(l))
				rem -= uint64(l)
			}
			sizes = append(sizes, rem)
			if int(ls.layerID) >= len(sizes) {
				return nil, errBox
			}
			size = 0
			for _, s := range sizes[:ls.layerID+1] {
				size += s
			}
		}
		b = b[:size]
	} else if lx := findProp(it.props, "a1lx"); lx != nil {
		// Validate the layer sizes as libavif does even when decoding the
		// item whole.
		rem := uint64(len(b))
		for _, l := range lx.a1lx {
			if l == 0 {
				break
			}
			if uint64(l) >= rem {
				return nil, errBox
			}
			rem -= uint64(l)
		}
	}
	t.samples = [][]byte{b}
	return t, nil
}

func parseGrid(b []byte, max int) (*gridInfo, error) {
	r := &reader{b: b}
	if r.u8() != 0 {
		return nil, errUnsupported("grid version")
	}
	flags := r.u8()
	g := &gridInfo{rows: int(r.u8()) + 1, cols: int(r.u8()) + 1}
	if flags&1 != 0 {
		g.w, g.h = int(r.u32()), int(r.u32())
	} else {
		g.w, g.h = int(r.u16()), int(r.u16())
	}
	if r.bad || len(r.b) != 0 {
		return nil, errBox
	}
	if g.w == 0 || g.h == 0 {
		return nil, errGrid
	}
	if uint64(g.w)*uint64(g.h) > uint64(max) {
		return nil, errTooBig
	}
	return g, nil
}

// itemLayer builds the colour or alpha layer of an item.
func (d *Decoder) itemLayer(data []byte, m *meta, it *item, g *gridInfo) (*layer, error) {
	l := &layer{w: int(it.width), h: int(it.height)}
	if it.typ != "grid" {
		if p := findProp(it.props, "av1C"); p != nil {
			l.cfg = p.av1C
		} else {
			return nil, errBox
		}
		t, err := itemTile(data, m, it)
		if err != nil {
			return nil, err
		}
		l.tiles = []*tileSrc{t}
		return l, nil
	}
	l.grid = g
	if len(it.dimg) != g.rows*g.cols {
		return nil, errGrid
	}
	var first *item
	for _, id := range it.dimg {
		ti := m.byID[id]
		if ti == nil || ti.typ != "av01" || ti.unsupportedEssential {
			return nil, errGrid
		}
		cfg := findProp(ti.props, "av1C")
		if cfg == nil {
			return nil, errGrid
		}
		if first == nil {
			first = ti
			l.cfg = cfg.av1C
		} else if cfg.av1C != l.cfg {
			return nil, errBox
		}
		if uint64(ti.width)*uint64(ti.height) > uint64(d.max()) {
			return nil, errTooBig
		}
		t, err := itemTile(data, m, ti)
		if err != nil {
			return nil, err
		}
		l.tiles = append(l.tiles, t)
	}
	return l, nil
}

func (d *Decoder) itemSource(data []byte, m *meta) (*source, error) {
	if m.primary == 0 {
		return nil, errNoItem
	}
	var color *item
	for _, it := range m.items {
		if !it.skipped() && it.id == m.primary {
			color = it
		}
	}
	if color == nil {
		return nil, errNoItem
	}
	var cg *gridInfo
	if color.typ == "grid" {
		b, err := itemData(data, m, color)
		if err != nil {
			return nil, err
		}
		if cg, err = parseGrid(b, d.max()); err != nil {
			return nil, err
		}
	}
	s := &source{props: color.props, frames: 1, durations: []time.Duration{0}}
	var err error
	if s.color, err = d.itemLayer(data, m, color, cg); err != nil {
		return nil, err
	}
	if color.typ == "grid" {
		// The grid item adopts its first tile's av1C (avifDecoderAdoptGridTileCodecType).
		if findProp(s.props, "av1C") == nil {
			p := &property{typ: "av1C", av1C: s.color.cfg}
			s.props = append(append([]*property(nil), s.props...), p)
		}
	}

	// Alpha (avifMetaFindAlphaItem).
	alpha, synth, err := findAlpha(m, color, cg)
	if err != nil {
		return nil, err
	}
	if alpha != nil {
		if synth != nil {
			l := &layer{grid: cg, w: int(color.width), h: int(color.height)}
			for i, ti := range synth {
				if i == 0 {
					p := findProp(ti.props, "av1C")
					if p == nil {
						return nil, errGrid
					}
					l.cfg = p.av1C
				}
				if ti.width == 0 {
					return nil, errGrid
				}
				t, err := itemTile(data, m, ti)
				if err != nil {
					return nil, err
				}
				l.tiles = append(l.tiles, t)
			}
			s.alpha = l
		} else {
			var ag *gridInfo
			if alpha.typ == "grid" {
				b, err := itemData(data, m, alpha)
				if err != nil {
					return nil, err
				}
				if ag, err = parseGrid(b, d.max()); err != nil {
					return nil, err
				}
			}
			if alpha.width == 0 && alpha.height == 0 {
				alpha.width, alpha.height = color.width, color.height
			}
			if s.alpha, err = d.itemLayer(data, m, alpha, ag); err != nil {
				return nil, err
			}
		}
		s.premultiplied = color.refers("prem", alpha.id)
	}
	s.exif, s.xmp = findMetadata(data, m, color.id)
	return s, nil
}

// findAlpha returns the alpha item of color. For a grid whose tiles each
// have an alpha item, it returns a stand-in item and the alpha tiles in
// grid order.
func findAlpha(m *meta, color *item, g *gridInfo) (*item, []*item, error) {
	isAlphaOf := func(it *item, id uint32) bool {
		if !it.refers("auxl", id) {
			return false
		}
		p := findProp(it.props, "auxC")
		return p != nil && isAlphaURN(p.auxType)
	}
	for _, it := range m.items {
		if !it.skipped() && isAlphaOf(it, color.id) {
			return it, nil, nil
		}
	}
	if color.typ != "grid" || g == nil {
		return nil, nil, nil
	}
	n := g.rows * g.cols
	tiles := make([]*item, n)
	// Index the tiles and their alpha items once: a grid may have tens of
	// thousands of tiles, and scanning every item for each one is
	// quadratic (#411).
	tileIdx := make(map[uint32]int, len(color.dimg))
	for i, id := range color.dimg {
		tileIdx[id] = i
	}
	alphas := map[uint32][]*item{}
	for _, a := range m.items {
		if p := findProp(a.props, "auxC"); p == nil || !isAlphaURN(p.auxType) {
			continue
		}
		for _, r := range a.refs {
			if _, ok := tileIdx[r.to]; !ok || r.typ != "auxl" {
				continue
			}
			if l := alphas[r.to]; len(l) == 0 || l[len(l)-1] != a {
				alphas[r.to] = append(l, a)
			}
		}
	}
	count := 0
	for _, it := range m.items {
		idx, ok := tileIdx[it.id]
		if !ok {
			continue
		}
		as := alphas[it.id]
		if len(as) == 0 {
			return nil, nil, nil
		}
		if len(as) > 1 || idx >= n || tiles[idx] != nil {
			return nil, nil, errGrid
		}
		tiles[idx] = as[0]
		count++
	}
	if count != n {
		return nil, nil, errGrid
	}
	return &item{}, tiles, nil
}

// findMetadata returns the Exif (from its TIFF header) and XMP items that
// describe item id (all items when id is 0).
func findMetadata(data []byte, m *meta, id uint32) (exif, xmp []byte) {
	for _, it := range m.items {
		if it.size == 0 || it.unsupportedEssential || (id != 0 && !it.refers("cdsc", id)) {
			continue
		}
		switch {
		case it.typ == "Exif":
			b, err := itemData(data, m, it)
			if err != nil || len(b) < 4 {
				continue
			}
			off := uint64(b[0])<<24 | uint64(b[1])<<16 | uint64(b[2])<<8 | uint64(b[3])
			b = b[4:]
			if off < uint64(len(b)) {
				b = b[off:]
			}
			exif = b
		case it.typ == "mime" && it.contentType == "application/rdf+xml":
			if b, err := itemData(data, m, it); err == nil {
				xmp = b
			}
		}
	}
	return
}

func (d *Decoder) trackSource(data []byte, tracks []*track) (*source, error) {
	usable := func(t *track) ([]*property, bool) {
		if !t.stbl || t.id == 0 || len(t.chunks) == 0 {
			return nil, false
		}
		return t.av1Props()
	}
	var color *track
	var props []*property
	for _, t := range tracks {
		if p, ok := usable(t); ok && !t.hasRef("auxl") {
			color, props = t, p
			break
		}
	}
	if color == nil {
		return nil, errUnsupported("file: no AV1 colour track")
	}
	var alpha *track
	for _, t := range tracks {
		p, ok := usable(t)
		if !ok {
			continue
		}
		if a := findProp(p, "auxi"); a != nil && !isAlphaURN(a.auxType) {
			continue
		}
		if t.refers("auxl", color.id) {
			alpha = t
			break
		}
	}
	if uint64(color.width)*uint64(color.height) > uint64(d.max()) {
		return nil, errTooBig
	}
	s := &source{props: props, animated: true}
	mk := func(t *track, props []*property) (*layer, error) {
		cfg := findProp(props, "av1C")
		if cfg == nil {
			return nil, errBox
		}
		ss, err := t.samples(len(data))
		if err != nil {
			return nil, err
		}
		ts := &tileSrc{w: int(t.width), h: int(t.height)}
		for _, x := range ss {
			ts.samples = append(ts.samples, data[x.off:x.off+x.n:x.off+x.n])
		}
		return &layer{tiles: []*tileSrc{ts}, w: ts.w, h: ts.h, cfg: cfg.av1C}, nil
	}
	var err error
	if s.color, err = mk(color, props); err != nil {
		return nil, err
	}
	s.frames = len(s.color.tiles[0].samples)
	if alpha != nil {
		ap, _ := alpha.av1Props()
		if uint64(alpha.width)*uint64(alpha.height) > uint64(d.max()) {
			return nil, errTooBig
		}
		if s.alpha, err = mk(alpha, ap); err != nil {
			return nil, err
		}
		s.premultiplied = color.refers("prem", alpha.id)
	}
	deltas := color.deltas(s.frames)
	for i := 0; i < s.frames; i++ {
		var dur time.Duration
		if color.timescale > 0 {
			dur = time.Duration(float64(deltas[i]) / float64(color.timescale) * float64(time.Second))
		}
		s.durations = append(s.durations, dur)
	}
	switch rc := color.repCount; {
	case rc < 0 || rc >= 1<<30:
		s.loopCount = 0
	default:
		s.loopCount = rc + 1
	}
	if color.meta != nil {
		s.exif, s.xmp = findMetadata(data, color.meta, 0)
	}
	return s, nil
}

func (t *track) refers(typ string, id uint32) bool {
	for _, r := range t.refs {
		if r.typ == typ && r.to == id {
			return true
		}
	}
	return false
}

func (t *track) hasRef(typ string) bool {
	for _, r := range t.refs {
		if r.typ == typ {
			return true
		}
	}
	return false
}

// decodeTile decodes frame k of a tile and returns its last shown picture.
func (d *Decoder) decodeTile(s *source, t *tileSrc, k int) (*av1.Frame, error) {
	dec := t.dec
	if t.item {
		if s.decs == nil {
			s.decs = map[int]*av1.Decoder{}
		}
		dec = s.decs[t.op]
		if dec == nil {
			dec = &av1.Decoder{MaxPixels: d.max(), OperatingPoint: t.op}
			s.decs[t.op] = dec
		}
	} else if dec == nil {
		dec = &av1.Decoder{MaxPixels: d.max(), OperatingPoint: t.op}
		t.dec = dec
	}
	if k >= len(t.samples) {
		return nil, errTrunc
	}
	fs, err := dec.Decode(t.samples[k])
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		return nil, errNoPic
	}
	f := fs[len(fs)-1]
	if f.Width != t.w || f.Height != t.h {
		return nil, errSize
	}
	return f, nil
}

// decodeLayer decodes frame k of a layer into planes. For alpha only the
// Y plane is kept, converted to full range.
func (d *Decoder) decodeLayer(s *source, l *layer, k int, alpha bool) (*planes, *av1.Frame, error) {
	if l.grid == nil {
		f, err := d.decodeTile(s, l.tiles[0], k)
		if err != nil {
			return nil, nil, err
		}
		p := framePlanes(f)
		if alpha {
			alphaToFull(p, f.FullRange)
		}
		return p, f, nil
	}
	g := l.grid
	var out *planes
	var first *av1.Frame
	for i, t := range l.tiles {
		f, err := d.decodeTile(s, t, k)
		if err != nil {
			return nil, nil, err
		}
		if i == 0 {
			first = f
			tw, th := f.Width, f.Height
			if tw*g.cols < g.w || th*g.rows < g.h || tw*(g.cols-1) >= g.w || th*(g.rows-1) >= g.h {
				return nil, nil, errGrid
			}
			if tw < 64 || th < 64 {
				return nil, nil, errGrid
			}
			if !f.Monochrome && f.SubsamplingX == 1 && (g.w%2 != 0 || tw%2 != 0) {
				return nil, nil, errGrid
			}
			if !f.Monochrome && f.SubsamplingY == 1 && (g.h%2 != 0 || th%2 != 0) {
				return nil, nil, errGrid
			}
			out = newPlanes(g.w, g.h, f, alpha)
		} else if f.Width != first.Width || f.Height != first.Height || f.BitDepth != first.BitDepth ||
			f.Monochrome != first.Monochrome || f.SubsamplingX != first.SubsamplingX || f.SubsamplingY != first.SubsamplingY ||
			f.FullRange != first.FullRange || f.ColorPrimaries != first.ColorPrimaries ||
			f.TransferCharacteristics != first.TransferCharacteristics || f.MatrixCoefficients != first.MatrixCoefficients {
			return nil, nil, errGrid
		}
		x0, y0 := (i%g.cols)*first.Width, (i/g.cols)*first.Height
		w, h := min(first.Width, g.w-x0), min(first.Height, g.h-y0)
		copyPlane(out.y, out.ys, x0, y0, f.Y, f.YStride, w, h)
		if !alpha && !out.mono {
			sx, sy := out.subX, out.subY
			cw, ch := (w+sx)>>sx, (h+sy)>>sy
			copyPlane(out.u, out.cs, x0>>sx, y0>>sy, f.U, f.CStride, cw, ch)
			copyPlane(out.v, out.cs, x0>>sx, y0>>sy, f.V, f.CStride, cw, ch)
		}
	}
	if alpha {
		alphaToFull(out, first.FullRange)
	}
	return out, first, nil
}

func copyPlane(dst []uint16, ds, x0, y0 int, src []uint16, ss, w, h int) {
	for y := 0; y < h; y++ {
		copy(dst[(y0+y)*ds+x0:(y0+y)*ds+x0+w], src[y*ss:y*ss+w])
	}
}

func newPlanes(w, h int, f *av1.Frame, alpha bool) *planes {
	p := &planes{w: w, h: h, depth: f.BitDepth, subX: f.SubsamplingX, subY: f.SubsamplingY, mono: f.Monochrome || alpha}
	p.ys = w
	p.y = make([]uint16, w*h)
	if !p.mono {
		cw, ch := (w+p.subX)>>p.subX, (h+p.subY)>>p.subY
		p.cs = cw
		p.u = make([]uint16, cw*ch)
		p.v = make([]uint16, cw*ch)
	}
	return p
}

func framePlanes(f *av1.Frame) *planes {
	return &planes{
		w: f.Width, h: f.Height, depth: f.BitDepth,
		subX: f.SubsamplingX, subY: f.SubsamplingY, mono: f.Monochrome,
		y: f.Y, u: f.U, v: f.V, ys: f.YStride, cs: f.CStride,
	}
}

// alphaToFull converts a limited-range alpha plane to full range
// (avifLimitedToFullY). The plane is copied first: it may be a decoder's.
func alphaToFull(p *planes, full bool) {
	if full {
		return
	}
	var lo, hi, fm int
	switch p.depth {
	case 8:
		lo, hi, fm = 16, 235, 255
	case 10:
		lo, hi, fm = 64, 940, 1023
	case 12:
		lo, hi, fm = 256, 3760, 4095
	default:
		return
	}
	y := make([]uint16, p.w*p.h)
	for j := 0; j < p.h; j++ {
		for i := 0; i < p.w; i++ {
			v := int(p.y[j*p.ys+i])
			v = ((v-lo)*fm + (hi-lo)/2) / (hi - lo)
			y[j*p.w+i] = uint16(max(0, min(v, fm)))
		}
	}
	p.y, p.ys = y, p.w
}

// colour fills in the colour description of p from the source.
func (s *source) colour(p *planes, f *av1.Frame) {
	if !s.seqSet {
		s.seqSet = true
		s.seqCP, s.seqTC, s.seqMC, s.seqFull = f.ColorPrimaries, f.TransferCharacteristics, f.MatrixCoefficients, f.FullRange
	}
	p.cp, p.mc, p.fullRange = s.seqCP, s.seqMC, s.seqFull
	for _, pr := range s.props {
		if pr.typ == "colr" && pr.nclx {
			p.cp, p.mc, p.fullRange = int(pr.cp), int(pr.mc), pr.fullRange
			break
		}
	}
}

// decodeFrame decodes frame k to RGBA at the given output depth (8 or 16).
func (d *Decoder) decodeFrame(s *source, k, outDepth int) (image.Image, error) {
	p, f, err := d.decodeLayer(s, s.color, k, false)
	if err != nil {
		return nil, err
	}
	if p.w != s.color.w || p.h != s.color.h {
		return nil, errSize
	}
	s.colour(p, f)
	if s.alpha != nil {
		a, _, err := d.decodeLayer(s, s.alpha, k, true)
		if err != nil {
			return nil, err
		}
		if a.w != p.w || a.h != p.h || a.depth != p.depth {
			return nil, errAlpha
		}
		p.a, p.as = a.y, a.ys
		p.premultiplied = s.premultiplied
	}
	if outDepth == 0 {
		outDepth = 8
		if p.depth > 8 {
			outDepth = 16
		}
	}
	img, err := p.toRGBA(outDepth)
	if err != nil {
		return nil, err
	}
	if !d.ignoreTransforms() {
		img = transform(img, s.props)
	}
	return img, nil
}

// info describes the source without decoding pixels.
func (d *Decoder) info(s *source) *Info {
	in := &Info{
		Width: s.color.w, Height: s.color.h, BitDepth: s.color.cfg.depth(),
		HasAlpha: s.alpha != nil, Premultiplied: s.alpha != nil && s.premultiplied,
		Monochrome: s.color.cfg.mono != 0, Animated: s.animated, Frames: s.frames,
		LoopCount: s.loopCount, Mirror: -1, EXIF: s.exif, XMP: s.xmp,
		ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2,
	}
	if s.seqSet {
		in.ColorPrimaries, in.TransferCharacteristics, in.MatrixCoefficients, in.FullRange = s.seqCP, s.seqTC, s.seqMC, s.seqFull
	}
	for _, p := range s.props {
		switch {
		case p.typ == "colr" && p.nclx:
			in.ColorPrimaries, in.TransferCharacteristics, in.MatrixCoefficients = int(p.cp), int(p.tc), int(p.mc)
			in.FullRange = p.fullRange
		case p.typ == "colr" && p.icc != nil && in.ICC == nil:
			in.ICC = p.icc
		case p.typ == "irot":
			in.Rotation = int(p.angle)
		case p.typ == "imir":
			in.Mirror = int(p.axis)
		case p.typ == "clap":
			if r, ok := clapRect(p.clap, s.color.w, s.color.h); ok {
				in.Crop = r
			}
		}
	}
	if !d.ignoreTransforms() {
		w, h := s.color.w, s.color.h
		if !in.Crop.Empty() {
			w, h = in.Crop.Dx(), in.Crop.Dy()
		}
		if in.Rotation%2 == 1 {
			w, h = h, w
		}
		in.Width, in.Height = w, h
	}
	return in
}

// clapRect is avifCropRectFromCleanApertureBox.
func clapRect(c [8]uint32, w, h int) (image.Rectangle, bool) {
	wN, wD, hN, hD := int64(int32(c[0])), int64(int32(c[1])), int64(int32(c[2])), int64(int32(c[3]))
	xN, xD, yN, yD := int64(int32(c[4])), int64(int32(c[5])), int64(int32(c[6])), int64(int32(c[7]))
	if wD <= 0 || hD <= 0 || xD <= 0 || yD <= 0 || wN < 0 || hN < 0 || wN%wD != 0 || hN%hD != 0 {
		return image.Rectangle{}, false
	}
	cw, ch := wN/wD, hN/hD
	// crop = dim/2 + off - clap/2 = (dim*offD + 2*offN - clap*offD) / (2*offD)
	cx := func(dim, clap, n, d int64) (int64, bool) {
		num := dim*d + 2*n - clap*d
		den := 2 * d
		if num%den != 0 || num < 0 {
			return 0, false
		}
		return num / den, true
	}
	x, ok1 := cx(int64(w), cw, xN, xD)
	y, ok2 := cx(int64(h), ch, yN, yD)
	if !ok1 || !ok2 || cw == 0 || ch == 0 || x+cw > int64(w) || y+ch > int64(h) {
		return image.Rectangle{}, false
	}
	return image.Rect(int(x), int(y), int(x+cw), int(y+ch)), true
}

// Parse reads an AVIF file's structure and metadata without decoding
// pixels. The colour description falls back to "unspecified" (2) when no
// nclx property is present, since it then lives in the AV1 bitstream.
func (d *Decoder) Parse(data []byte) (*Info, error) {
	s, err := d.open(data)
	if err != nil {
		return nil, err
	}
	return d.info(s), nil
}

// DecodeImage decodes a still image, or the first frame of an image
// sequence. The result is an *image.NRGBA for 8-bit images and an
// *image.NRGBA64 for 10- and 12-bit ones.
func (d *Decoder) DecodeImage(data []byte) (image.Image, *Info, error) {
	s, err := d.open(data)
	if err != nil {
		return nil, nil, err
	}
	img, err := d.decodeFrame(s, 0, 0)
	if err != nil {
		return nil, nil, err
	}
	return img, d.info(s), nil
}

// DecodeAll decodes every frame as 8-bit NRGBA. A still image gives one
// frame.
func (d *Decoder) DecodeAll(data []byte) (*anim.Animation, *Info, error) {
	s, err := d.open(data)
	if err != nil {
		return nil, nil, err
	}
	// Divide rather than multiply: with no MaxPixels limit, frames times
	// a frame's area can overflow a uint64.
	if area := uint64(s.color.w) * uint64(s.color.h); area > 0 && uint64(s.frames) > uint64(d.maxTotal())/area {
		return nil, nil, errTooBig
	}
	a := &anim.Animation{LoopCount: s.loopCount}
	for k := 0; k < s.frames; k++ {
		img, err := d.decodeFrame(s, k, 8)
		if err != nil {
			return nil, nil, err
		}
		a.Frames = append(a.Frames, anim.Frame{Image: img.(*image.NRGBA), Duration: s.durations[k], Blend: anim.BlendSource})
	}
	in := d.info(s)
	a.Width, a.Height = in.Width, in.Height
	return a, in, nil
}

// Decode decodes an AVIF image (the first frame of a sequence).
func Decode(r io.Reader) (image.Image, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	img, _, err := (&Decoder{}).DecodeImage(data)
	return img, err
}

// DecodeConfig returns an AVIF image's displayed size and colour model.
func DecodeConfig(r io.Reader) (image.Config, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return image.Config{}, err
	}
	in, err := (&Decoder{}).Parse(data)
	if err != nil {
		return image.Config{}, err
	}
	cm := color.NRGBAModel
	if in.BitDepth > 8 {
		cm = color.NRGBA64Model
	}
	return image.Config{ColorModel: cm, Width: in.Width, Height: in.Height}, nil
}

func init() {
	image.RegisterFormat("avif", "????ftypavif", Decode, DecodeConfig)
	image.RegisterFormat("avif", "????ftypavis", Decode, DecodeConfig)
}
