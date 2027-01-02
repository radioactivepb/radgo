package vp9

import (
	"sync"
	"sync/atomic"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	hdr "git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// A frame is decoded in two steps. The first reads its symbols; the next
// frame can't be read before that is done, as its probabilities depend on
// them. The second predicts and rebuilds the samples and filters them. With
// more than one thread it is done on other goroutines, while the next frame
// is read, and waits for the pictures that it refers to.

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
	f.refs = [3]reference{}
	if f.intra {
		return
	}
	h := f.hdr
	for i, idx := range h.RefFrameIdx {
		ref := f.d.refs[idx]
		if ref == nil {
			f.failf("a reference frame is missing")
		}
		w, ht := ref.width, ref.height
		f.d.retain(ref)
		r := &f.refs[i]
		*r = reference{
			width: w, height: ht, frame: ref,
			usable: 2*h.Width >= w && 2*h.Height >= ht && h.Width <= 16*w && h.Height <= 16*ht &&
				ref.color.BitDepth == h.Color.BitDepth && ref.color.SubsamplingX == h.Color.SubsamplingX &&
				ref.color.SubsamplingY == h.Color.SubsamplingY,
			xScale: w << refScaleShift / h.Width, yScale: ht << refScaleShift / h.Height,
		}
		r.xStep, r.yStep = 16*r.xScale>>refScaleShift, 16*r.yScale>>refScaleShift
	}
}

const refScaleShift = 14

// waitReferences waits until the reference frames are decoded.
func (f *frame) waitReferences() {
	for i := range f.refs {
		r := &f.refs[i]
		if r.frame == nil || r.pic != nil {
			continue
		}
		if r.pic = r.frame.wait(); r.pic == nil {
			f.failf("a reference frame could not be decoded")
		}
	}
}

// tileColumn is a column of tiles: the data of each of them, from the top.
type tileColumn struct {
	miCol, miColEnd int
	data            [][]byte
}

// tileOffset is get_tile_offset.
func tileOffset(n, mis int, log2 uint8) int {
	sbs := (mis + 7) >> 3
	return min(n*sbs>>log2<<3, mis)
}

// decodeTiles decodes the tiles and adds up what was counted. With more than
// one thread it returns when they are read.
func (f *frame) decodeTiles(packet []byte, p *hdr.Picture, probs *probTables, counts *counters) {
	h := f.hdr
	counting := !h.ErrorResilientMode && !h.FrameParallelDecodingMode
	columns := make([]tileColumn, 1<<h.TileColsLog2)
	for i := range columns {
		columns[i].miCol = tileOffset(i, f.miCols, h.TileColsLog2)
		columns[i].miColEnd = tileOffset(i+1, f.miCols, h.TileColsLog2)
	}
	for _, t := range p.Tiles {
		columns[t.Col].data = append(columns[t.Col].data, packet[t.Offset:t.Offset+t.Size])
	}
	var mu sync.Mutex
	read := func(c *tileColumn, each func(*sbRow)) {
		t := take(&f.d.pools, &f.d.pools.readers)
		t.frame, t.probs, t.counting = f, probs, counting
		if counting {
			t.counts = counters{}
		}
		t.readColumn(c, each)
		if counting {
			mu.Lock()
			counts.add(&t.counts)
			mu.Unlock()
		}
		t.frame, t.probs, t.out, t.above, t.left, t.dequant, t.b = nil, nil, nil, nil, nil, nil, codec.BoolDecoder{}
		give(&f.d.pools, &f.d.pools.readers, t)
	}
	if f.threads == 1 {
		f.waitReferences()
		b := f.getBuilder()
		for i := range columns {
			read(&columns[i], func(r *sbRow) {
				b.rebuildRow(r)
				give(&f.d.pools, &f.d.pools.rows, r)
			})
		}
		f.putBuilder(b)
		return
	}
	// Room for every row, so that readers never wait. The rows of a column
	// enter it in order, so a row that another one waits for is always
	// being worked on already.
	f.queue = make(chan *sbRow, (f.miRows+7)/8*len(columns))
	f.started = true
	go f.rebuild()
	var readers sync.WaitGroup
	var next atomic.Int32
	for range min(f.threads, len(columns)) {
		readers.Add(1)
		work := func() {
			defer readers.Done()
			f.job.Run(func() {
				for {
					i := int(next.Add(1)) - 1
					if i >= len(columns) || f.job.Failed() {
						return
					}
					read(&columns[i], func(r *sbRow) { f.queue <- r })
				}
			})
		}
		if len(columns) == 1 {
			work()
		} else {
			go work()
		}
	}
	readers.Wait()
	if failure := f.job.Failure(); failure != nil {
		panic(failure)
	}
}

// readColumn reads the tiles of a column and passes every row on.
func (t *tileReader) readColumn(c *tileColumn, each func(*sbRow)) {
	h := t.hdr
	progress := make([]codec.Progress, (t.miRows+7)/8)
	n := 0
	for i, data := range c.data {
		t.start(data, c.miCol, c.miColEnd)
		for r := tileOffset(i, t.miRows, h.TileRowsLog2); r < tileOffset(i+1, t.miRows, h.TileRowsLog2); r += 8 {
			if t.job.Failed() {
				return
			}
			row := take(&t.d.pools, &t.d.pools.rows)
			t.readRow(r, row)
			row.progress, row.above = &progress[n], nil
			if n > 0 {
				row.above = &progress[n-1]
			}
			n++
			each(row)
		}
	}
}

// rebuild is the second step of decoding a frame. It has its own goroutine,
// while the next frame is read.
func (f *frame) rebuild() {
	job := f.job
	job.Run(f.waitReferences)
	var workers sync.WaitGroup
	for range f.threads {
		workers.Add(1)
		go func() {
			defer workers.Done()
			job.Run(func() {
				b := f.getBuilder()
				for r := range f.queue {
					if job.Failed() {
						continue
					}
					b.rebuildRow(r)
					give(&f.d.pools, &f.d.pools.rows, r)
				}
				f.putBuilder(b)
			})
			for range f.queue { // f is being read until this is closed
			}
		}()
	}
	workers.Wait()
	if !job.Failed() {
		job.Run(f.finish)
	}
	f.end()
}

// finish runs the loop filter over the rebuilt frame.
func (f *frame) finish() {
	if f.hdr.LoopFilter.Level != 0 {
		f.loopFilter()
	}
	f.result.pic, f.pic = f.pic, nil
}

// end gives the memory of f back. Its result is decoded, or has failed.
func (f *frame) end() {
	d, result := f.d, f.result
	if f.pic != nil {
		d.recycle(f.pic)
		f.pic = nil
		if result.err = f.job.Failure(); result.err == nil {
			result.err = codec.ErrStopped
		}
	}
	for i := range f.refs {
		if r := f.refs[i].frame; r != nil {
			d.release(r)
		}
	}
	d.releaseModes(f.modes)
	f.refs = [3]reference{}
	f.modes, f.prevModes, f.segMap, f.prevSegMap = nil, nil, nil, nil
	f.hdr, f.result, f.queue, f.job = nil, nil, nil, nil
	give(&d.pools, &d.pools.frames, f)
	close(result.done)
	d.release(result)
}

// drop gives up a frame that could not be read.
func (f *frame) drop(failure any) {
	f.job.Stop(failure)
	if !f.started {
		f.end()
		return
	}
	done := f.result.done
	close(f.queue)
	<-done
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

func (c *counters) add(o *counters) {
	sum := c.words()
	for i, v := range o.words() {
		sum[i] += v
	}
}

// words returns all counters.
func (c *counters) words() []uint32 {
	return unsafe.Slice((*uint32)(unsafe.Pointer(c)), unsafe.Sizeof(*c)/4)
}
