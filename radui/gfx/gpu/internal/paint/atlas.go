package paint

import (
	"cmp"
	"hash/maphash"
	"image"
	"maps"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Small masks and pictures share large textures, the pages of an atlas, so
// that a page of text or a row of icons is one draw. A page is filled in
// shelves and emptied as a whole. The pages are only a help: without memory
// for them everything is drawn all the same.

const (
	pageSide = 2048 // or less if the card's textures can't be that large

	maxMask    = 256 // the longest side of a mask in the atlas
	maxPicture = 128 // and of a picture

	// Masks and small pictures that were seen once are remembered for so
	// many frames, and as long again, but no more than so many of them.
	seenFrames = 60
	seenMost   = 32768

	// After the card had no memory for a page, or had to give one up, no
	// page is asked for during so many frames.
	retryFrames = 60
	// An atlas that can't take more has a page emptied at most this often.
	unstickFrames = 30
)

type atlas struct {
	format device.Format
	most   int // pages
	pages  []*page
	after  uint64 // clock before which no new page is asked for

	refused bool   // there was no room, and every page was in use
	unstuck uint64 // clock when a page was last emptied for that
}

type page struct {
	texture device.Texture
	slot    int    // of a coverage page: which of the shaders' textures it is
	born    uint64 // clock when it was last empty
	used    uint64 // clock, as picture.used
	seen    time.Time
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
	if len(a.pages) < a.most && p.clock >= a.after && (!colours || (len(a.pages)+1)*p.pageBytes(a) <= p.limit/2) {
		// Not newTexture: a page mustn't cost pictures their place.
		t, err := p.dev.NewTexture(a.format, p.side, p.side, false)
		if err == nil {
			g := &page{texture: t, born: p.clock}
			for slices.ContainsFunc(a.pages, func(x *page) bool { return x.slot == g.slot }) {
				g.slot++
			}
			a.pages = append(a.pages, g)
			if colours {
				p.size += p.pageBytes(a)
			}
			at, _ := g.place(w, h, p.side)
			return g, at
		}
		a.after = p.clock + retryFrames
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
		a.refused = a.refused || old != nil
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
	maps.DeleteFunc(p.places, func(_ place, x placed) bool { return x.picture != nil && x.page == g })
	g.shelves, g.height, g.born = g.shelves[:0], 0, p.clock
}

// unstick empties the oldest page of a if there was no room lately: what is
// drawn in every frame can hold every page for ever, with little on them
// that is still wanted. No frame may be open. It isn't done often, so that
// what can't all fit isn't uploaded again in every frame.
func (p *Painter) unstick(a *atlas) {
	if !a.refused || len(a.pages) == 0 || p.clock < a.unstuck+unstickFrames {
		return
	}
	a.refused, a.unstuck = false, p.clock
	p.empty(slices.MinFunc(a.pages, func(x, y *page) int { return cmp.Compare(x.born, y.born) }))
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

// hash returns a hash of h rows of n bytes of pix.
func (p *Painter) hash(pix []byte, stride, n, h int) uint64 {
	if stride == n {
		return maphash.Bytes(p.seed, pix[:n*h])
	}
	var m maphash.Hash
	m.SetSeed(p.seed)
	for y := range h {
		m.Write(pix[y*stride:][:n])
	}
	return m.Sum64()
}

// mask returns the page that has the coverage of m, and where it is there,
// which it uploads in c's frame if need be. A mask that is new is only
// noted: what is drawn once, such as a large shadow, mustn't push out
// glyphs. It returns nil if m isn't in the atlas.
func (p *Painter) mask(c *Canvas, m *gfx.Mask) (*page, image.Point) {
	if m.W > maxMask || m.H > maxMask {
		return nil, image.Point{}
	}
	n := m.W
	if m.LCD {
		n *= 3
	}
	k := maskKey{hash: p.hash(m.Pix, m.Stride, n, m.H), w: int32(m.W), h: int32(m.H), lcd: m.LCD}
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.masks[k]
	upload := false
	if x == nil {
		if !p.again(k) {
			return nil, image.Point{}
		}
		g, at := p.room(&p.coverage, n, m.H)
		if g == nil {
			return nil, image.Point{}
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
	return x.page, x.at
}

// again reports whether k was seen lately, and notes that it was. Two sets
// take turns: the older one is forgotten after some frames, or when the
// newer one is full.
func (p *Painter) again(k maskKey) bool {
	if p.clock-p.turned >= seenFrames || len(p.seen) >= seenMost {
		p.seen, p.seenBefore = p.seenBefore, p.seen
		clear(p.seen)
		p.turned = p.clock
	}
	if _, ok := p.seen[k]; ok {
		return true
	}
	if _, ok := p.seenBefore[k]; ok {
		return true
	}
	p.seen[k] = struct{}{}
	return false
}
