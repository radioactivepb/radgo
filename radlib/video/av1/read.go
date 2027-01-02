package av1

import (
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// readState is what the first step of decoding a frame, reading its symbols,
// gives for reading those after it. With more than one thread these are read at
// the same time, and wait for what they need.
type readState struct {
	job     *codec.Job
	rows    []codec.Progress // the tiles that have read each row of superblocks
	columns int              // of tiles
	all     codec.Progress   // 1 when everything is read

	// By row.
	refFrames []int8 // SavedRefFrames and SavedMvs, by 8x8 block
	mvs       []smv
	before    [totalRefsPerFrame]bool // whether the reference frame is shown before this one

	// At the end.
	cdf        cdfContext
	segmentIDs []uint8
}

// errNotRead stops reading a frame because of one that it needs.
var errNotRead = invalid("a reference frame could not be decoded")

func (r *readState) wait(p *codec.Progress, n int) {
	if r == nil || !r.job.Reached(p, n) {
		panic(decodeError{errNotRead})
	}
}

func (r *readState) waitRow(row int) { r.wait(&r.rows[row], r.columns) }

func (t *frameState) sbSize4() int {
	if t.seq.use128 {
		return 32
	}
	return 16
}

func (t *frameState) sbRows() int { return (t.miRows + t.sbSize4() - 1) / t.sbSize4() }

// prepareReading sets what reading the new frame t needs of those before.
func (d *Decoder) prepareReading(t *frameState) {
	h := t.fh
	n := t.miRows * t.miCols
	t.segmentIDs = make([]uint8, n)
	t.prevSegmentIDs = nil
	t.read = &readState{
		job:  codec.NewJob(),
		rows: make([]codec.Progress, t.sbRows()), columns: h.tileCols,
		refFrames: make([]int8, n/4), mvs: make([]smv, n/4),
	}
	t.primary, t.usePrevSegmentIDs = nil, false
	if h.primaryRefFrame != primaryRefNone {
		prev := &d.ref[h.refFrameIdx[h.primaryRefFrame]]
		t.primary = prev.read
		t.usePrevSegmentIDs = h.segmentationEnabled && prev.miCols == h.miCols && prev.miRows == h.miRows
	}
	if !h.frameIsIntra {
		for r := lastFrame; r <= altrefFrame; r++ {
			t.read.before[r] = t.seq.relativeDist(h.orderHints[r], h.orderHint) < 0
		}
	}
	d.prepareMotionField(t)
}

// startReading sets the CDFs and segment IDs that the frame begins with.
func (t *frameState) startReading() {
	if t.primary == nil {
		t.cdf.initNonCoeff()
		t.cdf.initCoeff(coeffCdfIdx(t.fh.baseQIdx))
		return
	}
	t.primary.wait(&t.primary.all, 1)
	t.cdf = t.primary.cdf
	t.cdf.resetCounts()
	if t.usePrevSegmentIDs {
		t.prevSegmentIDs = t.primary.segmentIDs
	}
}

// endReading gives the results, when all tiles are read.
func (t *frameState) endReading() {
	h, r := t.fh, t.read
	if h.disableFrameEndCdf {
		r.cdf = t.cdf
	} else {
		r.cdf.resetCounts()
	}
	r.segmentIDs = t.segmentIDs
	if h.segmentationEnabled && !h.segmentationUpdateMap {
		// The loop filter still reads those of the blocks.
		if r.segmentIDs = t.prevSegmentIDs; r.segmentIDs == nil {
			r.segmentIDs = make([]uint8, len(t.segmentIDs))
		}
	}
	r.job.Done(&r.all, 1)
	t.primary, t.motionField.sources = nil, t.motionField.sources[:0]
}

// tileData is a tile of the frame and its symbols.
type tileData struct {
	row, col int
	data     []byte
	saveCdf  bool // context_update_tile_id
}

// readTile is the first step of decoding a tile. It passes every row on.
func (t *tileState) readTile(tile *tileData, each func(*sbRow)) {
	sbSize4 := t.sbSize4()
	t.startTile(tile.data, tile.row, tile.col)
	progress := make([]codec.Progress, (t.miRowEnd-t.miRowStart+sbSize4-1)/sbSize4)
	for i := range progress {
		if t.job.Failed() {
			return
		}
		miRow := t.miRowStart + i*sbSize4
		if t.fh.useRefFrameMvs {
			t.projectRow(miRow / sbSize4)
		}
		r := t.d.getRow()
		t.readRow(miRow, r)
		t.storeMotion(miRow)
		t.read.job.Count(&t.read.rows[miRow/sbSize4])
		r.progress = &progress[i]
		r.above = nil
		if i > 0 {
			r.above = &progress[i-1]
		}
		each(r)
	}
	if tile.saveCdf {
		t.read.cdf = t.cdf
	}
}

// decodeTiles decodes the frame, whose tiles are complete now. With more than
// one thread it only starts that, or, if wait is set, returns when the tiles are
// read, and panics if that failed.
func (t *frameState) decodeTiles(tiles []tileData, wait bool) {
	if t.threads == 1 {
		t.decodeAlone(tiles)
		return
	}
	// Room for every row, so that readers never wait. The rows of a
	// tile enter it in order, so a row that another one waits for is
	// always being worked on already.
	h, rows := t.fh, 0
	for i := range h.tileRows {
		rows += (h.miRowStarts[i+1] - h.miRowStarts[i] + t.sbSize4() - 1) / t.sbSize4()
	}
	t.queue = make(chan *sbRow, rows*h.tileCols)
	job, result := t.job, t.result
	go t.rebuildFrame()
	if !wait {
		go t.readFrame(tiles)
		return
	}
	t.readFrame(tiles)
	if job.Failed() {
		<-result.done
		panic(job.Failure())
	}
}

// decodeAlone decodes the frame on the goroutine it is called from.
func (t *frameState) decodeAlone(tiles []tileData) {
	d := t.d
	t.waitReferences()
	t.startReading()
	first, second := d.getTile(t), d.getTile(t)
	for i := range tiles {
		first.readTile(&tiles[i], func(r *sbRow) {
			second.rebuildRow(r)
			d.putRow(r)
		})
	}
	d.putTile(first)
	d.putTile(second)
	t.endReading()
	t.finish()
}

// readFrame is the first step of decoding a frame for more than one thread. At
// the end, t belongs to the second one.
func (t *frameState) readFrame(tiles []tileData) {
	job := t.job
	job.Run(func() {
		t.startReading()
		var readers sync.WaitGroup
		var next atomic.Int32
		read := func() {
			defer readers.Done()
			job.Run(func() {
				ts := t.d.getTile(t)
				for {
					i := int(next.Add(1)) - 1
					if i >= len(tiles) {
						break
					}
					ts.readTile(&tiles[i], func(r *sbRow) { t.queue <- r })
				}
				t.d.putTile(ts)
			})
		}
		n := min(t.threads, len(tiles))
		readers.Add(n)
		for range n - 1 {
			go read()
		}
		read()
		readers.Wait()
		if !job.Failed() {
			t.endReading()
		}
	})
	if job.Failed() {
		t.read.job.Stop(job.Failure())
	}
	close(t.queue)
}
