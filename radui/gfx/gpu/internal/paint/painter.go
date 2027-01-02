package paint

import (
	"cmp"
	"encoding/binary"
	"errors"
	"hash/maphash"
	"image"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/frozen"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Painter holds what the canvases of a device share: copies of the
// pictures and masks that they draw, blurred shadows, and textures for
// layers. Its methods, and canvases, can be used from several goroutines,
// one canvas from one at a time.
type Painter struct {
	dev   device.Device
	limit int // for the pictures, in bytes
	seed  maphash.Seed

	side int // of the atlases' pages

	mu        sync.Mutex
	pictures  map[pictureKey]*picture
	size      int              // of the pictures
	shadows   int              // bytes of the shadows that are with them
	places    map[place]placed // see largePicture
	spare     []spare
	films     map[uint64]*film // by vidframe.Of
	shared    map[uint64]*film // by vidframe.Shared.ID, see share
	unshared  bool             // that doesn't work with this card
	lent      []lentTo
	returning *time.Timer // calls takeBack, or nil
	tables    map[uint64][]uint32
	open      map[*Canvas]uint64 // the clock when each open frame began
	now       time.Time          // when the last frame began
	resting   *time.Timer        // calls rest, or nil
	restIn    time.Duration      // is restAfter
	closed    bool
	dead      []spare // to be freed when no open frame can use them
	aged      uint64  // the clock when old shadows were last dropped
	clock     uint64  // counts frames, and what is sent off in them

	coverage atlas
	colours  atlas
	masks    map[maskKey]*picture // in coverage
	// Masks and small pictures that were seen once, see again.
	seen, seenBefore map[maskKey]struct{}
	turned           uint64 // clock when seen was last begun

	programs programs
	accused  bool // see accuse
}

// Surface.Pix is open to everyone, so only the contents tell whether the
// card has a picture. A shadow's blurred shape is kept in the same way:
// hash is that of the shape, sigma that of the blur.
type pictureKey struct {
	hash  uint64
	w, h  int
	sigma float64 // 0 for a picture
}

// A picture or mask on the card.
type picture struct {
	texture device.Texture
	page    *page           // that it is on, or nil if the texture is its own
	at      image.Point     // its place in the texture
	size    int             // in bytes; 0 on a page
	used    uint64          // clock; open frames that began later don't have it
	seen    time.Time       // when that was
	by      *Canvas         // whose frame makes it and isn't submitted yet
	once    bool            // it goes when that frame is sent off
	full    image.Rectangle // of a shadow: see paintShadow
	key     pictureKey
	tiles   []uint64 // of a large one; it never changes
	placed  bool     // it is in places
}

const (
	shadowLimit = 32 << 20 // bytes that shadows are kept in
	leastSize   = 64 << 10 // a card gives out no less
)

// Pictures that weren't drawn for restAfter are given back, also when the app
// draws nothing at all. The last ones stay, up to a share of the limit, and
// those of the last frame that had any, however large: a window at rest shows
// them, and is to go on at once.
const (
	restAfter = 30 * time.Second
	restShare = 4
)

type spare struct {
	texture device.Texture
	used    uint64  // clock
	by      *Canvas // that gave it back
}

// New returns a painter that keeps pictures of up to limit bytes in all.
// A frame can go beyond it with the pictures that it needs. Small ones that
// are seen again go on pages, which count as a whole; with a limit below
// twice the size of a page they keep textures of their own. The pages for
// masks, up to 16 MiB, are extra.
func New(dev device.Device, limit int) *Painter {
	return &Painter{
		dev: dev, limit: limit, seed: maphash.MakeSeed(), restIn: restAfter,
		side: min(pageSide, dev.Info().MaxTexture), coverage: atlas{format: device.R8, most: device.Pages}, colours: atlas{format: device.BGRA8, most: 2},
		pictures: map[pictureKey]*picture{}, films: map[uint64]*film{}, shared: map[uint64]*film{}, places: map[place]placed{}, tables: map[uint64][]uint32{}, open: map[*Canvas]uint64{},
		masks: map[maskKey]*picture{}, seen: map[maskKey]struct{}{}, seenBefore: map[maskKey]struct{}{},
	}
}

func (p *Painter) begin(c *Canvas) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clock++
	p.open[c], p.now = p.clock, time.Now()
}

// end is the end of c's frame. ok means that it was submitted.
func (p *Painter) end(c *Canvas, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.open, c)
	p.settle(c, ok)
	p.bury()
	if len(p.open) == 0 {
		p.unstick(&p.coverage)
		p.unstick(&p.colours)
	}
	const frames = 60
	old := p.clock - min(p.clock, frames)
	p.freeSpares(old)
	p.freeFilms(old)
	// Shadows that weren't drawn in them go too.
	old = min(old, p.unused())
	if p.shadows != 0 && p.clock >= p.aged+16 { // it looks at all pictures
		p.aged = p.clock
		for k, x := range p.pictures {
			if k.sigma != 0 && x.used < old {
				p.forget(k).Free()
			}
		}
	}
	// Less than the limits, so that this doesn't happen in every frame.
	if p.size > p.limit {
		p.evict(false, p.limit*3/4, time.Time{})
	}
	if p.shadows > shadowLimit {
		p.evict(true, shadowLimit*3/4, time.Time{})
	}
	if (p.size > p.limit/restShare || len(p.films)+len(p.shared) > 1) && p.resting == nil && !p.closed {
		p.resting = time.AfterFunc(p.restIn, p.rest)
	}
}

// rest gives back the pictures that weren't drawn for a while, and comes
// again as long as there are too many of which some can go. After that the
// next frame starts it.
func (p *Painter) rest() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	size := p.size
	films, later := p.restFilms(time.Now().Add(-p.restIn))
	more := p.evict(false, p.limit/restShare, time.Now().Add(-p.restIn))
	if p.size != size || films {
		// Without another frame nobody else would have the card do it.
		if d, ok := p.dev.(interface{ Idle() (bool, error) }); ok {
			_, _ = d.Idle() // whoever draws finds out about an error
		}
	}
	if p.resting = nil; more || later {
		p.resting = time.AfterFunc(p.restIn/4, p.rest)
	}
}

// CacheBytes returns the bytes of the card's memory that pictures, shadows
// and frames of videos are kept in.
func (p *Painter) CacheBytes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.size + p.shadows
	for _, x := range p.films {
		n += x.size
	}
	return n
}

// flushed notes that c has sent off what it drew so far, in the middle of
// its frame. What that used can go like what older frames used.
func (p *Painter) flushed(c *Canvas, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settle(c, ok)
	p.clock++
	p.open[c] = p.clock
	if c.holds != nil {
		c.holds.used = p.clock
	}
	p.bury()
}

// bury frees the textures that waited for the frames that could use them.
func (p *Painter) bury() {
	unused := p.unused()
	p.dead = slices.DeleteFunc(p.dead, func(s spare) bool {
		if s.used >= unused {
			return false
		}
		s.texture.Free()
		return true
	})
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
// longest, until the others have at most size bytes. Pages of pictures go
// as a whole. If before isn't zero, those that were used since then stay, and
// so do those that were used last. It reports whether some stay that can go
// later without another frame.
func (p *Painter) evict(shadows bool, size int, before time.Time) (more bool) {
	type old struct {
		used uint64
		seen time.Time
		key  pictureKey
		page *page // or nil
	}
	var all []old
	unused := p.unused()
	for k, x := range p.pictures {
		if x.page == nil && x.used < unused && (k.sigma != 0) == shadows {
			all = append(all, old{used: x.used, seen: x.seen, key: k})
		}
	}
	total := &p.shadows
	if !shadows {
		total = &p.size
		for _, g := range p.colours.pages {
			if g.used < unused {
				all = append(all, old{used: g.used, seen: g.seen, page: g})
			}
		}
	}
	slices.SortFunc(all, func(a, b old) int { return cmp.Compare(a.used, b.used) })
	for _, x := range all {
		if *total <= size {
			break
		}
		if !before.IsZero() {
			if x.used == all[len(all)-1].used {
				break
			}
			if !x.seen.Before(before) {
				return true
			}
		}
		if x.page != nil {
			p.drop(&p.colours, x.page)
		} else {
			p.forget(x.key).Free()
		}
	}
	return false
}

// reuse returns the texture of the picture of w x h pixels that wasn't used
// for longest, which is then forgotten, or nil. When pictures of one size
// follow each other, as in a slide show, the driver would have to find memory
// for each new one while it still holds that of the old ones: some then hold
// twice as much.
func (p *Painter) reuse(w, h int) device.Texture {
	var old *picture
	unused := p.unused()
	for k, x := range p.pictures {
		if k.w == w && k.h == h && k.sigma == 0 && x.page == nil && x.by == nil && x.used < unused && (old == nil || x.used < old.used) {
			old = x
		}
	}
	if old == nil {
		return nil
	}
	return p.forget(old.key)
}

// newTexture makes a texture, if need be with the memory of textures that
// no open frame uses.
func (p *Painter) newTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	t, err := p.dev.NewTexture(f, w, h, target)
	if err == nil || errors.Is(err, device.ErrBusy) || p.dev.Err() != nil {
		return t, err
	}
	p.freeSpares(p.clock + 1)
	p.freeFilms(p.clock + 1)
	p.evict(false, 0, time.Time{})
	p.evict(true, 0, time.Time{})
	unused := p.unused()
	for _, g := range slices.Clone(p.coverage.pages) {
		if g.used < unused {
			p.drop(&p.coverage, g)
		}
	}
	// No new pages in their place for a while.
	p.coverage.after, p.colours.after = p.clock+retryFrames, p.clock+retryFrames
	return p.dev.NewTexture(f, w, h, target)
}

// settle notes that c's uploads are on their way, or that they are lost.
func (p *Painter) settle(c *Canvas, ok bool) {
	// Only what c added is looked at: there can be much more.
	for _, k := range c.added {
		if x := p.masks[k]; x != nil && x.by == c {
			if x.by = nil; !ok {
				delete(p.masks, k) // its place stays taken until the page is emptied
			}
		}
	}
	c.added = c.added[:0]
	for _, k := range c.pictured {
		x := p.pictures[k]
		if x == nil || x.by != c {
			continue
		}
		if x.by = nil; !ok || x.once {
			// Another frame may use it, and have uploaded it for itself.
			if t := p.forget(k); t != nil {
				p.dead = append(p.dead, spare{texture: t, used: p.clock})
			}
		}
	}
	c.pictured = c.pictured[:0]
	p.settleFilms(c, ok)
	p.settlePrograms(c, ok)
}

// forget drops a picture and returns the texture that is to be freed, or
// nil if it was on a page.
func (p *Painter) forget(k pictureKey) device.Texture {
	x := p.pictures[k]
	if k.sigma != 0 {
		p.shadows -= x.size
	} else {
		p.size -= x.size
	}
	delete(p.pictures, k)
	if x.placed {
		maps.DeleteFunc(p.places, func(_ place, y placed) bool { return x == y.picture })
	}
	if x.page != nil {
		return nil
	}
	return x.texture
}

// Close frees the textures. No canvas may be in use.
func (p *Painter) Close() {
	defer p.takeBack() // after the unlock
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed = true; p.resting != nil {
		p.resting.Stop()
	}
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
	for _, x := range p.films {
		x.free()
	}
	for _, x := range p.shared {
		x.free()
	}
	clear(p.films)
	clear(p.shared)
	p.freePrograms()
	for _, s := range p.dead {
		s.texture.Free()
	}
	p.dead = nil
}

// picture returns a texture that has the pixels of the part of s, which
// isn't empty, and where the first pixel of all of s is in it. It uploads s
// in c's frame if the card doesn't have it.
func (p *Painter) picture(c *Canvas, s *gfx.Surface, part image.Rectangle) (device.Texture, image.Point, error) {
	k := pictureKey{w: s.W, h: s.H}
	var tiles []uint64
	large, promise := s.W*s.H >= largePicture, frozen.Of(s)
	if large || promise != 0 {
		if x := p.placed(c, s, part); x != nil {
			return x.texture, x.at, nil
		}
	}
	if large {
		tiles = p.tiles(s, tilesOf(image.Rect(0, 0, s.W, s.H)))
		k.hash = hashWords(p.seed, tiles)
	} else {
		k.hash = p.hash(s.Pix, s.Stride, s.W*4, s.H)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.pictures[k]
	if x == nil {
		once := false
		if s.W <= maxPicture && s.H <= maxPicture {
			// As with masks, only what is seen again goes on a page: an
			// animation mustn't push out the icons. Until then it has a
			// texture that goes with the frame.
			if !p.again(maskKey{hash: k.hash, w: int32(s.W), h: int32(s.H)}) {
				once = true
			} else if g, at := p.room(&p.colours, s.W, s.H); g != nil {
				x = &picture{texture: g.texture, page: g, at: at, by: c}
			}
		}
		if x == nil {
			var t device.Texture
			size := max(s.W*s.H*4, leastSize)
			if !once && p.size+size > p.limit { // one that goes at once mustn't cost another its place
				t = p.reuse(s.W, s.H)
			}
			if t == nil {
				var err error
				if t, err = p.newTexture(device.BGRA8, s.W, s.H, false); err != nil {
					return nil, image.Point{}, err
				}
			}
			x = &picture{texture: t, size: size, by: c, once: once}
		}
		x.key, x.tiles = k, tiles
		p.pictures[k] = x
		c.pictured = append(c.pictured, k)
		p.size += x.size
		uploadPicture(c.f, x.texture, x.at, s, true)
	} else if x.by != nil && x.by != c {
		// The other frame may be submitted after this one, or never.
		if !c.uploaded[x] {
			c.uploaded[x] = true
			uploadPicture(c.f, x.texture, x.at, s, true)
		}
	}
	p.use(x)
	if large || promise != 0 {
		if len(p.places) >= mostPlaces {
			clear(p.places)
		}
		p.places[placeOf(s)] = placed{x, promise}
		x.placed = true
	}
	return x.texture, x.at, nil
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
	return p.use(x)
}

// use notes that the current frame uses x, and returns it.
func (p *Painter) use(x *picture) *picture {
	if x.used, x.seen = p.clock, p.now; x.page != nil {
		x.page.used, x.page.seen = p.clock, p.now
	}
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
		to, err := p.dev.NewTexture(device.BGRA8, size.X, size.Y, true)
		if err != nil {
			return // it is drawn all the same
		}
		x = &picture{texture: to, size: max(size.X*size.Y*4, leastSize), by: c, full: full}
		p.pictures[k] = x
		c.pictured = append(c.pictured, k)
		p.shadows += x.size
	case x.by == nil || x.by == c: // it is on its way
		return
	default:
		c.uploaded[x] = true
	}
	p.use(x)
	c.pass = nil
	c.f.Copy(x.texture, image.Point{}, t, image.Rectangle{Max: size})
}

func uploadPicture(f *device.Frame, t device.Texture, at image.Point, s *gfx.Surface, early bool) {
	dst := f.Upload(t, image.Rectangle{Min: at, Max: at.Add(image.Pt(s.W, s.H))}, early)
	n := s.W * 4
	for y := range s.H {
		copy(dst[y*n:], s.Pix[y*s.Stride:][:n])
	}
}

// borrow returns a target of at least w x h pixels, with anything in it.
func (p *Painter) borrow(c *Canvas, f device.Format, w, h int) (device.Texture, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Whole steps, so that a layer that grows a little finds the old one.
	const step = 64
	most := p.dev.Info().MaxTexture
	w, h = max(w, min((w+step-1)&^(step-1), most)), max(h, min((h+step-1)&^(step-1), most))
	best := -1
	for i, s := range p.spare {
		z := s.texture.Size()
		if z.X < w || z.Y < h || z.X*z.Y > 4*w*h || s.texture.Format() != f {
			continue
		}
		// The frame of another canvas that used it and isn't at its end can
		// be sent off after a part of this one that is, or before.
		if began, open := p.open[s.by]; open && s.by != c && s.used >= began {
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
	return p.newTexture(f, w, h, true)
}

func area(t device.Texture) int { return t.Size().X * t.Size().Y }

// giveBack takes a texture that c has borrowed. The frame that used it can
// borrow it again, and so can others when that has ended: whoever borrows
// writes before reading.
func (p *Painter) giveBack(c *Canvas, t device.Texture) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.spare = append(p.spare, spare{t, p.clock, c})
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
	g := gfx.NewGradientTable(stops, &gfx.GradientTableOptions{Unpremultiplied: unpremultiplied, Dither: dither})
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
