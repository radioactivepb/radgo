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

// filterFrame runs the in-loop filters over the rebuilt frame (steps 2-5 of the
// decode frame wrapup process).
func (t *frameState) filterFrame() {
	d, h := t.d, t.fh
	deblock := h.loopFilterLevel[0] != 0 || h.loopFilterLevel[1] != 0
	cdef := t.seq.enableCdef && !h.codedLossless && !h.allowIntrabc && t.cdefUsed()
	if !deblock && !cdef && !h.usesLr && !h.useSuperres {
		return
	}
	bands := (t.miRows*4 + 8 + 63) / 64
	lines := &t.lines
	for p := range t.numPlanes {
		subX, _ := t.planeSub(p)
		lines.init(p, t.miCols*miSize>>subX, bands)
	}
	var passes [3][2]*edgePass
	if deblock {
		f := t.newEdgeFilter()
		for p := range t.numPlanes {
			if p == 0 || h.loopFilterLevel[1+p] != 0 {
				passes[p] = [2]*edgePass{f.pass(p, 0), f.pass(p, 1)}
			}
		}
	}
	const cols = 32 // luma 4x4 blocks that are filtered from the top down at once
	parts := (t.miCols + cols - 1) / cols
	progress := make([]codec.Progress, bands)
	job := codec.NewJob()
	d.parallel(t.threads, bands, func(n int, s *filterScratch) {
		job.Run(func() {
			for p := range passes {
				if e := passes[p][0]; e != nil {
					e.left(16*n>>e.subY, 16*(n+1)>>e.subY, s)
				}
			}
			for i := range parts {
				if n > 0 {
					job.Wait(&progress[n-1], i+1)
				}
				for p := range passes {
					if e := passes[p][1]; e != nil {
						e.above(16*n>>e.subY, 16*(n+1)>>e.subY, i*cols>>e.subX, (i+1)*cols>>e.subX, s)
					}
				}
				if i < parts-1 {
					job.Done(&progress[n], i+1)
				}
			}
			t.saveLines(n)
			job.Done(&progress[n], parts)
			if cdef {
				t.cdefBand(t.frame, lines, n, s)
			}
			if h.usesLr && !h.useSuperres {
				t.restoreBands(lines, n, s)
			}
		})
	})
	if failure := job.Failure(); failure != nil {
		panic(failure)
	}
	if h.useSuperres {
		t.superres(bands)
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
				copy(t.lines.row(p, n, i), pb.pix[y*pb.stride:])
			}
		}
	}
}

// superres makes the frame as wide as it is shown, and runs the filter that
// comes after that.
func (t *frameState) superres(bands int) {
	d, h := t.d, t.fh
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
				u.row(lines.row(p, 0, i), t.lines.row(p, 0, i))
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
