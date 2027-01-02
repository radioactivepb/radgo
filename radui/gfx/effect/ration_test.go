package effect

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/shade"
)

// fakeCard draws pixels that each need some work, as fast as unit says.
type fakeCard struct {
	unit  float64
	work  shade.Work
	count int
}

func (f *fakeCard) draw(pixels, ration int, need func(i int) int) shade.Took {
	f.count++
	t := shade.Took{Pixels: pixels, Ration: ration, Count: f.count}
	n := 0.0
	for i := range pixels {
		k := need(i)
		if k > ration {
			k = ration
			t.Short++
		}
		n += float64(k + f.work.Base)
	}
	t.Time = time.Duration(n * f.unit * float64(time.Second))
	return t
}

// Whatever a program does next, a frame takes no longer than rare, and no
// longer than calm if it isn't known that it has to. Those that need more
// than others get it.
func TestRation(t *testing.T) {
	const pixels = 1 << 16
	work := shade.Work{Least: 20, Base: 10, Most: 1 << 20, Counted: true}
	for name, unit := range map[string]float64{"slow": 5e-11, "fast": 3e-12} {
		for what, need := range map[string]func(i int) int{
			"even": func(int) int { return 50 },
			"uneven": func(i int) int {
				if i%1000 == 0 {
					return int(2 * calm.Seconds() / pixels / unit)
				}
				return 50
			},
		} {
			card := &fakeCard{unit: unit, work: work}
			c := &cardCost{}
			now := time.Now()
			short, frames := 0, 0
			for ; frames < 50; frames++ {
				r := c.ration(work, pixels, 1)
				if most := float64(pixels) * float64(r+work.Base) * unit; r != shade.Enough && most > rare.Seconds()*1.01 || what == "even" && r != shade.Enough && most > calm.Seconds()*1.01 {
					t.Fatalf("%s, %s: after %d frames a ration of %d, with which one takes %v s", name, what, frames, r, most)
				}
				took := card.draw(pixels, r, need)
				short = took.Short
				now = now.Add(time.Second / 60)
				c.took(took, work, 1, now)
			}
			if short != 0 {
				t.Errorf("%s, %s: %d pixels are still short", name, what, short)
			}
			// All of a sudden each needs the most.
			took := card.draw(pixels, c.ration(work, pixels, 1), func(int) int { return work.Most })
			c.took(took, work, 1, now)
			if s := c.takes(pixels, 1); s < 10*shade.Budget.Seconds() {
				t.Errorf("%s, %s: %v s are expected after %+v", name, what, s, took)
			}
			if r := c.ration(work, pixels, 1); r != shade.Enough && float64(pixels)*float64(r)*unit > sure.Seconds()*1.01 {
				t.Errorf("%s, %s: a ration of %d after %+v", name, what, r, took)
			}
		}
	}
}

// An effect of which some pixels need much more than the others has no holes: none
// at all if it is thirty times as much, and else in one frame only.
func TestRationHoles(t *testing.T) {
	const pixels = 3840 * 2160 / 64 // each stands for 64
	const speed = 64 * 3.4e-13
	work := shade.Work{Least: 25, Base: 120, Most: 104000, Counted: true}
	for times, want := range map[int]int{30: 0, 60: 1} {
		card := &fakeCard{unit: 2.6 * speed, work: work} // the sines make it slower than what the speed is measured with
		c := &cardCost{speed: speed}
		holes, now := 0, time.Now()
		for range 12 * 60 / 5 { // every five seconds for twelve minutes
			took := card.draw(pixels, c.ration(work, pixels, 1), func(i int) int {
				if i%1000 == 0 {
					return times * 1000
				}
				return 1000
			})
			if took.Short > 0 {
				holes++
			}
			c.took(took, work, 1, now)
			now = now.Add(5*time.Second + 1)
		}
		if holes != want {
			t.Errorf("with %d times as much for some there are holes in %d frames, not in %d", times, holes, want)
		}
	}
}

// What was needed once is no reason for good to have fewer pixels, but what was
// enough stays.
func TestRationForgets(t *testing.T) {
	work := shade.Work{Least: 20, Base: 10, Most: 1 << 20, Counted: true}
	c := &cardCost{}
	now := time.Now()
	c.took(shade.Took{Time: time.Millisecond, Pixels: 1000, Ration: 1000, Short: 1, Count: 1}, work, 1, now)
	if c.need != 4000 || c.grant != 4000 {
		t.Fatalf("%+v", c)
	}
	for i, after := range []time.Duration{forget - time.Second, forget + time.Second} {
		c.took(shade.Took{Time: time.Millisecond, Pixels: 1000, Ration: 4000, Count: 2 + i}, work, 1, now.Add(after))
		if forgot := c.need == 0; forgot != (after > forget) {
			t.Errorf("after %v: %+v", after, c)
		}
		if c.grant != 4000 {
			t.Errorf("after %v the larger ration is gone: %+v", after, c)
		}
	}
}
