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

	mu       sync.Mutex
	pictures map[pictureKey]*picture
	size     int // of the pictures
	spare    []spare
	tables   map[uint64][]uint32
	frames   int    // being drawn
	clock    uint64 // counts frames
}

// Surface.Pix is open to everyone, so only the contents tell whether the
// card has a picture.
type pictureKey struct {
	hash uint64
	w, h int
}

type picture struct {
	texture device.Texture
	size    int
	used    uint64  // clock
	by      *Canvas // whose frame uploads it and isn't submitted yet
}

type spare struct {
	texture device.Texture
	used    uint64 // clock
}

// New returns a painter that keeps pictures of up to limit bytes in all.
// A frame can go beyond it with the pictures that it needs.
func New(dev device.Device, limit int) *Painter {
	return &Painter{
		dev: dev, limit: limit, seed: maphash.MakeSeed(),
		pictures: map[pictureKey]*picture{}, tables: map[uint64][]uint32{},
	}
}

func (p *Painter) begin() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frames++
	p.clock++
}

// end is the end of c's frame. ok means that it was submitted.
func (p *Painter) end(c *Canvas, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frames--
	p.settle(c, ok)
	if p.frames > 0 {
		return // a frame may use what would go
	}
	p.spare = slices.DeleteFunc(p.spare, func(s spare) bool {
		const frames = 60
		if p.clock-s.used <= frames {
			return false
		}
		s.texture.Free()
		return true
	})
	if p.size <= p.limit {
		return
	}
	keys := make([]pictureKey, 0, len(p.pictures))
	for k := range p.pictures {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b pictureKey) int { return cmp.Compare(p.pictures[a].used, p.pictures[b].used) })
	for _, k := range keys {
		if p.size <= p.limit*3/4 {
			break // so that this doesn't happen in every frame
		}
		p.drop(k)
	}
}

// settle notes that c's uploads are on their way, or that they are lost.
func (p *Painter) settle(c *Canvas, ok bool) {
	for k, x := range p.pictures {
		if x.by != c {
			continue
		}
		if x.by = nil; !ok {
			p.drop(k)
		}
	}
}

func (p *Painter) drop(k pictureKey) {
	x := p.pictures[k]
	x.texture.Free()
	p.size -= x.size
	delete(p.pictures, k)
}

// Close frees the textures. No canvas may be in use.
func (p *Painter) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k := range p.pictures {
		p.drop(k)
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
		t, err := p.dev.NewTexture(device.BGRA8, s.W, s.H, false)
		if err != nil {
			return nil, err
		}
		x = &picture{texture: t, size: s.W * s.H * 4, by: c}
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
	return p.dev.NewTexture(device.BGRA8, w, h, true)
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
