package d3d12

import (
	"math/rand/v2"
	"testing"
)

// Places never overlap, whatever comes and goes, and what is given back can
// be used again as a whole.
func TestArena(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	var a arena
	used := map[uintptr]*[heapPages]bool{}
	var list []place
	heaps := uintptr(0)
	give := func(i int) {
		p := list[i]
		list[i] = list[len(list)-1]
		list = list[:len(list)-1]
		for k := p.at; k < p.end; k++ {
			used[p.b.heap][k] = false
		}
		if h := a.give(p); h != 0 {
			if *used[h] != [heapPages]bool{} {
				t.Fatal("a heap is dropped that is in use")
			}
			delete(used, h)
		}
	}
	for range 20000 {
		if len(list) > 0 && rnd.IntN(200) < len(list) {
			give(rnd.IntN(len(list)))
			continue
		}
		n := 1 + rnd.IntN(placedMost)
		p, ok := a.take(n)
		if !ok {
			heaps++
			a.add(heaps)
			used[heaps] = new([heapPages]bool)
			if p, ok = a.take(n); !ok {
				t.Fatal("an empty heap has no room")
			}
		}
		if p.end-p.at != n || p.at < 0 || p.end > heapPages {
			t.Fatalf("%v for %d pages", p.span, n)
		}
		for k := p.at; k < p.end; k++ {
			if used[p.b.heap][k] {
				t.Fatalf("page %d is given out twice", k)
			}
			used[p.b.heap][k] = true
		}
		list = append(list, p)
	}
	if len(a.blocks) != len(used) {
		t.Errorf("%d heaps, want %d", len(a.blocks), len(used))
	}
	for len(list) > 0 {
		give(len(list) - 1)
	}
	if len(a.blocks) != 1 || !a.blocks[0].empty() {
		t.Errorf("%d heaps are left, want an empty one", len(a.blocks))
	}
}

// The smallest gap that fits is taken.
func TestArenaBestFit(t *testing.T) {
	var a arena
	a.add(1)
	var p []place
	for _, n := range []int{10, 1, 4, 1, 6, 1} {
		x, ok := a.take(n)
		if !ok {
			t.Fatal("no room")
		}
		p = append(p, x)
	}
	for _, i := range []int{0, 2, 4} {
		a.give(p[i])
	}
	for _, c := range []struct{ n, want int }{{4, p[2].at}, {5, p[4].at}, {7, p[0].at}} {
		if x, _ := a.take(c.n); x.at != c.want {
			t.Errorf("%d pages are at %d, want %d", c.n, x.at, c.want)
		}
	}
}
