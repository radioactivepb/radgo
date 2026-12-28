package av1

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
)

// rebuildRow is the second step of decoding a row of superblocks: it
// predicts and reconstructs the samples of the blocks that readRow read.
func (t *tileState) rebuildRow(r *sbRow) {
	t.in = r
	t.next = rowCursor{}
	t.miRowStart, t.miRowEnd = r.miRowStart, r.miRowEnd
	t.miColStart, t.miColEnd = r.miColStart, r.miColEnd
	sbSize4 := int(num4x4BlocksWide[t.sbSize()])
	job := t.job
	// Intra prediction reads samples of the superblock above and to the
	// right. Intra block copy reaches further.
	ahead := 2
	if t.fh.allowIntrabc {
		ahead = len(r.sbEnd)
	}
	for i, end := range r.sbEnd {
		if r.above != nil {
			job.wait(r.above, min(i+ahead, len(r.sbEnd)))
		}
		t.clearBlockDecodedFlags(r.miRow, r.miColStart+i*sbSize4, sbSize4)
		for t.next.block < int(end) {
			t.getBlock()
			t.computePrediction()
			t.residual(false)
		}
		job.done(r.progress, i+1)
	}
}

// rowProgress counts the finished superblocks of a row.
type rowProgress struct{ n atomic.Int32 }

// frameJob ties together the goroutines that decode a frame. When one
// fails, the others stop at the next superblock they wait for or row they
// start.
type frameJob struct {
	mu      sync.Mutex
	cond    sync.Cond
	waiting int
	failed  atomic.Bool
	failure any // what the first one to fail panicked with
}

func newFrameJob() *frameJob {
	j := new(frameJob)
	j.cond.L = &j.mu
	return j
}

// errStopped stops a goroutine because of another one's failure.
var errStopped = fmt.Errorf("av1: stopped")

// wait waits until p has reached n.
func (j *frameJob) wait(p *rowProgress, n int) {
	if int(p.n.Load()) >= n {
		return
	}
	j.mu.Lock()
	j.waiting++
	for int(p.n.Load()) < n && !j.failed.Load() {
		j.cond.Wait()
	}
	j.waiting--
	j.mu.Unlock()
	if j.failed.Load() {
		panic(errStopped)
	}
}

func (j *frameJob) done(p *rowProgress, n int) {
	p.n.Store(int32(n))
	j.mu.Lock()
	if j.waiting > 0 {
		j.cond.Broadcast()
	}
	j.mu.Unlock()
}

// run calls f and keeps the panic it ends with, if any.
func (j *frameJob) run(f func()) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, ok := r.(runtime.Error); ok && debugPanics {
			panic(r)
		}
		j.stop(r)
	}()
	f()
}

// stop makes the goroutines of the job stop, because of a failure.
func (j *frameJob) stop(failure any) {
	j.mu.Lock()
	if !j.failed.Load() {
		j.failure = failure
		j.failed.Store(true)
	}
	j.cond.Broadcast()
	j.mu.Unlock()
}

// tileData is a tile of the frame and its symbols.
type tileData struct {
	row, col int
	data     []byte
	saveCdf  bool // context_update_tile_id
}

// threads is the number of goroutines to decode the current frame with.
func (d *Decoder) threads() int {
	n := d.Threads
	if n <= 0 {
		n = min(runtime.GOMAXPROCS(0), 16)
	}
	// Starting them would take longer than such a small frame.
	if d.fh.frameWidth*d.fh.frameHeight <= 128*128 {
		n = 1
	}
	return n
}

// readTile is the first step of decoding a tile. It passes every row on.
func (t *tileState) readTile(tile *tileData, each func(*sbRow)) {
	d := t.d
	sbSize4 := int(num4x4BlocksWide[t.sbSize()])
	t.startTile(tile.data, tile.row, tile.col)
	progress := make([]rowProgress, (t.miRowEnd-t.miRowStart+sbSize4-1)/sbSize4)
	for i := range progress {
		if t.job.failed.Load() {
			return
		}
		r := d.getRow()
		t.readRow(t.miRowStart+i*sbSize4, r)
		r.progress = &progress[i]
		r.above = nil
		if i > 0 {
			r.above = &progress[i-1]
		}
		each(r)
	}
	if tile.saveCdf {
		d.savedCdf = t.cdf
	}
}

// decodeTiles decodes the tiles of a tile group. With more than one thread
// it returns when they are read; the last group starts the goroutines that
// rebuild the frame, see rebuildFrame.
func (d *Decoder) decodeTiles(tiles []tileData, last bool) {
	t := d.cur
	if t.threads == 1 {
		t.waitReferences()
		first, second := d.getTile(t), d.getTile(t)
		for i := range tiles {
			first.readTile(&tiles[i], func(r *sbRow) {
				second.rebuildRow(r)
				d.putRow(r)
			})
		}
		d.putTile(first)
		d.putTile(second)
		return
	}
	if t.queue == nil {
		// Room for every row, so that readers never wait. The rows of a
		// tile enter it in order, so a row that another one waits for is
		// always being worked on already.
		rows := 0
		h, sbSize4 := t.fh, int(num4x4BlocksWide[t.sbSize()])
		for i := 0; i < h.tileRows; i++ {
			rows += (h.miRowStarts[i+1] - h.miRowStarts[i] + sbSize4 - 1) / sbSize4
		}
		t.queue = make(chan *sbRow, rows*h.tileCols)
	}
	if last {
		t.started = true
		go t.rebuildFrame()
	}
	var readers sync.WaitGroup
	var next atomic.Int32
	for i := 0; i < min(t.threads, len(tiles)); i++ {
		readers.Add(1)
		read := func() {
			defer readers.Done()
			t.job.run(func() {
				ts := d.getTile(t)
				for {
					i := int(next.Add(1)) - 1
					if i >= len(tiles) {
						break
					}
					ts.readTile(&tiles[i], func(r *sbRow) { t.queue <- r })
				}
				d.putTile(ts)
			})
		}
		if len(tiles) == 1 {
			read()
		} else {
			go read()
		}
	}
	readers.Wait()
	if t.job.failed.Load() {
		panic(t.job.failure)
	}
}

// rebuildFrame is the second step of decoding a frame, and all that comes
// after it. It has its own goroutine, while the next frame is read.
func (t *frameState) rebuildFrame() {
	d, job := t.d, t.job
	job.run(t.waitReferences)
	var workers sync.WaitGroup
	for i := 0; i < t.threads; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			job.run(func() {
				ts := d.getTile(t)
				for r := range t.queue {
					if job.failed.Load() {
						continue
					}
					ts.rebuildRow(r)
					d.putRow(r)
				}
				d.putTile(ts)
			})
		}()
	}
	workers.Wait()
	if !job.failed.Load() {
		job.run(t.finish)
	}
	t.end()
}

// parallel calls f for 0 to n-1 on up to threads goroutines.
func (d *Decoder) parallel(threads, n int, f func(i int, s *filterScratch)) {
	workers := min(threads, n)
	if workers <= 1 {
		s := d.getScratch()
		for i := 0; i < n; i++ {
			f(i, s)
		}
		d.putScratch(s)
		return
	}
	job := newFrameJob()
	var next atomic.Int32
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job.run(func() {
				s := d.getScratch()
				for {
					i := int(next.Add(1)) - 1
					if i >= n || job.failed.Load() {
						break
					}
					f(i, s)
				}
				d.putScratch(s)
			})
		}()
	}
	wg.Wait()
	if job.failed.Load() {
		panic(job.failure)
	}
}
