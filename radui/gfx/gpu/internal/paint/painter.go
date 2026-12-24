package paint

import (
	"cmp"
	"encoding/binary"
	"hash/maphash"
	"image"
	"math"
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Painter holds what the canvases of a device share: copies of the
// pictures that they draw, and textures for layers. Its methods, and
// canvases, can be used from several goroutines, one canvas from one at a
// time.
type Painter struct {
	dev   device.Device
	limit int // for the pictures, in bytes
	seed  maphash.Seed

	side int // of the atlases' pages

	mu       sync.Mutex
	pictures map[pictureKey]*picture
	size     int // of the pictures
	spare    []spare
	tables   map[uint64][]uint32
	open     map[*Canvas]uint64 // the clock when each open frame began
	dead     []device.Texture   // to be freed when no frame is open
	clock    uint64             // counts frames

	coverage atlas
	colours  atlas
	masks    map[maskKey]*picture // in coverage
	// Masks that were seen once, see again.
	seen, seenBefore map[maskKey]struct{}
}

// Surface.Pix is open to everyone, so only the contents tell whether the
// card has a picture.
type pictureKey struct {
	hash uint64
	w, h int
}

// A picture or mask on the card.
type picture struct {
	texture device.Texture
	page    *page       // that it is on, or nil if the texture is its own
	at      image.Point // its place in the texture
	size    int         // in bytes; 0 on a page
	used    uint64      // clock; open frames that began later don't have it
	by      *Canvas     // whose frame uploads it and isn't submitted yet
}

type spare struct {
	texture device.Texture
	used    uint64 // clock
}

// New returns a painter that keeps pictures of up to limit bytes in all.
// A frame can go beyond it with the pictures that it needs. Small ones go on
// pages that count as a whole; with a limit below twice the size of a page
// they have textures of their own. The pages for masks, up to 16 MiB, are extra.
func New(dev device.Device, limit int) *Painter {
	return &Painter{
		dev: dev, limit: limit, seed: maphash.MakeSeed(),
		side: min(pageSide, dev.Info().MaxTexture), coverage: atlas{format: device.R8, most: 4}, colours: atlas{format: device.BGRA8, most: 2},
		pictures: map[pictureKey]*picture{}, tables: map[uint64][]uint32{}, open: map[*Canvas]uint64{},
		masks: map[maskKey]*picture{}, seen: map[maskKey]struct{}{}, seenBefore: map[maskKey]struct{}{},
	}
}

func (p *Painter) begin(c *Canvas) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clock++
	p.open[c] = p.clock
}

// end is the end of c's frame. ok means that it was submitted.
func (p *Painter) end(c *Canvas, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.open, c)
	p.settle(c, ok)
	if len(p.open) == 0 {
		for _, t := range p.dead {
			t.Free()
		}
		p.dead = nil
	}
	const frames = 60
	p.freeSpares(p.clock - min(p.clock, frames))
	if p.size > p.limit {
		p.evict(p.limit * 3 / 4) // less, so that this doesn't happen in every frame
	}
}

// unused returns the clock before which nothing was used by an open frame.
func (p *Painter) unused() uint64 {
	first := p.clock + 1
	for _, k := range p.open {
		first = min(first, k)
	}
	return first
}

// freeSpares frees the spare textures that weren't used since the clock
// was at before.
func (p *Painter) freeSpares(before uint64) {
	before = min(before, p.unused())
	p.spare = slices.DeleteFunc(p.spare, func(s spare) bool {
		if s.used >= before {
			return false
		}
		s.texture.Free()
		return true
	})
}

// evict drops pictures, those first that weren't used for longest, until
// the others have at most size bytes. Pages of them go as a whole.
func (p *Painter) evict(size int) {
	type old struct {
		used uint64
		key  pictureKey
		page *page // or nil
	}
	var all []old
	unused := p.unused()
	for k, x := range p.pictures {
		if x.page == nil && x.used < unused {
			all = append(all, old{used: x.used, key: k})
		}
	}
	for _, g := range p.colours.pages {
		if g.used < unused {
			all = append(all, old{used: g.used, page: g})
		}
	}
	slices.SortFunc(all, func(a, b old) int { return cmp.Compare(a.used, b.used) })
	for _, x := range all {
		if p.size <= size {
			break
		}
		if x.page != nil {
			p.drop(&p.colours, x.page)
		} else {
			p.forget(x.key).Free()
		}
	}
}

// newTexture makes a texture, if need be with the memory of textures that
// no open frame uses.
func (p *Painter) newTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	t, err := p.dev.NewTexture(f, w, h, target)
	if err == nil || p.dev.Err() != nil {
		return t, err
	}
	p.freeSpares(p.clock + 1)
	p.evict(0)
	unused := p.unused()
	for _, g := range slices.Clone(p.coverage.pages) {
		if g.used < unused {
			p.drop(&p.coverage, g)
		}
	}
	return p.dev.NewTexture(f, w, h, target)
}

// settle notes that c's uploads are on their way, or that they are lost.
func (p *Painter) settle(c *Canvas, ok bool) {
	// Only the masks that c added are looked at: there can be many.
	for _, k := range c.added {
		if x := p.masks[k]; x != nil && x.by == c {
			if x.by = nil; !ok {
				delete(p.masks, k) // its place stays taken until the page is emptied
			}
		}
	}
	c.added = c.added[:0]
	for k, x := range p.pictures {
		if x.by != c {
			continue
		}
		if x.by = nil; !ok {
			// Another frame may have uploaded it for itself.
			if t := p.forget(k); t != nil {
				p.dead = append(p.dead, t)
			}
		}
	}
}

// forget drops a picture and returns the texture that is to be freed, or
// nil if it was on a page.
func (p *Painter) forget(k pictureKey) device.Texture {
	x := p.pictures[k]
	p.size -= x.size
	delete(p.pictures, k)
	if x.page != nil {
		return nil
	}
	return x.texture
}

// Close frees the textures. No canvas may be in use.
func (p *Painter) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range []*atlas{&p.coverage, &p.colours} {
		for len(a.pages) > 0 {
			p.drop(a, a.pages[0])
		}
	}
	for k := range p.pictures {
		p.forget(k).Free()
	}
	for _, s := range p.spare {
		s.texture.Free()
	}
	p.spare = nil
}

// picture returns a texture with the pixels of s, and where they are in
// it. It uploads them in c's frame if the card doesn't have them.
func (p *Painter) picture(c *Canvas, s *gfx.Surface) (device.Texture, image.Point, error) {
	k := pictureKey{w: s.W, h: s.H}
	if n := s.W * 4; s.Stride == n {
		k.hash = maphash.Bytes(p.seed, s.Pix[:n*s.H])
	} else {
		var h maphash.Hash
		h.SetSeed(p.seed)
		for y := range s.H {
			h.Write(s.Pix[y*s.Stride:][:n])
		}
		k.hash = h.Sum64()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.pictures[k]
	if x == nil {
		if s.W <= maxPicture && s.H <= maxPicture {
			if g, at := p.room(&p.colours, s.W, s.H); g != nil {
				x = &picture{texture: g.texture, page: g, at: at, by: c}
			}
		}
		if x == nil {
			t, err := p.newTexture(device.BGRA8, s.W, s.H, false)
			if err != nil {
				return nil, image.Point{}, err
			}
			const least = 64 << 10 // a card gives out no less
			x = &picture{texture: t, size: max(s.W*s.H*4, least), by: c}
		}
		p.pictures[k] = x
		p.size += x.size
		uploadPicture(c.f, x.texture, x.at, s, true)
	} else if x.by != nil && x.by != c {
		// The other frame may be submitted after this one, or never.
		if !c.uploaded[x] {
			c.uploaded[x] = true
			uploadPicture(c.f, x.texture, x.at, s, true)
		}
	}
	if x.used = p.clock; x.page != nil {
		x.page.used = p.clock
	}
	return x.texture, x.at, nil
}

func uploadPicture(f *device.Frame, t device.Texture, at image.Point, s *gfx.Surface, early bool) {
	dst := f.Upload(t, image.Rectangle{Min: at, Max: at.Add(image.Pt(s.W, s.H))}, early)
	n := s.W * 4
	for y := range s.H {
		copy(dst[y*n:], s.Pix[y*s.Stride:][:n])
	}
}

// borrow returns a target of at least w x h pixels, with anything in it.
func (p *Painter) borrow(w, h int) (device.Texture, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Whole steps, so that a layer that grows a little finds the old one.
	const step = 64
	most := p.dev.Info().MaxTexture
	w, h = max(w, min((w+step-1)&^(step-1), most)), max(h, min((h+step-1)&^(step-1), most))
	best := -1
	for i, s := range p.spare {
		z := s.texture.Size()
		if z.X < w || z.Y < h || z.X*z.Y > 4*w*h {
			continue
		}
		if best < 0 || z.X*z.Y < area(p.spare[best].texture) {
			best = i
		}
	}
	if best >= 0 {
		t := p.spare[best].texture
		p.spare = slices.Delete(p.spare, best, best+1)
		return t, nil
	}
	return p.newTexture(device.BGRA8, w, h, true)
}

func area(t device.Texture) int { return t.Size().X * t.Size().Y }

// giveBack takes a borrowed texture. The frame that used it can borrow it
// again, and so can others: whoever borrows writes before reading.
func (p *Painter) giveBack(t device.Texture) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.spare = append(p.spare, spare{t, p.clock})
}

// table returns the colours of a gradient as they go into the paints, or
// nil if it has none.
func (p *Painter) table(stops []gfx.Stop, unpremultiplied, dither bool) (uint64, []uint32) {
	var h maphash.Hash
	h.SetSeed(p.seed)
	var b [12]byte
	for _, s := range stops {
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(s.Offset))
		b[8], b[9], b[10], b[11] = s.Color.R, s.Color.G, s.Color.B, s.Color.A
		h.Write(b[:])
	}
	b[0], b[1] = 0, 0
	if unpremultiplied {
		b[0] = 1
	}
	if dither {
		b[1] = 1
	}
	h.Write(b[:2])
	key := h.Sum64()
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := p.tables[key]; t != nil {
		return key, t
	}
	g := gfx.NewGradientTable(stops, unpremultiplied, dither)
	if g == nil {
		return key, nil
	}
	t := g.Colors[:]
	if g.Fine != nil {
		t = make([]uint32, 0, 2*len(g.Fine))
		for _, c := range g.Fine {
			t = append(t, uint32(c[0])|uint32(c[1])<<16, uint32(c[2])|uint32(c[3])<<16)
		}
	}
	const most = 256
	if len(p.tables) >= most {
		clear(p.tables)
	}
	p.tables[key] = t
	return key, t
}
