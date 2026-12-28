package vp8

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The header and the modes of a frame are read by the call that brings it:
// they are all that the next frame has to wait for. With more than one thread
// the rest is done on other goroutines. One reads the coefficients, as each
// row depends on the one above; others rebuild the rows once the pictures
// that the frame refers to are decoded.

// maxWork is the number of frames and outputs in work at once.
const maxWork = 6

// working adds something that is in work, and waits for the oldest if it is
// too much.
func (d *Decoder) working(done <-chan struct{}) {
	if len(d.work) == maxWork {
		<-d.work[0]
		copy(d.work, d.work[1:])
		d.work = d.work[:maxWork-1]
	}
	d.work = append(d.work, done)
}

// findReferences sets the reference frames of the new frame.
func (f *frame) findReferences() {
	if f.hdr.key {
		return
	}
	for i := lastFrame; i <= altrefFrame; i++ {
		ref := f.d.refs[i]
		if ref == nil {
			panic(decodeError{invalid("a reference frame is missing")})
		}
		f.d.retain(ref)
		f.refs[i].frame = ref
	}
}

// waitReferences waits until the reference frames are decoded.
func (f *frame) waitReferences() {
	for i := range f.refs {
		r := &f.refs[i]
		if r.frame == nil {
			continue
		}
		if r.pic = r.frame.wait(); r.pic == nil {
			panic(decodeError{invalid("a reference frame could not be decoded")})
		}
	}
}

// decode decodes the frame after its modes.
func (f *frame) decode() {
	pools := &f.d.pools
	if f.threads == 1 {
		f.job.Run(func() {
			f.waitReferences()
			b := f.getBuilder()
			f.readRows(func(r *mbRow) {
				b.rebuildRow(r)
				give(pools, &pools.rows, r)
			})
			f.putBuilder(b)
		})
		f.finish()
		return
	}
	// Room for every row, so that the reader never waits. Rows enter it in
	// order, so one that another waits for is always being worked on already.
	queue := make(chan *mbRow, f.mbRows)
	go func() {
		defer close(queue)
		f.job.Run(func() { f.readRows(func(r *mbRow) { queue <- r }) })
	}()
	go func() {
		f.job.Run(f.waitReferences)
		var workers sync.WaitGroup
		for range min(f.threads, f.mbRows) {
			workers.Add(1)
			go func() {
				defer workers.Done()
				f.job.Run(func() {
					b := f.getBuilder()
					for r := range queue {
						if f.job.Failed() {
							continue
						}
						b.rebuildRow(r)
						give(pools, &pools.rows, r)
					}
					f.putBuilder(b)
				})
			}()
		}
		workers.Wait()
		// After a failure of the workers the reader may still be at it.
		for range queue {
		}
		f.finish()
	}()
}

// readRows reads the coefficients of all rows and passes each on. The rows
// take turns in the partitions.
func (f *frame) readRows(each func(*mbRow)) {
	parts := make([]codec.BoolDecoder, len(f.hdr.parts))
	for i, data := range f.hdr.parts {
		parts[i].Init(data)
	}
	for row := range f.mbRows {
		if f.job.Failed() {
			return
		}
		r := take(&f.d.pools, &f.d.pools.rows)
		f.readRow(&parts[row%len(parts)], row, r)
		each(r)
	}
}

// finish filters the rebuilt frame, makes it known and gives the memory of f
// back.
func (f *frame) finish() {
	if !f.job.Failed() && f.hdr.filter.level != 0 {
		f.job.Run(f.loopFilter)
	}
	d, result := f.d, f.result
	if result.err = f.job.Failure(); result.err == nil {
		result.pic = f.pic
	} else {
		d.recycle(f.pic)
	}
	for i := range f.refs {
		if r := f.refs[i].frame; r != nil {
			d.release(r)
		}
	}
	f.refs = [4]reference{}
	f.pic, f.result, f.job = nil, nil, nil
	clear(f.hdr.parts)
	give(&d.pools, &d.pools.frames, f)
	close(result.done)
	d.release(result)
}

// settle waits for everything that is in work and returns what the first
// frame that failed did so with.
func (d *Decoder) settle() (failure any) {
	for _, done := range d.work {
		<-done
	}
	for _, f := range d.frames {
		if f.err != nil && failure == nil {
			failure = f.err
		}
	}
	clear(d.work)
	clear(d.frames)
	d.work, d.frames = d.work[:0], d.frames[:0]
	return failure
}
