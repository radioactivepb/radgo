package effect

import (
	"image"
	"time"

	"git.radon.win/radon/radgo/radui/internal/shade"
)

// A card can't be stopped once it has a frame, and what a program costs can
// change from nothing to a minute within one. So each pixel gets a ration of
// work (see shade.Work), and those that it isn't enough for stay as they were.
// The ration is such that a frame can't take longer than calm, whatever the
// program does, and no longer than sure once it has been too much.
//
// A program can also need a lot for a few pixels and little for all others.
// For those the ration grows, as long as the few don't take too long either:
// then a frame in which all pixels are like them takes up to rare.
const (
	// Pixels at the edge of a shape easily need thirty times as much as the
	// others. In an effect that has a whole frame's time they still get done.
	calm = 300 * time.Millisecond
	sure = 100 * time.Millisecond
	rare = time.Second

	// slowest is how long a card takes for one unit of work at most, as far
	// as anybody knows before its speed was measured: some ten times as long as
	// software on four processor cores.
	slowest = 1e-10

	// A program can be slower than the one that the speed was measured with,
	// since it reads textures. That shows in the first frame that is too much.
	slower = 3

	// After forget without a pixel that was short, what was needed is no reason
	// any more to have fewer of them. It is twice as long each time, up to
	// forgetMost. The larger ration itself stays until it is too much:
	// without it some pixels would be short again now and then.
	forget     = 5 * time.Second
	forgetMost = 5 * time.Minute
)

// cardCost is as cost, of what the card says now and then.
type cardCost struct {
	cost  float64 // seconds for a pixel
	count int     // of the last thing that it said

	// For programs with a ration.
	speed  float64       // the card's, or 0
	unit   float64       // seconds for a unit of work at most, or 0 at first
	grant  float64       // the ration that isn't too much, though not sure
	need   float64       // the ration that isn't too little, as far as is known
	wild   bool          // it has been too much
	short  time.Time     // when the last pixel was
	forget time.Duration // 0 is the same as forget
}

// took takes in what the card says of a program that does w. The program may
// take part of the time that a frame has.
func (c *cardCost) took(t shade.Took, w shade.Work, part float64, now time.Time) {
	if t.Pixels == 0 || t.Count == c.count {
		return
	}
	c.count = t.Count
	took, pixels := t.Time.Seconds(), float64(t.Pixels)
	said := took / pixels
	if w.Counted && t.Ration > 0 {
		said *= c.learn(t, w, part, now)
	}
	// One that suddenly takes longer is to be made smaller at once: the
	// whole desktop waits for the card.
	if c.cost == 0 || said > c.cost {
		c.cost = said
	} else {
		c.cost += (said - c.cost) / 4
	}
}

// learn finds out how fast the card is, and whether the ration was enough. It
// returns how much longer a pixel would take than it did.
func (c *cardCost) learn(t shade.Took, w shade.Work, part float64, now time.Time) float64 {
	took, pixels, short, ration := t.Time.Seconds(), float64(t.Pixels), float64(t.Short), float64(t.Ration)
	// It has done so much at least, and at most. A short run can look faster
	// than a long one is, since the card does parts of it at the same time.
	c.unit = min(c.slow(), max(c.speed, took/max(pixels*float64(w.Least), short*ration)))
	if took > 0.001 { // else it is the time for getting started
		c.unit = max(c.unit, took/(pixels*min(ration+float64(w.Base), float64(w.Most))))
	}
	if short == 0 {
		if c.need > 0 && now.Sub(c.short) > max(c.forget, forget) {
			c.need, c.wild = 0, false
			c.forget = min(2*max(c.forget, forget), forgetMost)
		}
		return 1
	}
	c.short = now
	more := min(4*ration, float64(w.Most))
	c.need = max(c.need, more)
	if took+short*more*c.unit <= part*sure.Seconds() {
		c.grant = max(c.grant, more)
		return 1
	}
	c.grant, c.wild = 0, true
	return min(float64(w.Most)/ration, 16) // nobody knows, so it is the worst
}

// slow returns how many seconds a unit of work takes at most.
func (c *cardCost) slow() float64 {
	u := c.unit
	if u == 0 {
		u = slowest
	}
	if c.speed > 0 {
		u = min(u, slower*c.speed)
	}
	return u
}

// ration returns what each of so many pixels gets.
func (c *cardCost) ration(w shade.Work, pixels int, part float64) int {
	u := c.unit // it is above slow after a frame that was
	if u == 0 {
		u = c.slow()
	}
	each := part / (float64(pixels) * u)
	base := float64(w.Base)
	most := calm
	if c.wild {
		most = sure
	}
	r := min(max(each*most.Seconds(), c.grant+base), each*rare.Seconds()) - base
	if r >= float64(w.Most) {
		return shade.Enough
	}
	return max(int(r), 1)
}

// takes returns how many seconds so many pixels take.
func (c *cardCost) takes(pixels int, part float64) float64 {
	n := float64(pixels)
	if n*c.need*c.unit > part*rare.Seconds() {
		return rare.Seconds() // there are pixels that wouldn't get what they need
	}
	return n * c.cost
}

// At the smallest size a program can still be too much. The effect then
// stands still on the card, and only tries again after a pause, which is twice
// as long each time.
const (
	pause     = time.Second
	pauseMost = 8 * time.Second
)

// rest sets the pause before the frame after the one that is drawn now in this
// size.
func (c *card) rest(e *Effect, size image.Point, now time.Time) {
	if c.again = (time.Time{}); c.pace.step <= usual {
		c.pause = 0
		return
	}
	took, short := time.Duration(0), false
	for i, l := range e.layers {
		n := l.sizeOf(size)
		took += time.Duration(c.layers[i].cost.cost * float64(n.X*n.Y) * float64(time.Second))
		t := c.layers[i].said
		short = short || t.Short > 0 && t.Pixels <= n.X*n.Y
	}
	if !short || c.pace.step < len(steps)-1 {
		c.again, c.pause = now.Add(2*min(took, rare)), 0 // others need the card too
		return
	}
	c.pause = min(max(pause, 2*c.pause), pauseMost)
	c.again = now.Add(c.pause)
}
