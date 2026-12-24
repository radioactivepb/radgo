package paint

import (
	"hash/maphash"
	"image"
	"slices"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Small masks and pictures share large textures, the pages of an atlas, so
// that a page of text or a row of icons is one draw. A page is filled in
// shelves and emptied as a whole.

const (
	pageSide = 2048 // or less if the card's textures can't be that large

	maxMask    = 256 // the longest side of a mask in the atlas
	maxPicture = 128 // and of a picture

	// How many of the latest masks that were seen once are remembered.
	seenMasks = 4096
)

type atlas struct {
	format device.Format
	most   int // pages
	pages  []*page
	full   uint64 // clock when the card had no memory for a page
}

type page struct {
	texture device.Texture
	used    uint64 // clock, as picture.used
	shelves []shelf
	height  int // that the shelves take
}

type shelf struct{ y, h, x int }

// place finds room for w x h texels.
func (g *page) place(w, h, side int) (image.Point, bool) {
	if w > side || h > side {
		return image.Point{}, false
	}
	// Steps of 4, so that glyphs of about one size share a shelf.
	tall := min((h+3)&^3, side)
	best := -1
	for i, s := range g.shelves {
		if s.h >= h && s.x+w <= side && (best < 0 || s.h < g.shelves[best].h) {
			best = i
		}
	}
	// A much taller shelf is only taken if there is no room for a new one.
	if (best < 0 || g.shelves[best].h > tall+tall/4) && g.height+tall <= side {
		best = len(g.shelves)
		g.shelves = append(g.shelves, shelf{y: g.height, h: tall})
		g.height += tall
	}
	if best < 0 {
		return image.Point{}, false
	}
	s := &g.shelves[best]
	at := image.Pt(s.x, s.y)
	s.x += w
	return at, true
}

func (p *Painter) pageBytes(a *atlas) int { return p.side * p.side * a.format.Size() }

// room returns a page of a with w x h free texels for the current frame,
// or nil.
func (p *Painter) room(a *atlas, w, h int) (*page, image.Point) {
	if w > p.side || h > p.side {
		return nil, image.Point{}
	}
	for _, g := range a.pages {
		if at, ok := g.place(w, h, p.side); ok {
			return g, at
		}
	}
	// Pages of pictures count towards the limit. They stay within half of
	// it, as one that eviction takes away in every frame is no help.
	colours := a == &p.colours
	if len(a.pages) < a.most && a.full != p.clock && (!colours || (len(a.pages)+1)*p.pageBytes(a) <= p.limit/2) {
		t, err := p.newTexture(a.format, p.side, p.side, false)
		if err == nil {
			g := &page{texture: t}
			a.pages = append(a.pages, g)
			if colours {
				p.size += p.pageBytes(a)
			}
			at, _ := g.place(w, h, p.side)
			return g, at
		}
		a.full = p.clock // don't ask again for every glyph
	}
	// Empty the page that was used longest ago, unless an open frame can
	// use it: its draws are yet to be carried out.
	var old *page
	for _, g := range a.pages {
		if old == nil || g.used < old.used {
			old = g
		}
	}
	if old == nil || old.used >= p.unused() {
		return nil, image.Point{}
	}
	p.empty(old)
	at, _ := old.place(w, h, p.side)
	return old, at
}

// empty forgets what is on a page.
func (p *Painter) empty(g *page) {
	for k, x := range p.masks {
		if x.page == g {
			delete(p.masks, k)
		}
	}
	for k, x := range p.pictures {
		if x.page == g {
			delete(p.pictures, k)
		}
	}
	g.shelves, g.height = g.shelves[:0], 0
}

// drop frees a page of a.
func (p *Painter) drop(a *atlas, g *page) {
	p.empty(g)
	g.texture.Free()
	a.pages = slices.DeleteFunc(a.pages, func(x *page) bool { return x == g })
	if a == &p.colours {
		p.size -= p.pageBytes(a)
	}
}

// Mask.Pix is open to everyone, as Surface.Pix is, so only the contents
// tell whether the card has a mask.
type maskKey struct {
	hash uint64
	w, h int32
	lcd  bool
}

// mask returns where the coverage of m is in the atlas, which it uploads in
// c's frame if need be. A mask that is new is only noted: what is drawn
// once, such as a large shadow, mustn't push out glyphs. lcd says that the
// three coverages of each pixel are wanted.
func (p *Painter) mask(c *Canvas, m *gfx.Mask, lcd bool) (device.Texture, image.Point, bool) {
	if m.W > maxMask || m.H > maxMask {
		return nil, image.Point{}, false
	}
	n := m.W
	if lcd {
		n *= 3
	}
	k := maskKey{w: int32(m.W), h: int32(m.H), lcd: lcd}
	if m.Stride == n {
		k.hash = maphash.Bytes(p.seed, m.Pix[:n*m.H])
	} else {
		var h maphash.Hash
		h.SetSeed(p.seed)
		for y := range m.H {
			h.Write(m.Pix[y*m.Stride:][:n])
		}
		k.hash = h.Sum64()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.masks[k]
	upload := false
	if x == nil {
		if !p.again(k) {
			return nil, image.Point{}, false
		}
		g, at := p.room(&p.coverage, n, m.H)
		if g == nil {
			return nil, image.Point{}, false
		}
		x = &picture{texture: g.texture, page: g, at: at, by: c}
		p.masks[k] = x
		c.added = append(c.added, k)
		upload = true
	} else if x.by != nil && x.by != c && !c.uploaded[x] {
		// The other frame may be submitted after this one, or never.
		c.uploaded[x] = true
		upload = true
	}
	x.used, x.page.used = p.clock, p.clock
	if upload {
		dst := c.f.Upload(x.texture, image.Rectangle{Min: x.at, Max: x.at.Add(image.Pt(n, m.H))}, true)
		for y := range m.H {
			copy(dst[y*n:], m.Pix[y*m.Stride:][:n])
		}
	}
	return x.texture, x.at, true
}

// again reports whether k was seen lately, and notes that it was. Two sets
// take turns, so that there is no more than so much to remember.
func (p *Painter) again(k maskKey) bool {
	if _, ok := p.seen[k]; ok {
		return true
	}
	if _, ok := p.seenBefore[k]; ok {
		return true
	}
	if len(p.seen) >= seenMasks {
		p.seen, p.seenBefore = p.seenBefore, p.seen
		clear(p.seen)
	}
	p.seen[k] = struct{}{}
	return false
}
