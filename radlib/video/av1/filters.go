package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// The in-loop filters work in place, a band of 64 luma rows after the other.
// The bands of CDEF and loop restoration start 8 rows higher than those of the
// deblocking filter, which still changes what is that close to the next one.

// savedLines keeps the samples next to the end of each band, in both
// directions, after deblocking: two rows above it and two below. CDEF and loop
// restoration of the bands there need them as they were.
type savedLines struct {
	pix   [3][]uint16
	width [3]int
}

func (l *savedLines) init(p, width, bands int) {
	l.width[p] = width
	l.pix[p] = grow(l.pix[p], 4*width*bands)
}

// row is row i of the four at the end of band n.
func (l *savedLines) row(p, n, i int) []uint16 { return l.pix[p][(4*n+i)*l.width[p]:][:l.width[p]] }

// frameFilters is what the in-loop filters of a frame need. A band is filtered
// soon after it is rebuilt, as long as it is in the caches, but not before intra
// prediction has used the samples at its end for what comes after it.
type frameFilters struct {
	bands       int
	steps       codec.RowSteps
	final       codec.RowSteps // for the bands that are through all filters
	used        bool           // any of the filters
	cdef        bool
	passes      [3][2]*edgePass
	lines       savedLines
	progress    []codec.Progress // of the horizontal edges by band, in filterCols
	progressEnd int              // what it reaches when the lines are saved too
}

// filterCols is how many columns of 4x4 luma blocks are filtered from the top
// down at once.
const filterCols = 32

// prepareFilters sets t.filters for the new frame.
func (t *frameState) prepareFilters() {
	h, f := t.fh, &t.filters
	// The last band begins 8 rows before the end of the last 64.
	f.bands = (t.miRows*4 + 8 + 63) / 64
	f.steps.Reset(f.bands, h.tileCols)
	f.final.Reset(f.bands, 1)
	if units := (t.miRows + 15) / 16; units < f.bands {
		for range h.tileCols {
			f.steps.Finish(units) // there is nothing of it to rebuild
		}
	}
	deblock := h.loopFilterLevel[0] != 0 || h.loopFilterLevel[1] != 0
	f.cdef = t.seq.enableCdef && !h.codedLossless && !h.allowIntrabc && t.cdefUsed()
	f.used = deblock || f.cdef || h.usesLr || h.useSuperres
	f.passes = [3][2]*edgePass{}
	if !f.used {
		return
	}
	for p := range t.numPlanes {
		subX, _ := t.planeSub(p)
		f.lines.init(p, t.miCols*miSize>>subX, f.bands)
	}
	if deblock {
		e := t.newEdgeFilter()
		for p := range t.numPlanes {
			if p == 0 || h.loopFilterLevel[1+p] != 0 {
				f.passes[p] = [2]*edgePass{e.pass(p, 0), e.pass(p, 1)}
			}
		}
	}
	f.progressEnd = (t.miCols + filterCols - 1) / filterCols
	f.progress = make([]codec.Progress, f.bands)
}

// rebuilt is called when a tile's part of a row of superblocks is rebuilt. It
// filters the bands that can be filtered now.
func (t *frameState) rebuilt(miRow int) {
	f := &t.filters
	for r := miRow; r < min(miRow+t.sbSize4(), t.miRows); r += 16 {
		f.steps.Finish(r / 16)
	}
	for {
		n, ok := f.steps.Next(1)
		if !ok {
			return
		}
		if f.used {
			s := t.d.getScratch()
			t.filterBand(n, s)
			t.d.putScratch(s)
		}
		if final := f.final.Finish(n); !t.fh.useSuperres {
			t.job.Raise(&t.result.bands, final)
		}
	}
}

// filterBand runs the in-loop filters over a band (steps 2 to 5 of the decode
// frame wrapup process), but for superres and what comes after that.
func (t *frameState) filterBand(n int, s *filterScratch) {
	f, job := &t.filters, t.job
	for p := range f.passes {
		if e := f.passes[p][0]; e != nil {
			e.left(16*n>>e.subY, 16*(n+1)>>e.subY, s)
		}
	}
	for i := range f.progressEnd {
		if n > 0 {
			job.Wait(&f.progress[n-1], i+1)
		}
		for p := range f.passes {
			if e := f.passes[p][1]; e != nil {
				e.above(16*n>>e.subY, 16*(n+1)>>e.subY, i*filterCols>>e.subX, (i+1)*filterCols>>e.subX, s)
			}
		}
		if i < f.progressEnd-1 {
			job.Done(&f.progress[n], i+1)
		}
	}
	t.saveLines(n)
	job.Done(&f.progress[n], f.progressEnd)
	if f.cdef {
		t.cdefBand(t.frame, &f.lines, n, s)
	}
	if t.fh.usesLr && !t.fh.useSuperres {
		t.restoreBands(&f.lines, n, s)
	}
}

func (t *frameState) restoreBands(lines *savedLines, n int, s *filterScratch) {
	for p := range t.numPlanes {
		if t.fh.frameRestorationType[p] != restoreNone {
			t.restoreBand(&t.frame.planes[p], lines, p, n, s)
		}
	}
}

// saveLines keeps the rows around the end of band n.
func (t *frameState) saveLines(n int) {
	for p := range t.numPlanes {
		_, subY := t.planeSub(p)
		pb := &t.frame.planes[p]
		first := (64*n+56)>>subY - 2
		for i := range 4 {
			if y := first + i; y < t.miRows*miSize>>subY {
				copy(t.filters.lines.row(p, n, i), pb.pix[y*pb.stride:])
			}
		}
	}
}

// superres makes the frame as wide as it is shown, and runs the filter that
// comes after that.
func (t *frameState) superres() {
	d, h, bands := t.d, t.fh, t.filters.bands
	narrow := t.frame
	t.frame = d.newPicture(t.seq, h.upscaledWidth, h.frameHeight, (h.upscaledWidth+127)&^127, (t.miRows*4+127)&^127)
	var lines savedLines
	for p := range t.numPlanes {
		u := t.newUpscaler(p)
		in, out := &narrow.planes[p], &t.frame.planes[p]
		for y := range out.h {
			u.row(out.pix[y*out.stride:], in.pix[y*in.stride:])
		}
		if h.usesLr {
			lines.init(p, u.out, bands)
			for i := range 4 * bands {
				u.row(lines.row(p, 0, i), t.filters.lines.row(p, 0, i))
			}
		}
	}
	d.recycle(narrow)
	if h.usesLr {
		d.parallel(t.threads, bands, func(n int, s *filterScratch) { t.restoreBands(&lines, n, s) })
	}
}

// cdefUsed reports whether CDEF can change the frame.
func (t *frameState) cdefUsed() bool {
	h := t.fh
	for i := 0; i < 1<<h.cdefBits; i++ {
		if h.cdefYPri[i]|h.cdefYSec[i]|h.cdefUVPri[i]|h.cdefUVSec[i] != 0 {
			return true
		}
	}
	return false
}
