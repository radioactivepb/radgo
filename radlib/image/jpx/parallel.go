package jpx

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// each calls f with 0 to n-1, on several processors, and returns once all
// calls have ended. If the context ends it starts no more of them, and stops
// the decoding. A panic of f goes on in the caller.
func (d *decoder) each(n int, f func(i int)) { d.eachOf(n, n, f) }

// eachOf is each with at most so many calls at the same time.
func (d *decoder) eachOf(n, most int, f func(i int)) {
	workers := min(n, most, runtime.GOMAXPROCS(0))
	if workers <= 1 {
		for i := range n {
			d.check()
			f(i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	var once sync.Once
	var first any
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			defer func() {
				if e := recover(); e != nil {
					once.Do(func() { first = e })
				}
			}()
			for d.ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				f(i)
			}
		}()
	}
	wg.Wait()
	if first != nil {
		panic(first)
	}
	d.check()
}
