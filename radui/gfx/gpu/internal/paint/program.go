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
	speed  speed
	runs   []runs // of frames that the card may not have drawn yet
}

// made is a program of the card. The making that belongs to it is what
// others hold, so that the garbage collector sees when nobody does.
type made struct {
	p      *Painter
	hash   uint64 // of its code, and 0 before there is any
	work   int    // of a pixel at most
	counts bool   // it can get out of hand, and has a ration
	party  *party // that it belongs to

	// Guarded by p.mu.
	program device.Program // nil until the driver has been asked
	done    bool
	err     error
	freed   bool
}

type making struct{ *made }

// party is what the programs of one effect have in common.
type party struct {
	hashes []uint64 // guarded by blameMu
	began  time.Time
	asked  time.Time
}

// NewPrograms implements shade.Shop.
func (p *Painter) NewPrograms(s []*shade.Program, k []shade.PictureKind) (ms []shade.Making) {
	e := &party{}
	for i, s := range s {
		ms = append(ms, p.newProgram(e, s, k[i]))
	}
	return ms
}

func (p *Painter) newProgram(e *party, s *shade.Program, k shade.PictureKind) *making {
	m := &made{p: p, party: e, work: s.Work().Most, counts: s.Work().Counted}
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
		return errors.New("gpu: the graphics card was lost again and again while it drew or made this program")
	}
	m.party.has(hash)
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
	return m.done && m.err == nil && !m.freed && m.party.mayDraw()
}

func (m *made) Err() error {
	m.p.mu.Lock()
	defer m.p.mu.Unlock()
	return m.err
}

func (m *made) Took() shade.Took {
	m.p.mu.Lock()
	x := m.program
	m.p.mu.Unlock()
	if x == nil {
		return shade.Took{}
	}
	return x.Took()
}

func (m *made) Behind() bool {
	m.p.mu.Lock()
	defer m.p.mu.Unlock()
	n, late := 0, false
	for _, r := range m.p.programs.runs {
		if r.ticket != nil && slices.Contains(r.made, m) && !r.ticket.Done() {
			n++
			late = late || time.Since(r.at) > 50*time.Millisecond
		}
	}
	return late && n >= 2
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
			m := p.newProgram(&party{}, x, shade.PictureKind(k))
			p.mu.Lock() // another window's frame may look for suspects
			s.scale[k] = m
			p.mu.Unlock()
		}
		x, err := shade.Compile(working)
		if err != nil {
			panic(err)
		}
		m := p.newProgram(&party{}, x, shade.Bytes)
		p.mu.Lock()
		s.speed.by = m
		p.mu.Unlock()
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
	r := device.Run{Repeat: repeat, Size: 4 * len(block), Load: device.Discard}
	if n := shade.Ration(block); x.counts && n <= x.work {
		// The pixels that it isn't enough for stay as they were. In a new
		// texture that would be what other programs have left there.
		r.Ration, r.Load = max(n, 1), device.Clear
		if c.Good(to) {
			r.Load = device.Keep
		}
	}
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

// speed finds out how fast the card is, by having it draw a picture of which the
// work is known. What an effect may do in a frame depends on that.
//
// Something else can keep the card busy just then, and it looks slower than it
// is. So the effects that don't have enough have it timed again now and then.
type speed struct {
	by      *making
	on      shade.Picture
	size    int // of the picture, in both directions
	runs    int
	began   time.Time // the last run
	waits   bool      // for the time of that one
	known   int       // the runs that the card has said the time of
	count   int       // of the last of them
	unit    float64   // seconds for a unit of work, in the fastest run
	settled bool      // it was known once, or given up
}

const (
	// speedRuns is how many times are wanted. The first ones a card may still be
	// waking up.
	speedRuns = 4
	// A run shorter than speedLong says more about how the card gets started than
	// about how fast it is, so the picture grows, up to speedLarge.
	speedLong  = 2 * time.Millisecond
	speedSmall = 128
	speedLarge = 1024
	// speedMost is how often it is tried, if the card doesn't say a time.
	speedMost = 60
	// speedAgain is how long after the last run it may be timed again.
	speedAgain = 10 * time.Second
)

const working = `void mainImage(out vec4 c, in vec2 p) {
	float v = p.x * 0.01 + p.y;
	for (int i = 0; i < 3000; i++) v = fract(v * 1.37 + 0.11);
	c = vec4(v);
}`

// over reports whether nothing is left to be timed.
func (s *speed) over() bool { return s.known >= speedRuns || s.runs >= speedMost }

// Measure implements shade.Stage.
func (c *Canvas) Measure() bool {
	p := c.p
	p.Speed() // takes in what is new
	s := &p.programs.speed
	p.mu.Lock()
	by := s.by
	p.mu.Unlock()
	if by == nil {
		return false
	}
	broken, ready := by.Err() != nil, by.Ready() && c.ready()
	p.mu.Lock()
	since := time.Since(s.began)
	s.settled = s.settled || broken || s.over()
	settled := s.settled
	if settled && s.over() && since > speedAgain {
		s.known, s.runs = 0, 0
	}
	// One after the other, or the card would only say the time of some.
	if !ready || s.over() || s.waits && since < time.Second/10 {
		p.mu.Unlock()
		return settled
	}
	s.began, s.waits = time.Now(), true
	s.runs++
	s.size = max(s.size, speedSmall)
	on, size := s.on, s.size
	s.on = nil
	p.mu.Unlock()
	if on != nil {
		if w, _ := on.Size(); w != size {
			on.Free()
			on = nil
		}
	}
	if on == nil {
		var err error
		if on, err = p.NewPicture(size, size, shade.Bytes); err != nil {
			return settled // there is no room now
		}
	}
	p.mu.Lock()
	s.on = on
	p.mu.Unlock()
	// As many numbers as by has: its text uses none. With a ration it is
	// timed each time, and this one is just enough.
	c.RunProgram(by, on, nil, 0, []uint32{bits(float64(size)), bits(float64(size)), uint32(by.work), 0})
	return settled
}

// Speed implements shade.Shop.
func (p *Painter) Speed() float64 {
	p.mu.Lock()
	by := p.programs.speed.by
	p.mu.Unlock()
	if by == nil {
		return 0
	}
	t := by.Took()
	p.mu.Lock()
	s := &p.programs.speed
	if t.Count != s.count && t.Pixels > 0 {
		s.count, s.waits = t.Count, false
		if s.known++; t.Time < speedLong && s.size < speedLarge {
			s.known = 0
			s.size *= 2
		}
		unit := t.Time.Seconds() / (float64(t.Pixels) * float64(by.work))
		if s.unit == 0 || unit < s.unit {
			s.unit = unit
		}
	}
	unit, on := s.unit, s.on
	if s.over() || time.Since(s.began) > time.Second { // nobody asks any more
		s.on = nil
	} else {
		on = nil
	}
	p.mu.Unlock()
	if on != nil {
		on.Free()
	}
	return unit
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
// windows of the app have on the card. But a card can also be lost for a reason
// that has nothing to do with effects, and then all those that it was drawing
// are suspects, as they are if one of them did it. So afterwards the suspects are
// on trial: they draw one after the other, while the processor draws those that
// wait. One that the card is lost over again while it is on trial isn't given
// to a card any more, and neither is one that it was lost over three times
// within a while: that is before the Renderer leaves the card alone.
var (
	blameSeed = maphash.MakeSeed()
	blameMu   sync.Mutex
	blamed    = map[uint64]*blame{} // by the hash of a program
	onTrial   *party                // or nil
)

// blame is what is held against a program.
type blame struct {
	times []time.Time   // of the losses
	by    device.Device // the last card: several Painters can share one
	trial bool          // it has yet to show that it was another one's fault
	bad   bool
}

const (
	blameWhile = 5 * time.Minute
	blameMost  = 3
	// An effect that draws for trialTime is good. One that doesn't draw for
	// trialRest lets the next one have its turn.
	trialTime = 5 * time.Second
	trialRest = time.Second
)

func bad(hash uint64) bool {
	blameMu.Lock()
	defer blameMu.Unlock()
	b := blamed[hash]
	return b != nil && b.bad
}

func accused(hash uint64, d device.Device, now time.Time) {
	blameMu.Lock()
	defer blameMu.Unlock()
	b := blamed[hash]
	if b == nil {
		b = &blame{}
		blamed[hash] = b
	}
	if b.by == d {
		return
	}
	b.by, onTrial = d, nil // what the lost card drew is over
	b.times = slices.DeleteFunc(b.times, func(t time.Time) bool { return now.Sub(t) > blameWhile })
	b.bad = b.bad || b.trial && len(b.times) > 0 || len(b.times)+1 >= blameMost
	b.trial = true
	b.times = append(b.times, now)
}

// has notes a program of the effect.
func (e *party) has(hash uint64) {
	blameMu.Lock()
	defer blameMu.Unlock()
	e.hashes = append(e.hashes, hash)
}

// suspect reports whether the effect has to be on trial to draw. blameMu is
// held.
func (e *party) suspect() bool {
	return slices.ContainsFunc(e.hashes, func(h uint64) bool { b := blamed[h]; return b != nil && b.trial })
}

// mayDraw reports whether the effect is good, or on trial from now on.
func (e *party) mayDraw() bool {
	blameMu.Lock()
	defer blameMu.Unlock()
	if !e.suspect() {
		return true
	}
	now := time.Now()
	if onTrial != e {
		if onTrial != nil && now.Sub(onTrial.asked) < trialRest {
			return false
		}
		onTrial, e.began = e, time.Time{}
	}
	e.asked = now
	return true
}

// drew notes that the card has drawn a frame with the effect, which it got at
// a time.
func (e *party) drew(at time.Time) {
	blameMu.Lock()
	defer blameMu.Unlock()
	switch {
	case onTrial != e:
	case e.began.IsZero():
		e.began = at
	case at.Sub(e.began) >= trialTime:
		for _, h := range e.hashes {
			if b := blamed[h]; b != nil {
				b.trial = false
			}
		}
		onTrial = nil
	}
}

// runs are the programs that a frame uses.
type runs struct {
	ticket device.Ticket // nil if the card failed when it got the frame
	at     time.Time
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
	var left, done []runs
	for _, r := range p.programs.runs {
		if r.ticket != nil && r.ticket.Done() {
			done = append(done, r)
		} else {
			left = append(left, r)
		}
	}
	if p.dev.Err() == nil { // afterwards all count as done
		p.programs.runs = left
		for _, r := range done {
			for _, m := range r.made {
				m.party.drew(r.at)
			}
		}
	}
	if len(ran) > 0 && (t != nil || p.dev.Err() != nil) {
		p.programs.runs = append(p.programs.runs, runs{t, time.Now(), ran})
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
	for _, m := range append(p.programs.scale[:], p.programs.speed.by) { // ours are good
		if m != nil {
			delete(suspects, m.hash)
		}
	}
	now := time.Now()
	for h := range suspects {
		accused(h, p.dev, now)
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
