package paint

import (
	"errors"
	"fmt"
	"hash/maphash"
	"image"
	"runtime"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

// What the effects of apps need: programs, and pictures that stay from frame
// to frame. Package effect decides what is drawn.

var (
	_ shade.Stage = (*Canvas)(nil)
	_ shade.Shop  = (*Painter)(nil)
)

// programs is a Painter's part for them. p.mu guards all but once.
type programs struct {
	once   sync.Once
	scale  [3]*making // for each shade.PictureKind, one that copies a picture of any size
	all    map[*made]struct{}
	plates map[*plate]struct{}
	runs   []runs // of frames that the card may not have drawn yet
}

// made is a program of the card. The making that belongs to it is what
// others hold, so that the garbage collector sees when nobody does.
type made struct {
	p    *Painter
	hash uint64 // of its code, and 0 before there is any

	// Guarded by p.mu.
	program device.Program // nil until the driver has been asked
	done    bool
	err     error
	freed   bool
}

type making struct{ *made }

// NewProgram implements shade.Shop.
func (p *Painter) NewProgram(s *shade.Program, k shade.PictureKind) shade.Making {
	return p.newProgram(s, k)
}

func (p *Painter) newProgram(s *shade.Program, k shade.PictureKind) *making {
	m := &made{p: p}
	p.mu.Lock()
	if p.programs.all == nil {
		p.programs.all = map[*made]struct{}{}
	}
	p.programs.all[m] = struct{}{}
	p.mu.Unlock()
	go func() {
		err := m.make(s, k)
		p.mu.Lock()
		defer p.mu.Unlock()
		if m.done, m.err = true, err; err != nil {
			m.free()
		}
	}()
	x := &making{m}
	runtime.AddCleanup(x, func(m *made) { m.Free() }, m)
	return x
}

func (m *made) make(s *shade.Program, k shade.PictureKind) error {
	if n := 4 * len(s.Block(nil, &shade.Set{}, 1, 1)); n > device.MaxBlock {
		return fmt.Errorf("gpu: %d bytes of uniforms, and a card has room for %d", n, device.MaxBlock)
	}
	p := m.p
	code, err := s.Code(int(p.dev.Info().Programs))
	if err != nil {
		return err
	}
	hash := maphash.Bytes(blameSeed, code)
	if bad(hash) {
		return errors.New("gpu: the graphics card was lost twice while it drew or made this program")
	}
	p.mu.Lock()
	freed := m.freed
	p.mu.Unlock()
	if freed {
		return errors.New("gpu: the program was freed")
	}
	x, err := p.dev.NewProgram(code, formatOf(k))
	if err != nil {
		return err
	}
	p.mu.Lock()
	m.hash, m.program = hash, x
	if m.freed {
		x.Free()
	}
	p.mu.Unlock()
	<-x.Done()
	return x.Err()
}

func formatOf(k shade.PictureKind) device.Format {
	if k == shade.Floats {
		return device.RGBA16F
	}
	return device.BGRA8
}

func (m *made) Ready() bool {
	m.p.mu.Lock()
	defer m.p.mu.Unlock()
	return m.done && m.err == nil && !m.freed
}

func (m *made) Err() error {
	m.p.mu.Lock()
	defer m.p.mu.Unlock()
	return m.err
}

func (m *made) Cost() float64 {
	m.p.mu.Lock()
	x := m.program
	m.p.mu.Unlock()
	if x == nil {
		return 0
	}
	took, pixels := x.Took()
	if pixels == 0 {
		return 0
	}
	return took.Seconds() / float64(pixels)
}

func (m *made) Free() {
	m.p.mu.Lock()
	defer m.p.mu.Unlock()
	m.free()
}

// free has the device free the program once the frames are done that use it.
// One that an open frame uses would make that frame fail, so it waits for
// those. p.mu is held.
func (m *made) free() {
	if m.freed {
		return
	}
	m.freed = true
	delete(m.p.programs.all, m)
	if m.program == nil {
		return
	}
	if len(m.p.open) == 0 {
		m.program.Free()
	} else {
		m.p.dead = append(m.p.dead, spare{texture: programTexture{m.program}, used: m.p.clock})
	}
}

// programTexture is a program that waits among textures.
type programTexture struct{ device.Program }

func (programTexture) Size() image.Point     { return image.Point{} }
func (programTexture) Format() device.Format { return 0 }

// plate is a picture of an effect. As with made, others hold a picture frame
// around it.
type plate struct {
	p       *Painter
	texture device.Texture
	kind    shade.PictureKind

	// Guarded by p.mu.
	used  uint64  // clock
	by    *Canvas // whose frame draws on it and isn't submitted yet
	good  bool
	freed bool
}

type plated struct{ *plate }

// Shop implements shade.Stage.
func (c *Canvas) Shop() shade.Shop {
	i := c.p.dev.Info()
	if i.Programs == device.NoPrograms || !i.Has(device.RGBA16F) {
		return nil
	}
	return c.p
}

// copying copies a picture of any size. The %s is what becomes of its colours.
const copying = `uniform sampler2D from;
void mainImage(out vec4 c, in vec2 p) { c = %s; }`

// Ready implements shade.Shop.
func (p *Painter) Ready() bool {
	s := &p.programs
	s.once.Do(func() {
		for k, what := range [len(s.scale)]string{
			shade.Bytes: "texture(from, p / iResolution.xy)", shade.Floats: "texture(from, p / iResolution.xy)",
			shade.Shown: "vec4(texture(from, p / iResolution.xy).rgb, 1.0)",
		} {
			x, err := shade.Compile(fmt.Sprintf(copying, what))
			if err != nil {
				panic(err) // a mistake in this file
			}
			s.scale[k] = p.newProgram(x, shade.PictureKind(k))
		}
	})
	for _, m := range s.scale {
		if !m.Ready() {
			return false
		}
	}
	return true
}

// NewPicture implements shade.Shop.
func (p *Painter) NewPicture(w, h int, k shade.PictureKind) (shade.Picture, error) {
	if most := p.dev.Info().MaxTexture; w > most || h > most {
		return nil, fmt.Errorf("gpu: a picture of %d by %d, and %d are the most on a side", w, h, most)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, errors.New("gpu: the card is closed")
	}
	t, err := p.newTexture(formatOf(k), w, h, true)
	if err != nil {
		return nil, err
	}
	x := &plate{p: p, texture: t, kind: k}
	if p.programs.plates == nil {
		p.programs.plates = map[*plate]struct{}{}
	}
	p.programs.plates[x] = struct{}{}
	f := &plated{x}
	runtime.AddCleanup(f, func(x *plate) { x.Free() }, x)
	return f, nil
}

func (x *plate) Size() (w, h int) {
	s := x.texture.Size()
	return s.X, s.Y
}

func (x *plate) Free() {
	x.p.mu.Lock()
	defer x.p.mu.Unlock()
	if x.freed {
		return
	}
	x.freed, x.good = true, false
	delete(x.p.programs.plates, x)
	if x.used < x.p.unused() {
		x.texture.Free()
	} else {
		x.p.dead = append(x.p.dead, spare{texture: x.texture, used: x.used})
	}
}

// Good implements shade.Stage.
func (c *Canvas) Good(p shade.Picture) bool {
	x := p.(*plated).plate
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	return x.good && (x.by == nil || x.by == c)
}

// canDraw reports whether something can be drawn on a picture. If not, the
// picture hasn't got what it should have.
func (c *Canvas) canDraw(p shade.Picture) bool {
	if c.ready() {
		return true
	}
	x := p.(*plated).plate
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	x.good = false
	return false
}

// write notes that the frame draws all of a picture, and returns its texture.
func (c *Canvas) write(p shade.Picture) device.Texture {
	x := p.(*plated).plate
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	if x.by != c {
		x.by = c
		c.plates = append(c.plates, x)
	}
	x.good, x.used = !x.freed, c.p.clock
	return x.texture
}

func (c *Canvas) read(p shade.Picture) device.Texture {
	x := p.(*plated).plate
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	x.used = c.p.clock
	return x.texture
}

// ClearPicture implements shade.Stage.
func (c *Canvas) ClearPicture(p shade.Picture) {
	if c.canDraw(p) {
		c.f.Pass(c.write(p), device.Clear, [4]float32{})
		c.pass = nil
	}
}

// FillPicture implements shade.Stage.
func (c *Canvas) FillPicture(p shade.Picture, t *shade.Texture) {
	if !c.canDraw(p) {
		return
	}
	c.pass = nil
	x := c.write(p)
	to := c.f.Upload(x, image.Rectangle{Max: x.Size()}, false)
	if x.Format() == device.RGBA16F {
		if t.Bytes != nil || len(to) != 8*t.W*t.H {
			panic("gpu: a picture is filled with one of another kind")
		}
		t.Halves(to)
		return
	}
	if t.Bytes == nil || len(to) != len(t.Bytes) {
		panic("gpu: a picture is filled with one of another kind")
	}
	for from := t.Bytes; len(from) >= 4 && len(to) >= 4; from, to = from[4:], to[4:] {
		to[0], to[1], to[2], to[3] = from[2], from[1], from[0], from[3]
	}
}

// RunProgram implements shade.Stage.
func (c *Canvas) RunProgram(m shade.Making, to shade.Picture, textures []shade.Picture, repeat uint32, block []uint32) {
	if !c.canDraw(to) {
		return
	}
	x := m.(*making).made
	r := device.Run{Repeat: repeat, Size: 4 * len(block)}
	for _, t := range textures {
		r.Textures = append(r.Textures, c.read(t))
	}
	r.Target = c.write(to)
	c.p.mu.Lock()
	if !x.freed {
		r.Program = x.program
	}
	c.p.mu.Unlock()
	if !slices.Contains(c.ran, x) {
		c.ran = append(c.ran, x)
	}
	c.pass = nil
	r.Block = c.f.Block(block)
	c.f.Run(r)
	c.draws++
}

// ScalePicture implements shade.Stage.
func (c *Canvas) ScalePicture(to, from shade.Picture) {
	w, h := to.Size()
	c.words = append(c.words[:0], bits(float64(w)), bits(float64(h)), 0, 0, bits(float64(w)), bits(float64(h)), bits(1), 0)
	c.RunProgram(c.p.programs.scale[to.(*plated).kind], to, []shade.Picture{from}, 0, c.words)
}

// ShowPicture implements shade.Stage.
func (c *Canvas) ShowPicture(p shade.Picture, dst gfx.Rect) {
	if dst.Empty() || !c.ready() {
		return
	}
	size := p.(*plated).texture.Size()
	get := func() (device.Texture, image.Point, error) { return c.read(p), image.Point{}, nil }
	c.drawPicture(size, dst, func(m gfx.Affine, t *target, box image.Rectangle) (brush, bool) {
		b, _ := c.textureBrush(get, size, m, clampEdges, t, box)
		return b, b.image != nil // else it is so small that nobody sees it
	})
}

// settlePrograms is a part of settle.
func (p *Painter) settlePrograms(c *Canvas, ok bool) {
	for _, x := range c.plates {
		if x.by == c {
			x.by, x.good = nil, x.good && ok
		}
	}
	clear(c.plates)
	c.plates = c.plates[:0]
}

// A program can make the driver hang or crash, and with it goes what all
// windows of the app have on the card. One that did so twice within a while
// isn't given to a card again.
var (
	blameSeed = maphash.MakeSeed()
	blameMu   sync.Mutex
	blamed    = map[uint64][]time.Time{}
)

const (
	blameWhile = 5 * time.Minute
	blameMost  = 2
)

func bad(hash uint64) bool {
	blameMu.Lock()
	defer blameMu.Unlock()
	return len(blamed[hash]) >= blameMost
}

func blame(hash uint64) {
	blameMu.Lock()
	defer blameMu.Unlock()
	if b := blamed[hash]; len(b) < blameMost {
		b = slices.DeleteFunc(b, func(t time.Time) bool { return time.Since(t) > blameWhile })
		blamed[hash] = append(b, time.Now())
	}
}

// runs are the programs that a frame uses.
type runs struct {
	ticket device.Ticket // nil if the card failed when it got the frame
	made   []*made
}

// watch notes which programs c's frame uses, which t stands for. If the card
// is lost, those that it may have been at work with are to blame.
func (p *Painter) watch(c *Canvas, t device.Ticket) {
	ran := c.ran
	c.ran = nil
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(ran) == 0 && len(p.programs.runs) == 0 {
		return
	}
	left := slices.DeleteFunc(slices.Clone(p.programs.runs), func(r runs) bool { return r.ticket != nil && r.ticket.Done() })
	if p.dev.Err() == nil { // afterwards all count as done
		p.programs.runs = left
	}
	if len(ran) > 0 && (t != nil || p.dev.Err() != nil) {
		p.programs.runs = append(p.programs.runs, runs{t, ran})
	}
	p.accuse()
}

// accuse blames, if the card is lost, the programs in question, once.
// p.mu is held.
func (p *Painter) accuse() {
	if p.accused || p.dev.Err() == nil {
		return
	}
	p.accused = true
	suspects := map[uint64]bool{}
	for _, r := range p.programs.runs {
		for _, m := range r.made {
			suspects[m.hash] = true
		}
	}
	for m := range p.programs.all {
		if !m.done && m.program != nil {
			suspects[m.hash] = true
		}
	}
	for _, m := range p.programs.scale { // ours are good
		if m != nil {
			delete(suspects, m.hash)
		}
	}
	for h := range suspects {
		blame(h)
	}
	p.programs.runs = nil
}

// freePrograms is a part of Close.
func (p *Painter) freePrograms() {
	p.accuse()
	for m := range p.programs.all {
		m.freed = true
		if m.program != nil {
			m.program.Free()
		}
	}
	for x := range p.programs.plates {
		x.freed, x.good = true, false
		x.texture.Free()
	}
	clear(p.programs.all)
	clear(p.programs.plates)
	p.programs.runs = nil
}
