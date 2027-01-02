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
// longer than sure if it isn't known that it has to. Those that need more
// than others get it.
func TestRation(t *testing.T) {
	const pixels = 1 << 16
	work := shade.Work{Least: 20, Base: 10, Most: 1 << 20, Counted: true}
	for name, unit := range map[string]float64{"slow": 5e-11, "fast": 3e-12} {
		for what, need := range map[string]func(i int) int{
			"even": func(int) int { return 50 },
			"uneven": func(i int) int {
				if i%1000 == 0 {
					return int(2 * sure.Seconds() / pixels / unit)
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
				if most := float64(pixels) * float64(r+work.Base) * unit; r != shade.Enough && most > rare.Seconds()*1.01 || what == "even" && r != shade.Enough && most > sure.Seconds()*1.01 {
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

// What was needed once isn't needed for good.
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
	}
}
