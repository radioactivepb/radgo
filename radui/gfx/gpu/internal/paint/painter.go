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
// pictures that they draw, blurred shadows, and textures for layers. Its
// methods, and canvases, can be used from several goroutines, one canvas
// from one at a time.
type Painter struct {
	dev   device.Device
	limit int // for the pictures, in bytes
	seed  maphash.Seed

	mu       sync.Mutex
	pictures map[pictureKey]*picture
	size     int // of the pictures
	shadows  int // bytes of the shadows that are with them
	spare    []spare
	tables   map[uint64][]uint32
	open     map[*Canvas]uint64 // the clock when each open frame began
	dead     []device.Texture   // to be freed when no frame is open
	clock    uint64             // counts frames
}

// Surface.Pix is open to everyone, so only the contents tell whether the
// card has a picture. A shadow's blurred shape is kept in the same way:
// hash is that of the shape, sigma that of the blur.
type pictureKey struct {
	hash  uint64
	w, h  int
	sigma float64 // 0 for a picture
}

type picture struct {
	texture device.Texture
	size    int
	used    uint64          // clock; open frames that began later don't have it
	by      *Canvas         // whose frame makes it and isn't submitted yet
	full    image.Rectangle // of a shadow: see paintShadow
}

const (
	shadowLimit = 32 << 20 // bytes that shadows are kept in
	leastSize   = 64 << 10 // a card gives out no less
)

type spare struct {
	texture device.Texture
	used    uint64 // clock
}

// New returns a painter that keeps pictures of up to limit bytes in all.
// A frame can go beyond it with the pictures that it needs.
func New(dev device.Device, limit int) *Painter {
	return &Painter{
		dev: dev, limit: limit, seed: maphash.MakeSeed(),
		pictures: map[pictureKey]*picture{}, tables: map[uint64][]uint32{}, open: map[*Canvas]uint64{},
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
	old := p.clock - min(p.clock, frames)
	p.freeSpares(old)
	// Shadows that weren't drawn in them go too.
	old = min(old, p.unused())
	for k, x := range p.pictures {
		if k.sigma != 0 && x.used < old {
			p.forget(k).Free()
		}
	}
	// Less than the limits, so that this doesn't happen in every frame.
	if p.size > p.limit {
		p.evict(false, p.limit*3/4)
	}
	if p.shadows > shadowLimit {
		p.evict(true, shadowLimit*3/4)
	}
}

// CacheBytes returns the bytes of the card's memory that pictures and
// shadows are kept in.
func (p *Painter) CacheBytes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.size + p.shadows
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

// evict drops pictures, or shadows, those first that weren't used for
// longest, until the others have at most size bytes.
func (p *Painter) evict(shadows bool, size int) {
	total := &p.size
	if shadows {
		total = &p.shadows
	}
	var keys []pictureKey
	unused := p.unused()
	for k, x := range p.pictures {
		if x.used < unused && (k.sigma != 0) == shadows {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b pictureKey) int { return cmp.Compare(p.pictures[a].used, p.pictures[b].used) })
	for _, k := range keys {
		if *total <= size {
			break
		}
		p.forget(k).Free()
	}
}

// newTexture makes a texture, if need be with the memory of textures that
// no open frame uses.
func (p *Painter) newTexture(w, h int, target bool) (device.Texture, error) {
	t, err := p.dev.NewTexture(device.BGRA8, w, h, target)
	if err == nil || p.dev.Err() != nil {
		return t, err
	}
	p.freeSpares(p.clock + 1)
	p.evict(false, 0)
	p.evict(true, 0)
	return p.dev.NewTexture(device.BGRA8, w, h, target)
}

// settle notes that c's uploads are on their way, or that they are lost.
func (p *Painter) settle(c *Canvas, ok bool) {
	for k, x := range p.pictures {
		if x.by != c {
			continue
		}
		if x.by = nil; !ok {
			p.dead = append(p.dead, p.forget(k)) // another frame may have uploaded it for itself
		}
	}
}

func (p *Painter) forget(k pictureKey) device.Texture {
	x := p.pictures[k]
	if k.sigma != 0 {
		p.shadows -= x.size
	} else {
		p.size -= x.size
	}
	delete(p.pictures, k)
	return x.texture
}

// Close frees the textures. No canvas may be in use.
func (p *Painter) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k := range p.pictures {
		p.forget(k).Free()
	}
	for _, s := range p.spare {
		s.texture.Free()
	}
	p.spare = nil
}

// picture returns a texture with the pixels of s, which it uploads in c's
// frame if the card doesn't have them.
func (p *Painter) picture(c *Canvas, s *gfx.Surface) (device.Texture, error) {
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
		t, err := p.newTexture(s.W, s.H, false)
		if err != nil {
			return nil, err
		}
		x = &picture{texture: t, size: max(s.W*s.H*4, leastSize), by: c}
		p.pictures[k] = x
		p.size += x.size
		uploadPicture(c.f, t, s, true)
	} else if x.by != nil && x.by != c {
		// The other frame may be submitted after this one, or never.
		if !c.uploaded[x] {
			c.uploaded[x] = true
			uploadPicture(c.f, x.texture, s, true)
		}
	}
	x.used = p.clock
	return x.texture, nil
}

// kept returns the shadow under k if c's frame can use it, or nil.
func (p *Painter) kept(c *Canvas, k pictureKey) *picture {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.pictures[k]
	// The frame that makes it may be submitted after this one, or never.
	if x == nil || x.by != nil && x.by != c && !c.uploaded[x] {
		return nil
	}
	x.used = p.clock
	return x
}

// keep has c's frame copy t, the shadow's blurred shape that it has made,
// for later.
func (p *Painter) keep(c *Canvas, k pictureKey, t device.Texture, size image.Point, full image.Rectangle) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.pictures[k]
	switch {
	case x == nil:
		to, err := p.newTexture(size.X, size.Y, true)
		if err != nil {
			return // it is drawn all the same
		}
		x = &picture{texture: to, size: max(size.X*size.Y*4, leastSize), by: c, full: full}
		p.pictures[k] = x
		p.shadows += x.size
	case x.by == nil || x.by == c: // it is on its way
		return
	default:
		c.uploaded[x] = true
	}
	x.used = p.clock
	c.pass = nil
	c.f.Copy(x.texture, image.Point{}, t, image.Rectangle{Max: size})
}

func uploadPicture(f *device.Frame, t device.Texture, s *gfx.Surface, early bool) {
	dst := f.Upload(t, image.Rect(0, 0, s.W, s.H), early)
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
	return p.newTexture(w, h, true)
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
