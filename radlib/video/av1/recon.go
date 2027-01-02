package av1

import (
	"runtime"
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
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
			job.Wait(r.above, min(i+ahead, len(r.sbEnd)))
		}
		t.clearBlockDecodedFlags(r.miRow, r.miColStart+i*sbSize4, sbSize4)
		for t.next.block < int(end) {
			t.getBlock()
			t.computePrediction()
			t.residual(false)
		}
		job.Done(r.progress, i+1)
	}
	t.rebuilt(r.miRow)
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

// rebuildFrame is the second step of decoding a frame, and all that comes
// after it. It has its own goroutine, while this frame and the next are read.
func (t *frameState) rebuildFrame() {
	d, job := t.d, t.job
	var workers sync.WaitGroup
	for i := 0; i < t.threads; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			job.Run(func() {
				ts := d.getTile(t)
				for r := range t.queue {
					if job.Failed() {
						continue
					}
					ts.rebuildRow(r)
					d.putRow(r)
				}
				d.putTile(ts)
			})
			for range t.queue { // t is being read until this is closed
			}
		}()
	}
	workers.Wait()
	if !job.Failed() {
		job.Run(t.finish)
	}
	t.end()
}

// parallel calls f for 0 to n-1 on up to threads goroutines.
func (d *Decoder) parallel(threads, n int, f func(i int, s *filterScratch)) {
	codec.Parallel(threads, n, d.getScratch, d.putScratch, f)
}
