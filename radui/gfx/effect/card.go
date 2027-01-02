package effect

import (
	"image"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

// card is an effect's part on a graphics card. It does what render does on
// the processor.
type card struct {
	shop    shade.Shop
	layers  []cardLayer
	refused bool          // the driver can't make a program
	on      bool          // it draws the effect, not the processor any more
	after   time.Time     // when to try again after the card had no room
	wait    time.Duration // the last time that it had none, or 0

	shown   shade.Picture // of the last layer, or nil
	images  map[string]*cardImage
	black   shade.Picture // for a sampler2D that isn't set, or nil
	pace    pace
	counted bool          // a program has a ration
	part    float64       // of the time of a frame, that each program with a ration has
	again   time.Time     // not before this is another frame drawn
	pause   time.Duration // the last one of an effect that was too much, or 0

	// For use again.
	block    []uint32
	textures []shade.Picture
}

type cardLayer struct {
	program shade.Making
	kind    shade.PictureKind
	last    shade.Picture // or nil
	spare   shade.Picture // for the next one if a program still reads the last, or nil
	cost    cardCost
	said    shade.Took
	work    shade.Work
}

type cardImage struct {
	picture shade.Picture
	kind    shade.PictureKind
	change  int
}

// An effect stays with the processor for noRoom when the card had no memory for
// it, and then for twice as long each time, up to noRoomMost: a picture can be
// too large for the card.
const (
	noRoom     = 10 * time.Second
	noRoomMost = 10 * time.Minute
)

func (e *Effect) newCard(shop shade.Shop) *card {
	c := &card{shop: shop, images: map[string]*cardImage{}}
	var programs []*shade.Program
	var kinds []shade.PictureKind
	counted := 0
	for _, l := range e.layers {
		k := shade.Bytes
		if l.Float {
			k = shade.Floats
		}
		programs, kinds = append(programs, l.program), append(kinds, k)
		w := l.program.Work()
		if w.Counted {
			counted++
		}
		c.layers = append(c.layers, cardLayer{kind: k, work: w})
	}
	c.counted = counted > 0
	c.part = 1 / float64(max(counted, 1))
	for i, m := range shop.NewPrograms(programs, kinds) {
		c.layers[i].program = m
	}
	return c
}

func free(ps ...*shade.Picture) {
	for _, p := range ps {
		if *p != nil {
			(*p).Free()
			*p = nil
		}
	}
}

// restart has the layers be black again.
func (c *card) restart() {
	for i := range c.layers {
		free(&c.layers[i].last, &c.layers[i].spare)
	}
	free(&c.shown)
}

// freePictures gives back all but the programs.
func (c *card) freePictures() {
	c.restart()
	free(&c.black)
	for _, x := range c.images {
		x.picture.Free()
	}
	clear(c.images)
}

func (c *card) free() {
	c.freePictures()
	for _, l := range c.layers {
		l.program.Free()
	}
}

// ready reports whether the card can draw all layers.
func (c *card) ready() bool {
	if c.refused || !c.shop.Ready() {
		return false
	}
	ready := true
	for _, l := range c.layers {
		ready = ready && l.program.Ready()
		c.refused = c.refused || l.program.Err() != nil
	}
	return ready && time.Now().After(c.after)
}

// busy reports whether the effect had better stay as it is for now.
func (c *card) busy() bool {
	return time.Now().Before(c.again) || slices.ContainsFunc(c.layers, func(l cardLayer) bool { return l.program.Behind() })
}

// leaveCard has the processor draw the effect, which begins anew if the card
// has drawn it: its pictures can't be had back in time.
func (e *Effect) leaveCard() {
	if c := e.card; c != nil && c.on {
		c.freePictures()
		c.on = false
		e.frame, e.due = 0, true
	}
}

// drawByCard has the card draw the effect. It reports false if the processor
// has to.
func (e *Effect) drawByCard(s shade.Stage, size image.Point, dst gfx.Rect) bool {
	shop := s.Shop()
	if e.card != nil && e.card.shop != shop {
		e.leaveCard()
		e.card.free()
		e.card = nil
	}
	if shop == nil {
		return false
	}
	if e.card == nil {
		e.card = e.newCard(shop)
	}
	c := e.card
	// One that rests doesn't ask whether it may draw: after the card was lost
	// effects do that in turns, and it would keep its turn for as long as it is
	// seen.
	if !e.due && !c.on && e.shown != nil {
		return false // with the processor's picture
	}
	if !e.due && c.on && c.shown != nil && s.Good(c.shown) {
		s.ShowPicture(c.shown, dst)
		return true
	}
	if !c.ready() {
		e.leaveCard() // it can have to wait for others
		return false
	}
	if !c.on && c.counted && !s.Measure() {
		return false
	}
	if good := c.shown != nil && s.Good(c.shown); !good || e.due && !c.busy() {
		if err := e.renderByCard(s, size); err != nil {
			e.leaveCard()    // where it was the card's
			c.freePictures() // where the processor goes on with its own
			c.wait = min(max(noRoom, 2*c.wait), noRoomMost)
			c.after = time.Now().Add(c.wait)
			return false
		}
		c.wait = 0
	}
	s.ShowPicture(c.shown, dst)
	return true
}

// drawAside draws the effect with the processor on a canvas that isn't the
// card's, such as for a picture of the window. The effect stays as it is.
func (e *Effect) drawAside(c gfx.Canvas, size image.Point, dst gfx.Rect) {
	frame, delta, due, clicked := e.frame, e.delta, e.due, e.clicked
	if e.renderAtPace(size); e.shown != nil {
		c.DrawImage(e.shown, dst)
	}
	e.frame, e.delta, e.due, e.clicked = frame, delta, due, clicked
	e.dropPictures()
}

// dropPictures forgets those of the processor.
func (e *Effect) dropPictures() {
	for _, l := range e.layers {
		l.last, l.spare = nil, nil
		delete(e.set.Textures, l.Name)
	}
	e.shown = nil
}

// renderByCard draws the next frame. After an error the card's pictures are of
// no use. Those of the processor stay until the card has all of its own.
func (e *Effect) renderByCard(s shade.Stage, size image.Point) error {
	c := e.card
	now, speed, lacks := time.Now(), c.shop.Speed(), false
	for i := range c.layers {
		l := &c.layers[i]
		l.said = l.program.Took()
		l.cost.speed = speed
		l.cost.took(l.said, l.work, c.part, now)
		lacks = lacks || l.cost.need > 0
	}
	if lacks {
		s.Measure() // the card may be faster than it seemed
	}
	size = c.pace.size(size, e.pixels, func(size image.Point) time.Duration {
		t := 0.0
		for i, l := range e.layers {
			k, n := &c.layers[i].cost, l.sizeOf(size)
			if k.cost == 0 {
				return 0
			}
			t += k.takes(n.X*n.Y, c.part)
		}
		return max(1, time.Duration(t*float64(time.Second)))
	})
	c.rest(e, size, now)
	if !c.on {
		if err := e.takeOver(s); err != nil {
			return err
		}
	} else if !c.whole(s, e.layers) {
		c.restart()
		e.frame = 0
	}
	for i, l := range e.layers {
		if err := c.resize(s, i, l.sizeOf(size), l.past || c.layers[i].work.Counted); err != nil {
			return err
		}
	}
	e.setFrame()
	for i, l := range e.layers {
		if err := e.drawLayer(s, i, l); err != nil {
			return err
		}
	}
	last := c.layers[len(c.layers)-1].last
	w, h := last.Size()
	if c.shown != nil && !sized(c.shown, w, h) {
		free(&c.shown)
	}
	if c.shown == nil {
		var err error
		if c.shown, err = c.shop.NewPicture(w, h, shade.Shown); err != nil {
			c.shown = nil
			return err
		}
	}
	s.ScalePicture(c.shown, last)
	if !c.on {
		e.dropPictures()
		c.on = true
	}
	e.drawn()
	return nil
}

func sized(p shade.Picture, w, h int) bool {
	pw, ph := p.Size()
	return pw == w && ph == h
}

// takeOver gives the card the processor's pictures.
func (e *Effect) takeOver(s shade.Stage) error {
	c := e.card
	for i, l := range e.layers {
		if l.last == nil || !l.past && !c.layers[i].work.Counted {
			continue
		}
		p, err := c.shop.NewPicture(l.last.W, l.last.H, c.layers[i].kind)
		if err != nil {
			return err
		}
		s.FillPicture(p, l.last)
		c.layers[i].last = p
	}
	return nil
}

// whole reports whether the layers have their last pictures. If the frame
// with them was dropped, the ones before serve again.
func (c *card) whole(s shade.Stage, layers []*layer) bool {
	good := func(p shade.Picture) bool { return p != nil && s.Good(p) }
	for i := range c.layers {
		if l := &c.layers[i]; layers[i].past && !good(l.last) {
			if !good(l.spare) {
				return false
			}
			l.last, l.spare = l.spare, l.last
		}
	}
	return true
}

// resize gives a layer another size. What it shows is scaled if that is seen
// afterwards.
func (c *card) resize(s shade.Stage, i int, size image.Point, seen bool) error {
	l := &c.layers[i]
	old := l.last
	if old != nil && sized(old, size.X, size.Y) {
		return nil
	}
	free(&l.spare)
	p, err := c.shop.NewPicture(size.X, size.Y, l.kind)
	if err != nil {
		return err
	}
	if l.last = p; old == nil {
		s.ClearPicture(p)
		return nil
	}
	if seen {
		s.ScalePicture(p, old)
	}
	old.Free()
	return nil
}

// drawLayer draws a layer anew.
func (e *Effect) drawLayer(s shade.Stage, i int, l *layer) error {
	c := e.card
	x := &c.layers[i]
	w, h := x.last.Size()
	to := &x.last
	if l.past {
		if to = &x.spare; x.spare == nil {
			p, err := c.shop.NewPicture(w, h, x.kind)
			if err != nil {
				return err
			}
			x.spare = p
		}
	}
	c.textures = c.textures[:0]
	repeat := uint32(0)
	for k, n := range l.reads {
		p, on, err := e.cardTexture(s, n)
		if err != nil {
			return err
		}
		if c.textures = append(c.textures, p); on {
			repeat |= 1 << k
		}
	}
	e.setLayer(w, h)
	c.block = l.program.Block(c.block[:0], &e.set, w, h)
	if x.work.Counted {
		shade.Limit(c.block, x.cost.ration(x.work, w*h, c.part))
		if l.past && !s.Good(*to) && s.Good(x.last) {
			s.ScalePicture(*to, x.last) // for the pixels that don't get done
		}
	}
	s.RunProgram(x.program, *to, c.textures, repeat, c.block)
	if l.past {
		x.last, x.spare = x.spare, x.last
	}
	return nil
}

// cardTexture returns what a program reads by a name, and its Repeat.
func (e *Effect) cardTexture(s shade.Stage, name string) (shade.Picture, bool, error) {
	c := e.card
	for i, l := range e.layers {
		if l.Name == name {
			return c.layers[i].last, l.Repeat, nil
		}
	}
	t := e.images[name]
	if t == nil {
		if x := c.images[name]; x != nil { // it was taken away
			x.picture.Free()
			delete(c.images, name)
		}
		if c.black == nil {
			p, err := c.shop.NewPicture(1, 1, shade.Bytes)
			if err != nil {
				return nil, false, err
			}
			c.black = p
		}
		if !s.Good(c.black) {
			s.ClearPicture(c.black)
		}
		return c.black, false, nil
	}
	k := shade.Bytes
	if t.Bytes == nil {
		k = shade.Floats
	}
	x := c.images[name]
	if x != nil && (x.kind != k || !sized(x.picture, t.W, t.H)) {
		x.picture.Free()
		delete(c.images, name)
		x = nil
	}
	if x == nil {
		p, err := c.shop.NewPicture(t.W, t.H, k)
		if err != nil {
			return nil, false, err
		}
		x = &cardImage{picture: p, kind: k, change: -1}
		c.images[name] = x
	}
	if x.change != t.change || !s.Good(x.picture) {
		s.FillPicture(x.picture, &t.Texture)
		x.change = t.change
	}
	return x.picture, t.Repeat, nil
}
